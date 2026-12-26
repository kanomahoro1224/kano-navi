package ingest

import (
	"encoding/json"
	"strings"

	xsource "github.com/yexca/kano-navi/backend/internal/source/x"
	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
)

type batchRequest struct {
	Schema  int            `json:"schema"`
	BatchID string         `json:"batch_id"`
	SentAt  string         `json:"sent_at"`
	Source  string         `json:"source"`
	Events  []eventRequest `json:"events"`
}

type eventRequest struct {
	sequence        int64           // Only the signed event.created envelope sets this.
	replyMedia      []string        // Only attachments explicitly attributed to the direct parent.
	bilibili        *feedBilibili   // Optional details from the signed feed.
	ID              string          `json:"id"`
	Platform        string          `json:"platform"`
	Kind            string          `json:"kind"`
	PublishedAt     string          `json:"published_at"`
	ScheduledAt     string          `json:"scheduled_at"`
	URL             string          `json:"url"`
	Author          authorRequest   `json:"author"`
	Text            string          `json:"text"`
	Title           string          `json:"title"`
	Media           []mediaRequest  `json:"media"`
	ThumbnailURL    string          `json:"thumbnail_url"`
	DurationSeconds int             `json:"duration_seconds"`
	IsShort         *bool           `json:"is_short"`
	Quote           *nestedRequest  `json:"quote"`
	Retweet         *nestedRequest  `json:"retweet"`
	InReplyTo       *replyToRequest `json:"in_reply_to"`
	Metrics         metricRequest   `json:"metrics"`
	Raw             json.RawMessage `json:"raw"`
}

// replyToRequest names the status this post answers, when the collector saw a
// reply. Handle is the replied-to account; StatusID is that status's id.
type replyToRequest struct {
	StatusID string `json:"status_id"`
	Handle   string `json:"handle"`
}

type authorRequest struct {
	Handle      string `json:"handle"`
	ExternalID  string `json:"external_id"`
	DisplayName string `json:"display_name"`
	ProfileURL  string `json:"profile_url"`
	AvatarURL   string `json:"avatar_url"`
}

type mediaRequest struct {
	altText    string
	fileURL    string // Validated X MP4 paired with this poster.
	Type       string `json:"type"`
	URL        string `json:"url"`
	PreviewURL string `json:"preview_url"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
}

type nestedRequest struct {
	title       string
	ID          string         `json:"id"`
	URL         string         `json:"url"`
	Author      authorRequest  `json:"author"`
	PublishedAt string         `json:"published_at"`
	Text        string         `json:"text"`
	Media       []mediaRequest `json:"media"`
}

type metricRequest struct {
	Likes   int `json:"likes"`
	Reposts int `json:"reposts"`
	Replies int `json:"replies"`
}

type rejection struct {
	Index   int    `json:"index"`
	ID      string `json:"id,omitempty"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type batchResponse struct {
	OK         bool        `json:"ok"`
	Accepted   int         `json:"accepted"`
	Duplicates int         `json:"duplicates"`
	Rejected   []rejection `json:"rejected"`
	Revision   int64       `json:"revision"`
	RunID      string      `json:"runId,omitempty"`
}

func replyToOf(event eventRequest) (statusID, handle string) {
	if event.InReplyTo != nil {
		statusID = strings.TrimSpace(event.InReplyTo.StatusID)
		handle = strings.TrimPrefix(strings.TrimSpace(event.InReplyTo.Handle), "@")
	}
	if statusID != "" || handle != "" {
		return statusID, handle
	}
	return replyToFromRaw(event.Raw)
}

// conversationOf reads a conversation / thread root id from the event raw.
func conversationOf(event eventRequest) string {
	if len(event.Raw) == 0 {
		return ""
	}
	var doc map[string]any
	if json.Unmarshal(event.Raw, &doc) != nil {
		return ""
	}
	twitter, _ := doc["twitter"].(map[string]any)
	if twitter == nil {
		twitter = doc
	}
	for _, key := range []string{"conversation_id", "conversationID", "conversationId"} {
		if text := rawReplyString(twitter, key); text != "" {
			return text
		}
		if text := rawReplyString(doc, key); text != "" {
			return text
		}
	}
	return ""
}

// replyParentOf builds a pooled parent when the collector nested a full status
// (quote-shaped) under in_reply_to / raw. Thin id+handle alone returns nil.
func replyParentOf(event eventRequest) *sqlite.BambinoReplyParent {
	statusID, handle := replyToOf(event)
	parent := nestedParentFromRaw(event.Raw)
	if parent == nil && len(event.replyMedia) > 0 {
		parent = &sqlite.BambinoReplyParent{}
	}
	if parent == nil {
		return nil
	}
	if parent.ID == "" {
		parent.ID = statusID
	}
	if parent.AuthorHandle == "" {
		parent.AuthorHandle = handle
	}
	if parent.ID == "" || parent.AuthorHandle == "" {
		return nil
	}
	if event.sequence > 0 && ((statusID != "" && parent.ID != statusID) || (handle != "" && !strings.EqualFold(handle, parent.AuthorHandle))) {
		return nil
	}
	parent.MediaURLs = append(parent.MediaURLs, event.replyMedia...)
	if strings.TrimSpace(parent.Text) == "" && len(parent.MediaURLs) == 0 && parent.AuthorAvatar == "" {
		return nil
	}
	return parent
}

func nestedParentFromRaw(raw json.RawMessage) *sqlite.BambinoReplyParent {
	if len(raw) == 0 {
		return nil
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	candidates := []any{
		doc["in_reply_to"],
		doc["replying_to_status"],
		doc["reply_to"],
	}
	if twitter, _ := doc["twitter"].(map[string]any); twitter != nil {
		candidates = append(candidates,
			twitter["in_reply_to"],
			twitter["replying_to_status"],
			twitter["reply_to"],
			twitter["legacy"],
		)
	}
	for _, c := range candidates {
		m, _ := c.(map[string]any)
		if m == nil {
			continue
		}
		// Skip pure id maps without wording/media/avatar.
		text := rawReplyString(m, "text", "full_text", "fullText")
		avatar := rawReplyString(m, "author_avatar_url", "avatar_url", "avatarUrl", "profile_image_url_https", "profileImageUrl")
		id := rawReplyString(m, "status_id", "statusId", "id", "id_str", "post")
		handle := strings.TrimPrefix(rawReplyString(m, "handle", "screen_name", "screenName", "author_handle"), "@")
		if author, _ := m["author"].(map[string]any); author != nil {
			if handle == "" {
				handle = strings.TrimPrefix(rawReplyString(author, "handle", "screen_name", "screenName"), "@")
			}
			if avatar == "" {
				avatar = rawReplyString(author, "avatar_url", "avatarUrl", "profile_image_url_https")
			}
		}
		media := mediaURLsFromAny(m["media"])
		if text == "" && len(media) == 0 && avatar == "" {
			continue
		}
		if id == "" && handle == "" {
			continue
		}
		name := rawReplyString(m, "display_name", "displayName", "name", "author_name")
		if author, ok := m["author"].(string); ok && name == "" {
			name = author
		}
		if author, _ := m["author"].(map[string]any); author != nil && name == "" {
			name = rawReplyString(author, "display_name", "displayName", "name")
		}
		published := rawReplyString(m, "published_at", "publishedAt", "created_at", "createdAt")
		url := rawReplyString(m, "url")
		return &sqlite.BambinoReplyParent{
			ID:           id,
			AuthorHandle: handle,
			AuthorName:   name,
			AuthorAvatar: avatar,
			Text:         text,
			PublishedAt:  published,
			URL:          url,
			MediaURLs:    media,
		}
	}
	return nil
}

func mediaURLsFromAny(v any) []string {
	switch items := v.(type) {
	case []any:
		out := make([]string, 0, len(items))
		for _, item := range items {
			switch m := item.(type) {
			case string:
				if u := strings.TrimSpace(m); u != "" {
					out = append(out, u)
				}
			case map[string]any:
				if u := rawReplyString(m, "url", "preview_url", "previewUrl", "media_url_https"); u != "" {
					out = append(out, u)
				}
			}
		}
		return out
	case []string:
		return items
	default:
		return nil
	}
}

func replyToFromRaw(raw json.RawMessage) (statusID, handle string) {
	if len(raw) == 0 {
		return "", ""
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		return "", ""
	}
	twitter, _ := doc["twitter"].(map[string]any)
	if twitter == nil {
		twitter = doc
	}
	statusID = rawReplyString(twitter, "in_reply_to_status_id", "replying_to_status", "replyingToID")
	handle = strings.TrimPrefix(rawReplyString(twitter, "in_reply_to_screen_name", "replying_to", "replyingTo"), "@")
	return statusID, handle
}

func rawReplyString(obj map[string]any, keys ...string) string {
	for _, key := range keys {
		switch value := obj[key].(type) {
		case string:
			if text := strings.TrimSpace(value); text != "" {
				return text
			}
		case map[string]any:
			if text := rawReplyString(value, "screen_name", "screenName", "handle"); text != "" {
				return text
			}
		}
	}
	return ""
}

// bambinoUpstreamKind is the X source's status kind for a collector event:
// self_reply when the account continues its own thread, reply when it answers
// someone else. An event with no reply fields leaves the kind unset, so a
// later retry can still fill it. Quotes and reposts keep their event kind;
// a quote that is also a reply still records the reply here.
func bambinoUpstreamKind(source, account string, event eventRequest) string {
	if source != "x" {
		return ""
	}
	statusID, replyHandle := replyToOf(event)
	if replyHandle == "" && statusID == "" {
		return ""
	}
	account = strings.TrimPrefix(strings.TrimSpace(account), "@")
	if replyHandle != "" && strings.EqualFold(replyHandle, account) {
		return xsource.StatusSelfReply
	}
	return xsource.StatusReply
}
