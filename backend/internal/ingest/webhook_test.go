package ingest

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/yexca/kano-navi/backend/internal/httpapi"
	"github.com/yexca/kano-navi/backend/internal/push"
	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
)

const webhookPath = "/api/ingest/bambino"

func webhookRequest(key []byte, id string, seconds int64, body []byte) *http.Request {
	req := httptest.NewRequest(http.MethodPost, webhookPath, bytes.NewReader(body))
	stamp := strconv.FormatInt(seconds, 10)
	req.Header.Set("Webhook-Id", id)
	req.Header.Set("Webhook-Timestamp", stamp)
	mac := hmac.New(sha256.New, key)
	mac.Write(append([]byte(id+"."+stamp+"."), body...))
	req.Header.Set("Webhook-Signature", "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	return req
}

func TestWebhookProbeAndAuthentication(t *testing.T) {
	const now = 1790000000
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	got, err := DecodeWebhookSecret("whsec_" + base64.StdEncoding.EncodeToString(key))
	if err != nil || !bytes.Equal(got, key) {
		t.Fatal("issued secret not decoded")
	}
	for _, value := range []string{"not-a-webhook-key", "whsec_", "whsec_YQ==", "whsec_!"} {
		if _, err := DecodeWebhookSecret(value); err == nil {
			t.Fatal("accepted invalid secret")
		}
	}
	module := &Module{webhook: key, tolerance: 5 * time.Minute, now: func() time.Time { return time.Unix(now, 0) }}
	body := []byte(`{"type":"webhook.test","timestamp":1790000000,"data":{"consumer":"Example","message":"BambinoStatus 连通性测试"}}`)
	const id = "test_0123456789abcdef"
	// Produced by BambinoStatus feed.signing.sign for bytes 0..31.
	const signature = "v1,gsEkhulGnzsRviym0dV5GAKbxnPiZVLIW5qxwk8YATE="
	for _, tc := range []struct {
		name   string
		status int
		change func(*http.Request)
	}{
		{"probe", 204, func(r *http.Request) { r.Header.Set("Webhook-Signature", "v2,other "+signature) }},
		{"modified id", 401, func(r *http.Request) { r.Header.Set("Webhook-Id", "test_other") }},
		{"modified body", 401, func(r *http.Request) {
			r.Body = httptest.NewRequest("POST", "/", bytes.NewReader(append(body, ' '))).Body
		}},
		{"missing signature", 401, func(r *http.Request) { r.Header.Del("Webhook-Signature") }},
		{"wrong key", 401, func(r *http.Request) { r.Header.Set("Webhook-Signature", "v1,YQ==") }},
		{"wrong version", 401, func(r *http.Request) { r.Header.Set("Webhook-Signature", "v2,"+signature[3:]) }},
		{"internal route disabled", 404, func(r *http.Request) { r.URL.Path = "/internal/ingest/bambino" }},
		{"get", 405, func(r *http.Request) { r.Method = "GET" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := webhookRequest(key, id, now, body)
			tc.change(r)
			w := httptest.NewRecorder()
			module.ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatalf("status %d, expected %d", w.Code, tc.status)
			}
		})
	}
	for _, stamp := range []int64{now - 301, now + 301} {
		w := httptest.NewRecorder()
		module.ServeHTTP(w, webhookRequest(key, id, stamp, body))
		if w.Code != 401 {
			t.Fatalf("clock skew accepted: %d", w.Code)
		}
	}
	for _, off := range []*Module{nil, {secret: key}} {
		w := httptest.NewRecorder()
		off.ServeHTTP(w, webhookRequest(key, id, now, body))
		if w.Code != 404 {
			t.Fatalf("disabled webhook: %d", w.Code)
		}
	}
}

func TestWebhookEventProjection(t *testing.T) {
	now := time.Unix(1790000000, 0)
	f := feedEvent{Seq: 1, Platform: "twitter", Key: "twitter:10001", CreatorID: "11", CreatorName: "Artist", Kind: "quote", URL: "https://x.com/artist/status/10001", PublishedAt: now.Format(time.RFC3339), Text: "Comment",
		Metadata: json.RawMessage(`{"twitter":{"screen_name":"artist"}}`),
		Media: []feedMedia{
			{Kind: "video", Source: "main", URL: "https://example.invalid/sample.mp4", Preview: "https://example.invalid/frame.jpg"},
			{Kind: "photo", Source: "quote", URL: "https://example.invalid/quote.jpg"},
			{Kind: "photo", Source: "reply", URL: "https://example.invalid/reply.jpg"},
		},
		Reference: &feedReference{ID: "222", Author: "Other", Text: "Original", URL: "https://x.com/other/status/222"},
	}
	x, err := f.event(now)
	if err != nil || x.Platform != "x" || x.ID != "10001" || x.Author.Handle != "artist" || x.Quote == nil || x.Quote.Author.Handle != "other" || len(x.Media) != 1 || x.Media[0].URL != f.Media[0].Preview || len(x.Quote.Media) != 1 {
		t.Fatalf("quote: %+v, %v", x, err)
	}
	f.Kind = "repost"
	f.Media[1].Source = "repost"
	r, err := f.event(now)
	if err != nil || r.Retweet == nil || r.Retweet.Text != "Original" || len(r.Retweet.Media) != 1 {
		t.Fatal("lost reference")
	}
	for _, raw := range []string{"https://x.com/artist/status/123", "https://example.invalid/artist/status/10001", "https://x.com/other/status/10001"} {
		bad := f
		bad.URL = raw
		if _, err := bad.event(now); err == nil {
			t.Fatalf("accepted mismatched status %q", raw)
		}
	}
	f.Platform = "bilibili"
	f.Key = "bilibili:1150000000000000000"
	f.Reference.ID = "1149999999999999999"
	f.Reference.URL = "https://t.bilibili.com/" + f.Reference.ID
	forward, err := f.event(now)
	if err != nil {
		t.Fatal(err)
	}
	post, _, rejected := normalize(forward, now)
	if rejected != nil || post.ID != "bilibili-1150000000000000000" || post.AccountHandle != f.CreatorID || post.Text != f.Text || post.Quote == nil || post.Quote.ID != "bilibili-"+f.Reference.ID || len(post.Quote.MediaURLs) != 1 {
		t.Fatalf("forward: %+v %v", post, rejected)
	}
	f.Kind = "video"
	f.Key = "bilibili:23000"
	f.Media = []feedMedia{{Source: "main", Kind: "video", URL: "https://www.bilibili.com/video/BV1aaaaaaaaa", Preview: "https://i0.hdslb.com/test.jpg", Duration: 63.5}}
	v, err := f.event(now)
	if err != nil || v.ID != "BV1aaaaaaaaa" || v.ThumbnailURL != f.Media[0].Preview || v.DurationSeconds != 63 {
		t.Fatalf("upload: %+v %v", v, err)
	}
	f.Media[0].Source = "repost"
	if _, err = f.event(now); err == nil {
		t.Fatal("used quoted video as upload")
	}
	f.Kind = "live_end"
	f.Key = "bilibili:11:123:live_end"
	f.URL = "https://live.bilibili.com/22"
	f.Metadata = json.RawMessage(`{"bilibili":{"duration_seconds":72}}`)
	live, err := f.event(now)
	if err != nil || live.ID != "11:123:live_end" || live.DurationSeconds != 72 {
		t.Fatalf("live: %+v %v", live, err)
	}
}

func TestWebhookThroughBoard(t *testing.T) {
	path := filepath.Join(t.TempDir(), "webhook.sqlite")
	s, err := sqlite.OpenStandalone(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Unix(1790000000, 0)
	key := bytes.Repeat([]byte{7}, 32)
	queue := push.NewQueue(s)
	module := New(Options{Store: s, WebhookKey: key, Notifier: push.NewDispatcher(nil, s, push.WithQueue(queue)), Now: func() time.Time { return now }})
	h := httpapi.NewStandaloneHandler(s, nil, httpapi.Standalone{Ingest: module, PushQueue: queue})
	defer h.CloseStreams()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/api/push/device", bytes.NewBufferString(`{"deviceId":"phone","platform":"android","locale":"ja"}`)))
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	send := func(id string, body string, status int) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, webhookRequest(key, id, now.Unix(), []byte(body)))
		if rec.Code != status {
			t.Fatalf("%s status=%d want=%d %s", id, rec.Code, status, rec.Body.String())
		}
	}
	const event = `{"type":"event.created","data":{"seq":11,"platform":"twitter","key":"twitter:111","creator_id":"123","creator_name":"Singer","kind":"post","published_at":"2026-09-01T06:25:00Z","url":"https://x.com/singer/status/111","text":"新曲","metadata":{"twitter":{"screen_name":"singer"}}}}`
	send("evt_12", event, 400)
	send("evt_11", event, 202)
	send("evt_11", event, 204)
	const ended = `{"type":"event.created","data":{"seq":23,"platform":"youtube","key":"youtube:AAAAAAAAAAA:live_end","creator_id":"UC123","creator_name":"Singer","kind":"live_end","published_at":"2026-09-01T06:25:00Z","title":"Show","metadata":{"youtube":{"duration_seconds":1800}}}}`
	const late = `{"type":"event.created","data":{"seq":21,"platform":"youtube","key":"youtube:AAAAAAAAAAA:live_start","creator_id":"UC123","creator_name":"Singer","kind":"live_start","published_at":"2026-09-01T05:55:00Z","title":"Show"}}`
	send("evt_23", ended, 202)
	send("evt_21", late, 204)
	send("evt_23", ended, 204)
	const room = `{"type":"event.created","data":{"seq":17,"platform":"bilibili","key":"bilibili:11:123:live_start","creator_id":"11","creator_name":"Singer","kind":"live_start","published_at":"2026-09-01T06:25:00Z","url":"https://live.bilibili.com/22","title":"Start"}}`
	send("evt_17", room, 202)
	send("evt_17", room, 204)
	var duration int
	if err = s.DB().QueryRow("SELECT duration_seconds FROM videos WHERE id='AAAAAAAAAAA'").Scan(&duration); err != nil || duration != 1800 {
		t.Fatalf("live end overwritten: %v %d", err, duration)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var cursor int64
	routes := map[string]int{}
	for cursor < 3 {
		page, err := queue.Wait(ctx, "phone", cursor, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range page.Events {
			routes[event.Data["route"]]++
		}
		cursor = page.Seq
	}
	if cursor != 3 || routes["recent"] != 2 || routes["feed:x"] != 1 {
		t.Fatalf("got %d events with routes %v", cursor, routes)
	}
}
