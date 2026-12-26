package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	xsource "github.com/yexca/kano-navi/backend/internal/source/x"
)

// ErrIngestConflict reports an event whose id already belongs to another
// account. The stored row is left unchanged, mirroring the X sync writer.
var ErrIngestConflict = errors.New("ingest post belongs to another account")

// BambinoQuote is the quoted status carried by an ingest event.
type BambinoQuote struct {
	ID             string
	Unavailable    bool
	AuthorHandle   string
	AuthorName     string
	Text           string
	PublishedAt    string
	URL            string
	MediaURLs      []string
	MediaKinds     []string
	MediaVideoURLs []string
}

// BambinoRepost is the original status a repost event carries.
type BambinoRepost struct {
	ID           string
	AuthorHandle string
	AuthorName   string
	AuthorAvatar string
	PublishedAt  string
	URL          string
}

// BambinoPost is one normalized DynamicUpdate from BambinoStatus.
type BambinoPost struct {
	Sequence int64
	ID       string
	// Source is 'x' or 'bilibili'; empty means x, the only writer before
	// Bilibili dynamics were accepted here.
	Source         string
	AccountHandle  string
	Text           string
	PublishedAt    string
	URL            string
	Likes          int
	Reposts        int
	Replies        int
	MediaURLs      []string
	MediaAlt       string
	Stickers       []string
	QuoteStickers  []string
	MediaKinds     []string
	MediaVideoURLs []string
	Quote          *BambinoQuote
	Repost         *BambinoRepost
	// RawJSON is the stored raw_json document. It must include ingest_hash,
	// search_text and media_urls for the schedule and archive readers.
	RawJSON string
	// IngestHash covers the content fields, excluding mutable metrics.
	IngestHash string
	// UpstreamKind is the X status kind (reply, self_reply). Empty leaves a
	// stored value alone on retry; a first write with no kind stays unset.
	UpstreamKind string
	// ReplyToStatusID / ReplyToHandle / ConversationID mirror x_sync's reply
	// columns so archive reads can assemble a parent without re-parsing raw.
	ReplyToStatusID string
	ReplyToHandle   string
	ConversationID  string
	// ReplyParent is an optional pooled projection of the status this post
	// answers, when the collector (or its raw) carried enough of it.
	ReplyParent *BambinoReplyParent
}

// BambinoReplyParent is enough of a replied-to status to keep in x_statuses.
type BambinoReplyParent struct {
	ID           string
	AuthorHandle string
	AuthorName   string
	AuthorAvatar string
	Text         string
	PublishedAt  string
	URL          string
	MediaURLs    []string
}

// BambinoIngestResult reports whether the event changed the stored post.
type BambinoIngestResult struct {
	Duplicate bool
	Revision  int64
}

// BambinoVideo is one normalized upload pushed by a local collector. Source is
// 'bilibili' or 'youtube'; the two share the videos table but never the same
// id, and a row keeps the source it was written with.
type BambinoVideo struct {
	Sequence        int64
	ID              string
	Source          string
	Title           string
	PublishedAt     string
	ScheduledAt     string
	URL             string
	ThumbnailURL    string
	Kind            string
	IsUpcoming      bool
	LiveStatus      string
	DurationSeconds int
	// IsShort is the feed's format verdict; nil leaves a stored value alone.
	IsShort *bool
	// RawJSON must include ingest_hash, search_text and media_urls.
	RawJSON    string
	IngestHash string
}

type bambinoQuoteJSON struct {
	ID           string `json:"id"`
	Unavailable  bool   `json:"unavailable,omitempty"`
	AuthorHandle string `json:"authorHandle,omitempty"`
	AuthorName   string `json:"authorName,omitempty"`
	Text         string `json:"text,omitempty"`
	PublishedAt  string `json:"publishedAt,omitempty"`
	URL          string `json:"url"`
}

type bambinoRepostJSON struct {
	ID           string `json:"id"`
	AuthorHandle string `json:"authorHandle,omitempty"`
	AuthorName   string `json:"authorName,omitempty"`
	AuthorAvatar string `json:"authorAvatar,omitempty"`
	PublishedAt  string `json:"publishedAt,omitempty"`
	URL          string `json:"url"`
}

type ingestHashJSON struct {
	IngestHash string `json:"ingest_hash"`
	Sequence   int64  `json:"bambino_seq"`
}

// IngestBambinoPost upserts one event and bumps the dashboard revision when
// the content changed. Duplicate content is a no-op.
func (s *Store) IngestBambinoPost(ctx context.Context, p BambinoPost) (BambinoIngestResult, error) {
	s.normalizeBambinoPost(ctx, &p)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return BambinoIngestResult{}, dbErr(err)
	}
	defer tx.Rollback()

	if fresh, claimErr := claimBambino(ctx, tx, p.Source+":post:"+p.ID, p.Sequence); claimErr != nil || !fresh {
		return BambinoIngestResult{Duplicate: !fresh}, claimErr
	}
	var storedRaw, storedAccount sql.NullString
	var likes, reposts, replies int
	lookup := tx.QueryRowContext(ctx, `SELECT raw_json,account_handle,COALESCE(likes,0),COALESCE(reposts,0),COALESCE(replies,0) FROM posts WHERE id=?`, p.ID)
	switch err = lookup.Scan(&storedRaw, &storedAccount, &likes, &reposts, &replies); {
	case err == nil:
		if storedAccount.Valid && p.AccountHandle != "" && !strings.EqualFold(storedAccount.String, p.AccountHandle) {
			return BambinoIngestResult{}, ErrIngestConflict
		}
		if p.Sequence > 0 {
			// EventOut carries no engagement counts.
			p.Likes, p.Reposts, p.Replies = likes, reposts, replies
		}
		if sameBambinoEvent(storedRaw.String, p.IngestHash, p.Sequence, true) {
			now := ISOTime(time.Now())
			kind := strings.TrimSpace(p.UpstreamKind)
			replyID := strings.TrimSpace(p.ReplyToStatusID)
			replyHandle := strings.TrimPrefix(strings.TrimSpace(p.ReplyToHandle), "@")
			convID := strings.TrimSpace(p.ConversationID)
			if kind != "" || replyID != "" || replyHandle != "" || convID != "" {
				written, execErr := tx.ExecContext(ctx, `UPDATE posts SET
					upstream_kind=CASE WHEN upstream_kind IS NULL OR upstream_kind='' THEN NULLIF(?, '') ELSE upstream_kind END,
					reply_to_status_id=COALESCE(reply_to_status_id, NULLIF(?, '')),
					reply_to_handle=COALESCE(reply_to_handle, NULLIF(?, '')),
					conversation_id=COALESCE(conversation_id, NULLIF(?, ''))
					WHERE id=? AND (
						((upstream_kind IS NULL OR upstream_kind='') AND ? != '')
						OR (reply_to_status_id IS NULL AND ? != '')
						OR (reply_to_handle IS NULL AND ? != '')
						OR (conversation_id IS NULL AND ? != '')
					)`,
					kind, replyID, replyHandle, convID, p.ID,
					kind, replyID, replyHandle, convID)
				if execErr != nil {
					return BambinoIngestResult{}, dbErr(execErr)
				}
				affected, rowErr := written.RowsAffected()
				if rowErr != nil {
					return BambinoIngestResult{}, dbErr(rowErr)
				}
				if affected == 1 {
					if err = writeBambinoReplyParent(ctx, tx, p, now); err != nil {
						return BambinoIngestResult{}, dbErr(err)
					}
					if err = bumpRevision(ctx, tx, now); err != nil {
						return BambinoIngestResult{}, dbErr(err)
					}
					revision, revErr := revisionTx(ctx, tx)
					if revErr != nil {
						return BambinoIngestResult{}, revErr
					}
					if err = tx.Commit(); err != nil {
						return BambinoIngestResult{}, dbErr(err)
					}
					return BambinoIngestResult{Duplicate: true, Revision: revision}, nil
				}
			}
			return commitBambinoDuplicate(ctx, tx)
		}
	case errors.Is(err, sql.ErrNoRows):
	default:
		return BambinoIngestResult{}, dbErr(err)
	}

	now := ISOTime(time.Now())
	postType, label := xsource.ClassifyText(p.Text)
	media := ""
	if len(p.MediaURLs) > 0 {
		media = p.MediaURLs[0]
	}
	quote := ""
	if p.Quote != nil {
		body, marshalErr := json.Marshal(bambinoQuoteJSON{
			ID:           p.Quote.ID,
			Unavailable:  p.Quote.Unavailable,
			AuthorHandle: p.Quote.AuthorHandle,
			AuthorName:   p.Quote.AuthorName,
			Text:         p.Quote.Text,
			PublishedAt:  p.Quote.PublishedAt,
			URL:          p.Quote.URL,
		})
		if marshalErr != nil {
			return BambinoIngestResult{}, dbErr(marshalErr)
		}
		quote = string(body)
	}
	repost := ""
	if p.Repost != nil {
		body, marshalErr := json.Marshal(bambinoRepostJSON{
			ID:           p.Repost.ID,
			AuthorHandle: p.Repost.AuthorHandle,
			AuthorName:   p.Repost.AuthorName,
			AuthorAvatar: validRepostAvatar(p.Repost.AuthorAvatar),
			PublishedAt:  p.Repost.PublishedAt,
			URL:          p.Repost.URL,
		})
		if marshalErr != nil {
			return BambinoIngestResult{}, dbErr(marshalErr)
		}
		repost = string(body)
	}

	replyID := strings.TrimSpace(p.ReplyToStatusID)
	replyHandle := strings.TrimPrefix(strings.TrimSpace(p.ReplyToHandle), "@")
	convID := strings.TrimSpace(p.ConversationID)
	written, err := tx.ExecContext(ctx, `INSERT INTO posts(id,source,account_handle,type,label,text,published_at,url,likes,reposts,replies,media_url,media_alt,raw_json,quote_json,repost_json,upstream_kind,reply_to_status_id,reply_to_handle,conversation_id)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET account_handle=excluded.account_handle,type=excluded.type,label=excluded.label,text=excluded.text,published_at=excluded.published_at,url=excluded.url,likes=excluded.likes,reposts=excluded.reposts,replies=excluded.replies,media_url=excluded.media_url,media_alt=excluded.media_alt,raw_json=excluded.raw_json,quote_json=excluded.quote_json,repost_json=excluded.repost_json,upstream_kind=COALESCE(NULLIF(excluded.upstream_kind,''), posts.upstream_kind),reply_to_status_id=COALESCE(excluded.reply_to_status_id,posts.reply_to_status_id),reply_to_handle=COALESCE(excluded.reply_to_handle,posts.reply_to_handle),conversation_id=COALESCE(excluded.conversation_id,posts.conversation_id)
WHERE lower(posts.account_handle)=lower(excluded.account_handle) OR posts.account_handle IS NULL`,
		p.ID, p.Source, nullable(p.AccountHandle), postType, label, p.Text, p.PublishedAt, p.URL, p.Likes, p.Reposts, p.Replies, nullable(media), nullable(p.MediaAlt), nullable(p.RawJSON), nullable(quote), nullable(repost), nullable(strings.TrimSpace(p.UpstreamKind)), nullable(replyID), nullable(replyHandle), nullable(convID))
	if err != nil {
		return BambinoIngestResult{}, dbErr(err)
	}
	if affected, rowErr := written.RowsAffected(); rowErr != nil {
		return BambinoIngestResult{}, dbErr(rowErr)
	} else if affected != 1 {
		return BambinoIngestResult{}, ErrIngestConflict
	}

	if err = replaceBambinoPostMedia(ctx, tx, p, now); err != nil {
		return BambinoIngestResult{}, dbErr(err)
	}
	if err = writeBambinoReplyParent(ctx, tx, p, now); err != nil {
		return BambinoIngestResult{}, dbErr(err)
	}
	if err = bumpRevision(ctx, tx, now); err != nil {
		return BambinoIngestResult{}, dbErr(err)
	}
	revision, err := revisionTx(ctx, tx)
	if err != nil {
		return BambinoIngestResult{}, err
	}
	if err = tx.Commit(); err != nil {
		return BambinoIngestResult{}, dbErr(err)
	}
	return BambinoIngestResult{Revision: revision}, nil
}

func (s *Store) normalizeBambinoPost(ctx context.Context, p *BambinoPost) {
	p.ID = strings.TrimSpace(p.ID)
	p.Source = strings.ToLower(strings.TrimSpace(p.Source))
	if p.Source == "" {
		p.Source = "x"
	}
	if p.Source == "x" {
		// Only X handles are configured accounts with a canonical spelling;
		// a Bilibili UP name is whatever the collector read.
		p.AccountHandle = s.canonicalXHandle(ctx, p.AccountHandle)
		p.URL = strings.ReplaceAll(p.URL, "twitter.com", "x.com")
	}
	p.MediaURLs = nonEmptyURLs(p.MediaURLs)
	if p.Quote != nil {
		p.Quote.MediaURLs = nonEmptyURLs(p.Quote.MediaURLs)
		if p.Source == "x" && (p.Quote.URL == "" || !strings.Contains(p.Quote.URL, p.Quote.ID)) {
			p.Quote.URL = "https://x.com/" + p.Quote.AuthorHandle + "/status/" + p.Quote.ID
		}
	}
	if p.Repost != nil && p.Repost.AuthorHandle != "" && (p.Repost.URL == "" || !strings.Contains(p.Repost.URL, p.Repost.ID)) {
		if p.Source == "bilibili" {
			p.Repost.URL = "https://t.bilibili.com/" + p.Repost.ID
		} else {
			p.Repost.URL = "https://x.com/" + p.Repost.AuthorHandle + "/status/" + p.Repost.ID
		}
	}
}

func replaceBambinoPostMedia(ctx context.Context, tx *sql.Tx, p BambinoPost, now string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM media_links WHERE owner_type='post' AND owner_id=?`, p.ID); err != nil {
		return err
	}
	if p.Source == "bilibili" {
		if err := linkBilibiliMedia(ctx, tx, p.ID, rolePostEmoji, p.Stickers, now); err != nil {
			return err
		}
		if err := linkBilibiliMedia(ctx, tx, p.ID, roleQuoteEmoji, p.QuoteStickers, now); err != nil {
			return err
		}
	}
	for i, url := range p.MediaURLs {
		kind := kindAt(p.MediaKinds, i)
		if err := replaceMediaLinkKind(ctx, tx, p.Source, url, "post", p.ID, "post-image", i, kind, now); err != nil {
			return err
		}
		if err := writeVideoFile(ctx, tx, p.ID, rolePostVideo, kindAt(p.MediaVideoURLs, i), kind, i, now); err != nil {
			return err
		}
	}
	if p.Quote != nil {
		for i, url := range p.Quote.MediaURLs {
			kind := kindAt(p.Quote.MediaKinds, i)
			if err := replaceMediaLinkKind(ctx, tx, p.Source, url, "post", p.ID, roleQuoteImage, i, kind, now); err != nil {
				return err
			}
			if err := writeVideoFile(ctx, tx, p.ID, roleQuoteVideo, kindAt(p.Quote.MediaVideoURLs, i), kind, i, now); err != nil {
				return err
			}
		}
	}
	if p.Repost != nil {
		if avatar := validRepostAvatar(p.Repost.AuthorAvatar); avatar != "" {
			if err := replaceMediaLink(ctx, tx, p.Source, avatar, "post", p.ID, roleRepostAvatar, 0, now); err != nil {
				return err
			}
		}
	}
	return nil
}

// IngestBambinoVideo upserts one collector-pushed upload and bumps the
// dashboard revision when the content changed. Duplicate content is a no-op.
func (s *Store) IngestBambinoVideo(ctx context.Context, v BambinoVideo) (BambinoIngestResult, error) {
	v.ID = strings.TrimSpace(v.ID)
	v.Source = strings.ToLower(strings.TrimSpace(v.Source))
	v.Title = strings.TrimSpace(v.Title)
	v.URL = strings.TrimSpace(v.URL)
	v.ThumbnailURL = strings.TrimSpace(v.ThumbnailURL)
	v.Kind = strings.TrimSpace(v.Kind)
	v.LiveStatus = strings.TrimSpace(v.LiveStatus)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return BambinoIngestResult{}, dbErr(err)
	}
	defer tx.Rollback()

	if fresh, claimErr := claimBambino(ctx, tx, v.Source+":video:"+v.ID, v.Sequence); claimErr != nil || !fresh {
		return BambinoIngestResult{Duplicate: !fresh}, claimErr
	}
	var storedRaw, storedSource sql.NullString
	var liveStatus string
	lookup := tx.QueryRowContext(ctx, `SELECT raw_json,source,COALESCE(live_status,'') FROM videos WHERE id=?`, v.ID)
	switch err = lookup.Scan(&storedRaw, &storedSource, &liveStatus); {
	case err == nil:
		if storedSource.Valid && storedSource.String != v.Source {
			return BambinoIngestResult{}, ErrIngestConflict
		}
		if sameBambinoEvent(storedRaw.String, v.IngestHash, v.Sequence, liveStatus == v.LiveStatus) {
			return commitBambinoDuplicate(ctx, tx)
		}
	case errors.Is(err, sql.ErrNoRows):
	default:
		return BambinoIngestResult{}, dbErr(err)
	}

	now := ISOTime(time.Now())
	var duration any
	if v.DurationSeconds > 0 {
		duration = v.DurationSeconds
	}
	var short any
	if v.IsShort != nil {
		short = *v.IsShort
	}
	written, err := tx.ExecContext(ctx, `INSERT INTO videos(id,source,title,published_at,scheduled_at,url,thumbnail_url,kind,is_upcoming,live_status,live_checked_at,duration_seconds,is_short,raw_json)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET title=excluded.title,published_at=excluded.published_at,scheduled_at=COALESCE(excluded.scheduled_at,videos.scheduled_at),url=excluded.url,thumbnail_url=COALESCE(excluded.thumbnail_url,videos.thumbnail_url),kind=excluded.kind,is_upcoming=excluded.is_upcoming,live_status=excluded.live_status,live_checked_at=excluded.live_checked_at,duration_seconds=COALESCE(excluded.duration_seconds,videos.duration_seconds),is_short=COALESCE(excluded.is_short,videos.is_short),raw_json=excluded.raw_json,refresh_requested_at=NULL
WHERE videos.source=?`,
		v.ID, v.Source, v.Title, v.PublishedAt, nullable(v.ScheduledAt), v.URL, nullable(v.ThumbnailURL), nullable(v.Kind), v.IsUpcoming, nullable(v.LiveStatus), now, duration, short, nullable(v.RawJSON), v.Source)
	if err != nil {
		return BambinoIngestResult{}, dbErr(err)
	}
	if affected, rowErr := written.RowsAffected(); rowErr != nil {
		return BambinoIngestResult{}, dbErr(rowErr)
	} else if affected != 1 {
		return BambinoIngestResult{}, ErrIngestConflict
	}

	if v.ThumbnailURL != "" {
		if err = replaceMediaLink(ctx, tx, v.Source, v.ThumbnailURL, "video", v.ID, "thumbnail", 0, now); err != nil {
			return BambinoIngestResult{}, dbErr(err)
		}
	}
	if err = bumpRevision(ctx, tx, now); err != nil {
		return BambinoIngestResult{}, dbErr(err)
	}
	revision, err := revisionTx(ctx, tx)
	if err != nil {
		return BambinoIngestResult{}, err
	}
	if err = tx.Commit(); err != nil {
		return BambinoIngestResult{}, dbErr(err)
	}
	return BambinoIngestResult{Revision: revision}, nil
}

func (s *Store) canonicalXHandle(ctx context.Context, handle string) string {
	handle = strings.TrimPrefix(strings.TrimSpace(handle), "@")
	if handle == "" {
		return ""
	}
	accounts, err := s.getXAccounts(ctx)
	if err != nil {
		return handle
	}
	for _, account := range accounts {
		if strings.EqualFold(account, handle) {
			return account
		}
	}
	return handle
}

func revisionTx(ctx context.Context, tx *sql.Tx) (int64, error) {
	var value string
	err := tx.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key='dashboard_revision'`).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, dbErr(err)
	}
	revision, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil {
		return 0, nil
	}
	return revision, nil
}

// The collector and the hosted bot can timestamp the same transition
// differently. Across transports, match the post or video stage. Within
// one transport, keep accepting content edits as before.
func sameBambinoEvent(raw, hash string, seq int64, sameStage bool) bool {
	var doc ingestHashJSON
	if hash == "" || raw == "" || json.Unmarshal([]byte(raw), &doc) != nil || doc.IngestHash == "" {
		return false
	}
	return doc.IngestHash == hash || (sameStage && (doc.Sequence > 0) != (seq > 0))
}

func nonEmptyURLs(urls []string) []string {
	out := make([]string, 0, len(urls))
	for _, url := range urls {
		if url = strings.TrimSpace(url); url != "" {
			out = append(out, url)
		}
	}
	return out
}

// writeBambinoReplyParent stores a collector-supplied parent status in the
// x_statuses pool when it carries enough to display (id + handle, and text,
// media or an avatar). Thin reply ids alone stay on the posts.reply_to_* columns.
func writeBambinoReplyParent(ctx context.Context, tx *sql.Tx, p BambinoPost, now string) error {
	parent := p.ReplyParent
	if parent == nil {
		return nil
	}
	id := strings.TrimSpace(parent.ID)
	handle := strings.TrimPrefix(strings.TrimSpace(parent.AuthorHandle), "@")
	if id == "" || handle == "" {
		return nil
	}
	hasBody := strings.TrimSpace(parent.Text) != "" || len(nonEmptyURLs(parent.MediaURLs)) > 0 || validRepostAvatar(parent.AuthorAvatar) != ""
	if !hasBody {
		return nil
	}
	url := strings.TrimSpace(parent.URL)
	if url == "" {
		url = "https://x.com/" + handle + "/status/" + id
	}
	url = strings.ReplaceAll(url, "twitter.com", "x.com")
	q := &xsource.Quote{
		ID:              id,
		AuthorHandle:    handle,
		AuthorName:      strings.TrimSpace(parent.AuthorName),
		Text:            parent.Text,
		PublishedAt:     strings.TrimSpace(parent.PublishedAt),
		URL:             url,
		MediaURLs:       nonEmptyURLs(parent.MediaURLs),
		AuthorAvatarURL: validRepostAvatar(parent.AuthorAvatar),
	}
	_, err := writeRepliedStatus(ctx, tx, q, p.PublishedAt, now)
	return err
}
