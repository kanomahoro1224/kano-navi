package ingest

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	bilisource "github.com/yexca/kano-navi/backend/internal/source/bilibili"
	xsource "github.com/yexca/kano-navi/backend/internal/source/x"
)

// feedEvent is the data in a BambinoStatus event.created message. The
// archive key is different from the board ID for live events and Bilibili
// uploads. Metadata is optional and private to the source.
type feedEvent struct {
	Seq            int64           `json:"seq"`
	Key            string          `json:"key"`
	Platform       string          `json:"platform"`
	CreatorID      string          `json:"creator_id"`
	CreatorName    string          `json:"creator_name"`
	CreatorProfile string          `json:"creator_profile_url"`
	CreatorAvatar  string          `json:"creator_avatar_url"`
	Kind           string          `json:"kind"`
	PublishedAt    string          `json:"published_at"`
	Title          string          `json:"title"`
	Text           string          `json:"text"`
	URL            string          `json:"url"`
	Media          []feedMedia     `json:"media"`
	Reference      *feedReference  `json:"reference"`
	Metadata       json.RawMessage `json:"metadata"`
}

type feedMedia struct {
	Kind         string   `json:"kind"`
	Source       string   `json:"source"`
	SourcePostID string   `json:"source_post_id"`
	URL          string   `json:"url"`
	Preview      string   `json:"preview_url"`
	AltText      string   `json:"alt_text"`
	Width        int      `json:"width"`
	Height       int      `json:"height"`
	Duration     float64  `json:"duration_seconds"`
	Fallbacks    []string `json:"fallback_urls"`
}

type feedReference struct {
	ID              string         `json:"id"`
	Author          string         `json:"author"`
	AuthorID        string         `json:"author_id"`
	AuthorHandle    string         `json:"author_handle"`
	AuthorAvatarURL string         `json:"author_avatar_url"`
	PublishedAt     string         `json:"published_at"`
	Quote           *feedReference `json:"quote"`
	Title           string         `json:"title"`
	Text            string         `json:"text"`
	URL             string         `json:"url"`
}

type feedMetadata struct {
	Twitter struct {
		ScreenName string `json:"screen_name"`
		ReplyID    string `json:"in_reply_to_status_id"`
	} `json:"twitter"`
	Youtube struct {
		Title     string `json:"title"`
		Thumbnail string `json:"thumbnail_url"`
		Scheduled string `json:"scheduled_start_time"`
		Duration  int    `json:"duration_seconds"`
	} `json:"youtube"`
	Bilibili feedBilibili `json:"bilibili"`
}

type feedBilibili struct {
	BVID                 string               `json:"bvid"`
	AID                  string               `json:"aid"`
	Description          string               `json:"description"`
	Thumbnail            string               `json:"thumbnail_url"`
	Duration             int                  `json:"duration_seconds"`
	PubAction            string               `json:"pub_action"`
	Nodes                bilisource.TextNodes `json:"rich_text_nodes"`
	ReferenceNodes       bilisource.TextNodes `json:"reference_rich_text_nodes"`
	ReferenceUnavailable bool                 `json:"reference_unavailable"`
}

var feedStatusPath = regexp.MustCompile(`^/([A-Za-z0-9_]{1,15})/status/([0-9]+)(?:/.*)?$`)

func (e eventRequest) addPostDetails(raw map[string]any) (stickers, quoteStickers []string) {
	if e.bilibili == nil {
		return nil, nil
	}
	if nodes := e.bilibili.Nodes; len(nodes) > 0 {
		stickers = nodes.Stickers()
		raw["nodes"], raw["title"] = nodes, e.Title
	}
	if nodes := e.bilibili.ReferenceNodes; len(nodes) > 0 && e.Quote != nil {
		quoteStickers = nodes.Stickers()
		raw["orig"] = map[string]any{"nodes": nodes, "title": e.Quote.title}
	}
	return stickers, quoteStickers
}

func (b feedBilibili) addVideoDetails(raw map[string]any) {
	if aid, err := strconv.ParseInt(b.AID, 10, 64); err == nil && aid > 0 {
		raw["aid"] = aid
	}
	if description := bilisource.BoundedDescription(b.Description); description != "" {
		raw["description"] = description
	}
}

// While the collector and webhook overlap, both must address the same
// Bilibili post, including the pending translation and notification.
func alignCollectorDynamic(e eventRequest) eventRequest {
	if e.Platform != "bilibili" || e.Author.ExternalID == "" || (e.Kind != "post" && e.Kind != "repost" && e.Kind != "quote") {
		return e
	}
	if id, ok := bilisource.ParseDynamicID(e.ID); ok && id == e.ID {
		d := bilisource.Dynamic{IDStr: id}
		e.ID, e.URL, e.Author.Handle = d.PostID(), d.URL(), e.Author.ExternalID
		if e.Kind == "repost" && e.Retweet != nil {
			e.Kind, e.Quote, e.Retweet = "quote", e.Retweet, nil
		}
		if e.Quote != nil {
			if nested, ok := bilisource.ParseDynamicID(e.Quote.ID); ok {
				d := bilisource.Dynamic{IDStr: nested}
				e.Quote.ID, e.Quote.URL = d.PostID(), d.URL()
			}
		}
	}
	return e
}

func statusHandle(raw, id string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return ""
	}
	host := strings.TrimPrefix(u.Host, "www.")
	if host != "x.com" && host != "twitter.com" {
		return ""
	}
	match := feedStatusPath.FindStringSubmatch(u.EscapedPath())
	if match == nil || match[2] != id {
		return ""
	}
	return match[1]
}

func (f feedEvent) event(now time.Time) (eventRequest, error) {
	id, ok := strings.CutPrefix(f.Key, f.Platform+":")
	if !ok || id == "" || len(id) > 256 || strings.TrimSpace(f.CreatorID) == "" {
		return eventRequest{}, errors.New("invalid archive key or creator")
	}
	published, err := time.Parse(time.RFC3339, f.PublishedAt)
	if err != nil || published.After(now.Add(10*time.Minute)) {
		return eventRequest{}, errors.New("invalid publication time")
	}
	var metadata feedMetadata
	if len(f.Metadata) > 0 && json.Unmarshal(f.Metadata, &metadata) != nil {
		return eventRequest{}, errors.New("invalid platform metadata")
	}
	e := eventRequest{
		sequence: f.Seq, Platform: f.Platform, Kind: f.Kind, ID: id, PublishedAt: f.PublishedAt,
		Title: f.Title, Text: f.Text, URL: f.URL, Raw: f.Metadata,
		Author: authorRequest{Handle: f.CreatorName, DisplayName: f.CreatorName, ExternalID: f.CreatorID, ProfileURL: f.CreatorProfile, AvatarURL: f.CreatorAvatar},
	}
	switch f.Platform {
	case "twitter":
		e.Platform = "x"
		e.Author.Handle = statusHandle(f.URL, id)
		if e.Author.Handle == "" {
			return eventRequest{}, errors.New("invalid status URL")
		}
		if name := metadata.Twitter.ScreenName; name != "" && !strings.EqualFold(name, e.Author.Handle) {
			return eventRequest{}, errors.New("status author mismatch")
		}
	case "youtube":
		e.ID = strings.TrimSuffix(id, ":"+f.Kind)
		if !youtubeIDPattern.MatchString(e.ID) || !videoKinds[e.Kind] {
			return eventRequest{}, errors.New("invalid YouTube event")
		}
		e.URL = "https://www.youtube.com/watch?v=" + e.ID
		if strings.TrimSpace(e.Title) == "" {
			e.Title = metadata.Youtube.Title
		}
		e.ThumbnailURL = metadata.Youtube.Thumbnail
		e.DurationSeconds = metadata.Youtube.Duration
		e.ScheduledAt = metadata.Youtube.Scheduled
		return e, nil
	case "bilibili":
		e.Author.Handle = f.CreatorID
		e.bilibili = &metadata.Bilibili
		if bilibiliLiveKinds[e.Kind] {
			room, valid := strings.CutPrefix(e.URL, "https://live.bilibili.com/")
			if !valid || !bilibiliPostIDPattern.MatchString(strings.TrimSuffix(room, "/")) {
				return eventRequest{}, errors.New("invalid live room")
			}
			e.DurationSeconds = metadata.Bilibili.Duration
			return e, nil
		}
		if f.Kind == "video" {
			e, err = f.upload(e, metadata)
			if err != nil || e.Kind == "video" {
				return e, err
			}
		}
		if parsed, valid := bilisource.ParseDynamicID(id); !valid || parsed != id {
			return eventRequest{}, errors.New("invalid dynamic ID")
		}
		// Use the same post and translation IDs as the scheduled reader.
		dynamic := bilisource.Dynamic{IDStr: id}
		e.ID, e.URL = dynamic.PostID(), dynamic.URL()
		e.Text = metadata.Bilibili.Nodes.Wording(e.Title, e.Text)
		if e.Text == "" && len(metadata.Bilibili.Nodes) == 0 && len(f.Media) == 0 && f.Reference == nil {
			e.Text = metadata.Bilibili.PubAction
		}
	default:
		return eventRequest{}, errors.New("unsupported platform")
	}
	return f.post(e, metadata.Twitter.ReplyID)
}

func (f feedEvent) upload(e eventRequest, metadata feedMetadata) (eventRequest, error) {
	bvid := metadata.Bilibili.BVID
	e.ThumbnailURL = metadata.Bilibili.Thumbnail
	e.DurationSeconds = metadata.Bilibili.Duration
	for _, item := range f.Media {
		if item.Kind != "video" || (item.Source != "" && item.Source != "main") || !item.belongsTo(e.ID) {
			continue
		}
		if id, ok := bilisource.ParseBVID(item.URL); ok {
			if bvid != "" && bvid != id {
				return eventRequest{}, errors.New("conflicting Bilibili upload IDs")
			}
			bvid = id
			e.ThumbnailURL = cmp.Or(e.ThumbnailURL, item.Preview)
			e.DurationSeconds = cmp.Or(e.DurationSeconds, int(item.Duration))
			break
		}
	}
	if bvid == "" {
		// Deleted cards may have only a link to the original dynamic.
		if linked, ok := bilisource.ParseDynamicID(f.URL); !ok || linked != e.ID {
			return eventRequest{}, errors.New("missing Bilibili upload")
		}
		e.Kind = "post"
		return e, nil
	}
	if parsed, ok := bilisource.ParseBVID(bvid); !ok || parsed != bvid {
		return eventRequest{}, errors.New("invalid Bilibili upload ID")
	}
	e.ID, e.URL = bvid, "https://www.bilibili.com/video/"+bvid
	return e, nil
}

func (item feedMedia) belongsTo(id string) bool {
	return item.SourcePostID == "" || item.SourcePostID == strings.TrimPrefix(id, bilisource.PostPrefix)
}

func (ref feedReference) nested(platform string) (*nestedRequest, error) {
	nested := &nestedRequest{
		ID: ref.ID, URL: ref.URL, Text: ref.Text, PublishedAt: ref.PublishedAt,
		Author: authorRequest{ExternalID: ref.AuthorID, DisplayName: ref.Author, AvatarURL: ref.AuthorAvatarURL},
	}
	if platform == "twitter" {
		handle := statusHandle(ref.URL, ref.ID)
		if handle == "" || (ref.AuthorHandle != "" && !strings.EqualFold(ref.AuthorHandle, handle)) {
			return nil, errors.New("invalid referenced status")
		}
		nested.Author.Handle = handle
	} else if parsed, ok := bilisource.ParseDynamicID(ref.ID); ok && parsed == ref.ID {
		dynamic := bilisource.Dynamic{IDStr: ref.ID}
		nested.ID, nested.URL = dynamic.PostID(), dynamic.URL()
		nested.Author.Handle = ref.AuthorID
	} else {
		return nil, errors.New("invalid referenced dynamic")
	}
	return nested, nil
}

func (f feedEvent) post(e eventRequest, replyID string) (eventRequest, error) {
	var nested *nestedRequest
	if ref := f.Reference; ref != nil && (f.Kind == "quote" || f.Kind == "repost") {
		var err error
		nested, err = ref.nested(f.Platform)
		if err != nil {
			return eventRequest{}, err
		}
		if f.Platform == "bilibili" {
			// A Bilibili forward keeps the author's own comment above a quote.
			e.Kind = "quote"
			nested.title = ref.Title
			nested.Text = e.bilibili.ReferenceNodes.Wording(ref.Title, ref.Text)
		}
		if e.Kind == "quote" {
			e.Quote = nested
		} else {
			e.Retweet = nested
			if ref.Quote != nil {
				e.Quote, err = ref.Quote.nested(f.Platform)
				if err != nil {
					return eventRequest{}, err
				}
			}
		}
	}
	for _, item := range f.Media {
		image := mediaRequest{Type: "photo", URL: item.URL, Width: item.Width, Height: item.Height, altText: item.AltText}
		if item.Kind != "photo" && item.Kind != "image" {
			// Bilibili supplies the cover as a separate photo. Only X links
			// playable MP4 files to their posters in the board's cache.
			if f.Platform != "twitter" {
				continue
			}
			image.URL = item.Preview
			if strings.HasPrefix(item.URL, "https://pbs.twimg.com/") {
				image.URL = item.URL
			}
			if item.Kind == "video" || item.Kind == "animated_gif" || item.Kind == "gif" {
				image.Type = xsource.MediaVideo
				if item.Kind != "video" {
					image.Type = xsource.MediaGIF
				}
				image.fileURL = xsource.VideoFileURL(item.URL)
				for _, url := range item.Fallbacks {
					if image.fileURL != "" {
						break
					}
					image.fileURL = xsource.VideoFileURL(url)
				}
			}
		}
		if strings.TrimSpace(image.URL) == "" {
			continue
		}
		switch {
		case (item.Source == "" || item.Source == "main") && item.belongsTo(e.ID):
			e.Media = append(e.Media, image)
		case item.Source == "quote" && e.Quote != nil && item.belongsTo(e.Quote.ID):
			e.Quote.Media = append(e.Quote.Media, image)
		case item.Source == "repost" && f.Kind == "repost" && nested != nil && item.belongsTo(nested.ID):
			nested.Media = append(nested.Media, image)
		case item.Source == "reply" && f.Platform == "twitter" && replyID != "" && item.SourcePostID == replyID:
			e.replyMedia = append(e.replyMedia, image.URL)
		}
	}
	return e, nil
}
