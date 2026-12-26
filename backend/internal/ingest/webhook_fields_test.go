package ingest

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
)

func webhookTestBoard(t *testing.T) *Module {
	t.Helper()
	s, err := sqlite.OpenStandalone(filepath.Join(t.TempDir(), "feed.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return New(Options{Store: s, Secret: t.Name(), WebhookKey: bytes.Repeat([]byte{5}, 32), Now: func() time.Time {
		return time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	}})
}

func deliverFeed(t *testing.T, m *Module, f feedEvent, want int) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"type": "event.created", "data": f})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	m.ServeHTTP(w, webhookRequest(m.webhook, "evt_"+strconv.FormatInt(f.Seq, 10), m.now().Unix(), body))
	if w.Code != want {
		t.Fatalf("%s status %d, want %d: %s", f.Key, w.Code, want, w.Body)
	}
}

func deliverLegacy(t *testing.T, m *Module, e eventRequest, want int) {
	t.Helper()
	body, err := json.Marshal(batchRequest{Schema: 1, Events: []eventRequest{e}})
	if err != nil {
		t.Fatal(err)
	}
	stamp := strconv.FormatInt(m.now().Unix(), 10)
	r := httptest.NewRequest(http.MethodPost, "/internal/ingest/bambino", bytes.NewReader(body))
	r.Header.Set("X-Bambino-Timestamp", stamp)
	r.Header.Set("X-Bambino-Signature", "sha256="+signatureFor(string(m.secret), stamp, body))
	w := httptest.NewRecorder()
	m.ServeHTTP(w, r)
	var b batchResponse
	if w.Code != want || json.Unmarshal(w.Body.Bytes(), &b) != nil || !b.OK || (want == 200 && b.Duplicates != 1) {
		t.Fatalf("collector %d: %s", w.Code, w.Body)
	}
}

func TestWebhookMissingLiveEndTitle(t *testing.T) {
	m := webhookTestBoard(t)
	e := feedEvent{Seq: 7, Platform: "youtube", Key: "youtube:AAAAAAAAAAA:live_start", Kind: "live_start",
		CreatorID: "UC1", CreatorName: "Singer", PublishedAt: "2026-10-30T05:00:00Z", Title: "Show", Metadata: json.RawMessage(`{"youtube":{"thumbnail_url":"https://i.ytimg.com/vi/AAAAAAAAAAA/hqdefault.jpg"}}`)}
	deliverFeed(t, m, e, 202)
	e.Title, e.Text, e.Key, e.Kind, e.Seq = "", "", "youtube:AAAAAAAAAAA:live_end", "live_end", 8
	e.PublishedAt, e.Metadata = "2026-10-30T06:00:00Z", json.RawMessage(`{"youtube":{"video_id":"AAAAAAAAAAA"}}`)
	deliverFeed(t, m, e, 202)
	deliverFeed(t, m, e, 204)
	var title, status, thumb string
	if err := m.store.DB().QueryRow("SELECT title,live_status,thumbnail_url FROM videos WHERE id='AAAAAAAAAAA'").Scan(&title, &status, &thumb); err != nil || title != "Show" || status != "ended" || thumb == "" {
		t.Fatalf("end: title=%q status=%q thumbnail=%q err=%v", title, status, thumb, err)
	}
	e.Key, e.Seq, e.Metadata = "youtube:BBBBBBBBBBB:live_end", 9, nil
	deliverFeed(t, m, e, 202)
	if err := m.store.DB().QueryRow("SELECT title,live_status FROM videos WHERE id='BBBBBBBBBBB'").Scan(&title, &status); err != nil || status != "ended" || title != "BBBBBBBBBBB" {
		t.Fatalf("orphan end: title=%q status=%q err=%v", title, status, err)
	}
}

func TestWebhookMediaFiles(t *testing.T) {
	m := webhookTestBoard(t)
	e := feedEvent{Seq: 3, Platform: "twitter", Key: "twitter:12345", CreatorID: "1", CreatorName: "Artist", Kind: "quote",
		URL: "https://x.com/artist/status/12345", PublishedAt: "2026-10-30T06:00:00Z", Text: "Listen",
		Reference: &feedReference{ID: "123", Author: "Other", Text: "Song", URL: "https://x.com/other/status/123"},
		Media: []feedMedia{
			{Kind: "video", Source: "main", URL: "https://video.twimg.com/ext_tw_video/1/a.mp4?tag=3", Preview: "https://pbs.twimg.com/ext_tw_video_thumb/1/a.jpg"},
			{Kind: "animated_gif", Source: "quote", URL: "https://video.twimg.com/tweet_video/b.mp4", Preview: "https://pbs.twimg.com/tweet_video_thumb/b.jpg"},
			{Kind: "video", Source: "main", URL: "https://example.invalid/unsafe.mp4", Preview: "https://pbs.twimg.com/media/c.jpg"},
			{Kind: "video", Source: "reply", URL: "https://video.twimg.com/tweet_video/d.mp4", Preview: "https://pbs.twimg.com/media/d.jpg"},
		},
	}
	deliverFeed(t, m, e, 202)
	var files, images int
	err := m.store.DB().QueryRow(`SELECT count(*) FILTER (WHERE role IN ('post-video','quote-video') AND kind IN ('video','gif')),count(*) FILTER (WHERE role IN ('post-image','quote-image')) FROM media_links WHERE owner_id='12345'`).Scan(&files, &images)
	if err != nil || files != 2 || images != 3 {
		t.Fatalf("files=%d images=%d err=%v", files, images, err)
	}
}

func TestWebhookCollectorOverlap(t *testing.T) {
	m := webhookTestBoard(t)
	legacy := bilibiliEvent()
	e := feedEvent{Seq: 6, Platform: "bilibili", Key: "bilibili:" + legacy.ID, CreatorID: legacy.Author.ExternalID, CreatorName: legacy.Author.DisplayName, Kind: "post",
		URL: legacy.URL, PublishedAt: legacy.PublishedAt, Text: legacy.Text, Media: []feedMedia{{Kind: "photo", Source: "main", URL: legacy.Media[0].URL}}}
	deliverLegacy(t, m, legacy, 202)
	deliverFeed(t, m, e, 204)
	var count int
	if err := m.store.DB().QueryRow("SELECT COUNT(*) FROM posts WHERE id IN (?,?)", legacy.ID, "bilibili-"+legacy.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("stored %d copies: %v", count, err)
	}
	e.Seq, e.Key, e.URL = 8, "bilibili:1150000000000000001", "https://t.bilibili.com/1150000000000000001"
	deliverFeed(t, m, e, 202)
	legacy.ID, legacy.URL = "1150000000000000001", e.URL
	deliverLegacy(t, m, legacy, 200)
}

func TestWebhookIncompleteBilibiliUpload(t *testing.T) {
	m := webhookTestBoard(t)
	e := feedEvent{Seq: 50, Platform: "bilibili", Key: "bilibili:1150000000000000000", CreatorID: "21", CreatorName: "Artist",
		Kind: "video", URL: "https://t.bilibili.com/1150000000000000000", PublishedAt: "2026-10-30T06:00:00Z",
		Metadata: json.RawMessage(`{"bilibili":{"pub_action":"投稿了视频"}}`)}
	deliverFeed(t, m, e, 202)
	var text string
	if err := m.store.DB().QueryRow("SELECT text FROM posts WHERE id='bilibili-1150000000000000000'").Scan(&text); err != nil || text != "投稿了视频" {
		t.Fatalf("incomplete upload: %q %v", text, err)
	}
	e.Seq, e.URL = 51, "https://t.bilibili.com/1150000000000000001"
	deliverFeed(t, m, e, 422)
}

func TestWebhookUploadMetadata(t *testing.T) {
	m := webhookTestBoard(t)
	e := feedEvent{Seq: 52, Platform: "bilibili", Key: "bilibili:1150000000000000000", CreatorID: "21", CreatorName: "Artist",
		Kind: "video", URL: "https://t.bilibili.com/1150000000000000000", Title: "Song", PublishedAt: "2026-10-30T06:00:00Z",
		Text: "Post caption", Metadata: json.RawMessage(`{"bilibili":{"aid":"123456","description":"Song credits","bvid":"BV1aaaaaaaaa","thumbnail_url":"https://i0.hdslb.com/song.jpg","duration_seconds":65}}`)}
	deliverFeed(t, m, e, 202)
	var thumbnail string
	var duration int
	err := m.store.DB().QueryRow(`SELECT thumbnail_url,duration_seconds FROM videos WHERE id='BV1aaaaaaaaa'
		AND json_extract(raw_json,'$.aid')=123456 AND json_extract(raw_json,'$.description')='Song credits'`).Scan(&thumbnail, &duration)
	if err != nil || thumbnail != "https://i0.hdslb.com/song.jpg" || duration != 65 {
		t.Fatalf("upload: %q %d %v", thumbnail, duration, err)
	}
	e.Seq, e.Media = 53, []feedMedia{{Kind: "video", Source: "main", URL: "https://www.bilibili.com/video/BV1bbbbbbbbb"}}
	deliverFeed(t, m, e, 422)
}

func TestWebhookReferenceDetails(t *testing.T) {
	m := webhookTestBoard(t)
	var e feedEvent
	if err := json.Unmarshal([]byte(`{
		"seq":30,"platform":"twitter","key":"twitter:101","creator_id":"1","creator_name":"Artist","kind":"repost",
		"url":"https://x.com/artist/status/101","published_at":"2026-10-30T06:00:00Z",
		"reference":{"id":"99","url":"https://x.com/other/status/99","author":"Other","author_handle":"other",
			"published_at":"2026-10-29T05:00:00Z","author_avatar_url":"https://pbs.twimg.com/profile_images/5/other.jpg","text":"Listen",
			"quote":{"id":"90","author":"Singer","author_handle":"singer","url":"https://x.com/singer/status/90","text":"Song","published_at":"2026-10-28T05:00:00Z"}},
		"media":[{"source":"quote","source_post_id":"90","kind":"photo","url":"https://pbs.twimg.com/media/song.jpg"},
		         {"source":"quote","source_post_id":"91","kind":"photo","url":"https://pbs.twimg.com/media/other.jpg"}]
	}`), &e); err != nil {
		t.Fatal(err)
	}
	deliverFeed(t, m, e, 202)
	var ok int
	err := m.store.DB().QueryRow(`SELECT COUNT(*) FROM posts WHERE id='101' AND text='Listen'
		AND json_extract(repost_json,'$.authorAvatar')='https://pbs.twimg.com/profile_images/5/other.jpg'
		AND json_extract(repost_json,'$.publishedAt')='2026-10-29T05:00:00Z'
		AND json_extract(quote_json,'$.id')='90' AND json_extract(quote_json,'$.publishedAt')='2026-10-28T05:00:00Z'
		AND (SELECT count(*) FROM media_links WHERE owner_id='101' AND role='quote-image')=1`).Scan(&ok)
	if err != nil || ok != 1 {
		t.Fatalf("repost or nested quote lost: %d %v", ok, err)
	}
}

func TestWebhookReplyMedia(t *testing.T) {
	m := webhookTestBoard(t)
	var e feedEvent
	if err := json.Unmarshal([]byte(`{
		"seq":40,"platform":"twitter","key":"twitter:102","creator_id":"1","creator_name":"Artist","kind":"post",
		"url":"https://x.com/artist/status/102","published_at":"2026-10-30T06:00:00Z","text":"Answer",
		"metadata":{"twitter":{"in_reply_to_status_id":"99","in_reply_to_screen_name":"other","conversation_id":"88",
			"in_reply_to":{"id":"99","author":"Other","author_handle":"other","url":"https://x.com/other/status/99","text":"Question"}}},
		"media":[{"source":"main","source_post_id":"102","kind":"photo","url":"https://pbs.twimg.com/media/self.jpg","alt_text":"Poster"},
		         {"source":"reply","source_post_id":"88","kind":"photo","url":"https://pbs.twimg.com/media/root.jpg"},
		         {"source":"reply","source_post_id":"99","kind":"photo","url":"https://pbs.twimg.com/media/parent.jpg"},
		         {"source":"reply","kind":"photo","url":"https://pbs.twimg.com/media/unknown.jpg"}]
	}`), &e); err != nil {
		t.Fatal(err)
	}
	deliverFeed(t, m, e, 202)
	var ok int
	err := m.store.DB().QueryRow(`SELECT COUNT(*) FROM posts p JOIN x_statuses x ON p.reply_to_status_id=x.id
		WHERE p.id='102' AND p.conversation_id='88' AND p.reply_to_handle='other' AND p.media_alt='Poster'
		AND x.id='99' AND x.author_name='Other' AND json_array_length(x.raw_json,'$.mediaURLs')=1
		AND json_extract(x.raw_json,'$.mediaURLs[0]')='https://pbs.twimg.com/media/parent.jpg'`).Scan(&ok)
	if err != nil || ok != 1 {
		t.Fatalf("reply parent or media mismatch: %d %v", ok, err)
	}
}

func TestWebhookBilibiliRichText(t *testing.T) {
	m := webhookTestBoard(t)
	var e feedEvent
	if err := json.Unmarshal([]byte(`{
		"seq":60,"platform":"bilibili","key":"bilibili:1150000000000000100","creator_id":"1","creator_name":"Artist","kind":"repost",
		"url":"https://t.bilibili.com/1150000000000000100","published_at":"2026-10-30T06:00:00Z","text":"Wow[smile]",
		"reference":{"id":"1150000000000000099","author":"Other","author_id":"22","title":"News","text":"Song[heart]"},
		"metadata":{"bilibili":{
			"rich_text_nodes":[{"type":"RICH_TEXT_NODE_TYPE_TEXT","text":"Wow"},{"type":"RICH_TEXT_NODE_TYPE_EMOJI","text":"[smile]","emoji":{"url":"https://i0.hdslb.com/bfs/emote/smile.png"}}],
			"reference_rich_text_nodes":[{"type":"RICH_TEXT_NODE_TYPE_TEXT","text":"Song"},{"type":"RICH_TEXT_NODE_TYPE_EMOJI","text":"[heart]","emoji":{"url":"https://i1.hdslb.com/bfs/emote/heart.png"}}]
		}}
	}`), &e); err != nil {
		t.Fatal(err)
	}
	deliverFeed(t, m, e, 202)
	var ok int
	err := m.store.DB().QueryRow(`SELECT COUNT(*) FROM posts WHERE id='bilibili-1150000000000000100'
		AND text='Wow' AND json_extract(quote_json,'$.text')='News'||char(10)||'Song'
		AND json_extract(quote_json,'$.authorHandle')='22' AND json_extract(raw_json,'$.orig.title')='News'
		AND json_extract(raw_json,'$.nodes[1].text')='[smile]' AND json_extract(raw_json,'$.orig.nodes[1].text')='[heart]'
		AND (SELECT COUNT(DISTINCT role) FROM media_links WHERE owner_id=posts.id AND role IN ('post-emoji','quote-emoji'))=2`).Scan(&ok)
	if err != nil || ok != 1 {
		t.Fatalf("rich text or original missing: %d %v", ok, err)
	}
	e.Key, e.Seq, e.Reference = "bilibili:1150000000000000101", 61, nil
	e.Metadata = json.RawMessage(`{"bilibili":{"reference_unavailable":true}}`)
	deliverFeed(t, m, e, 202)
	if err := m.store.DB().QueryRow(`SELECT json_extract(quote_json,'$.unavailable') FROM posts WHERE id='bilibili-1150000000000000101'`).Scan(&ok); err != nil || ok != 1 {
		t.Fatalf("missing original: %d %v", ok, err)
	}
}

func TestWebhookAndCollectorVideoStages(t *testing.T) {
	m := webhookTestBoard(t)
	e := feedEvent{Seq: 10, Platform: "youtube", Key: "youtube:AAAAAAAAAAA:live_start", Kind: "live_start",
		CreatorID: "UC1", CreatorName: "Singer", PublishedAt: "2026-10-30T05:00:00Z", Title: "Show"}
	deliverFeed(t, m, e, 202)
	// The two bots observe the same transition a few seconds apart.
	old := eventRequest{ID: "AAAAAAAAAAA", Platform: "youtube", Kind: "live_start", Title: "Show", PublishedAt: "2026-10-30T05:00:05Z"}
	deliverLegacy(t, m, old, 200)
	old.Kind, old.Title, old.PublishedAt = "live_end", "", "2026-10-30T06:00:12Z"
	deliverLegacy(t, m, old, 202)
	e.Seq, e.Key, e.Kind, e.PublishedAt = 11, "youtube:AAAAAAAAAAA:live_end", "live_end", "2026-10-30T06:00:00Z"
	deliverFeed(t, m, e, 204)
	var title, status string
	if err := m.store.DB().QueryRow("SELECT title,live_status FROM videos WHERE id='AAAAAAAAAAA'").Scan(&title, &status); err != nil || title != "Show" || status != "ended" {
		t.Fatalf("title=%q status=%q err=%v", title, status, err)
	}
}

func TestWebhookPreservesKnownCounts(t *testing.T) {
	m := webhookTestBoard(t)
	e := feedEvent{Seq: 11, Platform: "twitter", Key: "twitter:53111", CreatorID: "1", CreatorName: "Artist", Kind: "post",
		URL: "https://x.com/artist/status/53111", PublishedAt: "2026-10-30T06:00:00Z", Text: "Listen"}
	deliverFeed(t, m, e, 202)
	if _, err := m.store.DB().Exec("UPDATE posts SET likes=81,reposts=6,replies=3 WHERE id='53111'"); err != nil {
		t.Fatal(err)
	}
	e.Seq, e.Text = 12, "Listen again"
	deliverFeed(t, m, e, 202)
	var likes, reposts, replies int
	if err := m.store.DB().QueryRow("SELECT likes,reposts,replies FROM posts WHERE id='53111'").Scan(&likes, &reposts, &replies); err != nil || likes != 81 || reposts != 6 || replies != 3 {
		t.Fatalf("metrics: %d %d %d %v", likes, reposts, replies, err)
	}
}
