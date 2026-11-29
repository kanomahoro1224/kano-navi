package ingest

import (
	"encoding/json"
	"strings"

	xsource "github.com/yexca/kano-navi/backend/internal/source/x"
)

type batchRequest struct {
	Schema  int            `json:"schema"`
	BatchID string         `json:"batch_id"`
	SentAt  string         `json:"sent_at"`
	Source  string         `json:"source"`
	Events  []eventRequest `json:"events"`
}

type eventRequest struct {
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
	Type       string `json:"type"`
	URL        string `json:"url"`
	PreviewURL string `json:"preview_url"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
}

type nestedRequest struct {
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
