package sqlite

import (
	"net/url"
	"strings"
)

type Post struct {
	ID            string
	Source        string
	AccountHandle *string
	Type          string
	Label         *string
	Text          string
	PublishedAt   string
	URL           string
	Likes         int64
	Reposts       int64
	Replies       int64
	MediaURL      *string
	MediaAlt      *string
	AccountURL    *string
	Media         []PostMedia
	// Repost is the original status of a repost, nil for every other kind.
	Repost *PostBoardRepost
	// UpstreamKind is what X says the status is (top_level, self_reply, reply,
	// repost), or nil when unknown or not from X.
	UpstreamKind *string
	// ReplyTo names the target of an X reply, when raw_json carried it.
	ReplyTo        *PostReplyTo
	MediaID        *string
	MediaStatus    string
	MediaSourceURL *string
	// Promoted marks a pooled status (a related account's or one an own
	// account reposted) promoted onto the board, which is not one of Kano's
	// own posts.
	Promoted bool
	// DeletedOnX marks an X post that X no longer has, which public reads
	// list only while posts_show_deleted or the operator shows it.
	DeletedOnX bool
	// RepostedBy lists the own accounts that reposted a promoted post, first
	// sighting first; it is empty for every other post.
	RepostedBy []string
	// Translations resolves the text's translations by precedence.
	Translations TranslationSet
	// Quote is the status the post quotes, nil when it quotes none.
	Quote *PostQuote
	// Rich is the original wording with its stickers, only for a Bilibili
	// dynamic that has any (see placeStickers).
	Rich []RichSegment
}

// PostBoardRepost is the stored projection of a reposted status: the account the
// wording and images belong to, not the account that reposted it.
type PostBoardRepost struct {
	ID           string `json:"id"`
	AuthorHandle string `json:"authorHandle"`
	AuthorName   string `json:"authorName"`
	AuthorAvatar string `json:"authorAvatar"`
	PublishedAt  string `json:"publishedAt"`
	URL          string `json:"url"`
}

// PostReplyTo identifies the status or account an X reply responds to.
type PostReplyTo struct {
	Handle   string `json:"handle,omitempty"`
	StatusID string `json:"statusId,omitempty"`
	URL      string `json:"url,omitempty"`
}

// validRepostAvatar keeps only an X profile-image URL: a public page must not
// fetch an image from a host the board does not control.
func validRepostAvatar(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "pbs.twimg.com" || u.User != nil || !strings.HasPrefix(u.Path, "/profile_images/") {
		return ""
	}
	return raw
}

// PostQuote is the stored projection of a quoted status. Media lists only
// its ready cached images; an Unavailable quote has just its ID and URL.
type PostQuote struct {
	ID           string `json:"id"`
	AuthorHandle string `json:"authorHandle"`
	AuthorName   string `json:"authorName"`
	Text         string `json:"text"`
	PublishedAt  string `json:"publishedAt"`
	URL          string `json:"url"`
	Unavailable  bool   `json:"unavailable"`
	// DeletedOnX marks a status X no longer has (upstream_deleted_at on its
	// pooled status or stored post); the stored projection never carries it.
	DeletedOnX bool `json:"-"`
	Media      []PostMedia
	// Translations are the stored post's of the same status ID, so a quote
	// of a tracked account's post carries that post's translations.
	Translations TranslationSet `json:"-"`
	// Rich is the forwarded dynamic's wording with its stickers, as a
	// post's Rich.
	Rich []RichSegment `json:"-"`
}

type PostMedia struct {
	ID        *string
	URL       *string
	Status    string
	SourceURL *string
	Alt       *string
	Position  int64
	Width     *int64
	Height    *int64
	// Kind is what an X image shows: photo, or the thumbnail of a video or
	// gif. Every other image is a photo.
	Kind string
	// VideoURL is the media route of a cached video or GIF file.
	VideoURL *string
}
