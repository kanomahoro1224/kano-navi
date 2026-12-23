package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/yexca/kano-navi/backend/internal/httpapi"
	"github.com/yexca/kano-navi/backend/internal/push"
	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
)

// A collector batch and a restarted reader must agree even in the absence
// of both vendor clients, an admin session and the translation worker.
func TestCollectorPushSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "push.sqlite")
	store, err := sqlite.OpenStandalone(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	queue := push.NewQueue(store)
	module := New(Options{
		Store: store, Notifier: push.NewDispatcher(nil, store, push.WithQueue(queue)),
		Secret: "example", Now: func() time.Time { return time.Unix(1_790_000_000, 0) },
	})
	handler := httpapi.NewStandaloneHandler(store, nil, httpapi.Standalone{Ingest: module, PushQueue: queue})
	reg := httptest.NewRecorder()
	handler.ServeHTTP(reg, httptest.NewRequest(http.MethodPost, "/api/push/device",
		bytes.NewBufferString(`{"platform":"android","locale":"ja","deviceId":"phone"}`)))
	if reg.Code != http.StatusOK {
		t.Fatalf("registration: %s", reg.Body)
	}
	video := eventRequest{
		ID: "AAAAAAAAAAA", Platform: "youtube", Kind: "video", Title: "歌枠テスト",
		PublishedAt: "2026-09-01T06:25:00Z", Author: authorRequest{DisplayName: "鹿乃"},
	}
	post := baseEvent()
	post.PublishedAt = video.PublishedAt
	post.Media = nil
	body, err := json.Marshal(batchRequest{Schema: 1, Events: []eventRequest{post, video, video, bilibiliLiveEvent("live_start")}})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/internal/ingest/bambino", bytes.NewReader(body))
	request.Header.Set("X-Bambino-Timestamp", "1790000000")
	request.Header.Set("X-Bambino-Signature", "sha256="+signatureFor("example", "1790000000", body))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	var received batchResponse
	if err = json.Unmarshal(recorder.Body.Bytes(), &received); err != nil || recorder.Code != 202 || received.Duplicates != 1 || received.Accepted != 3 {
		t.Fatalf("ingest: %s (%v)", recorder.Body, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var since int64
	var ids []string
	for since < 3 {
		page, err := queue.Wait(ctx, "phone", since, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range page.Events {
			ids = append(ids, event.EventID)
		}
		since = page.Seq
	}
	handler.CloseStreams()
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := sqlite.OpenStandalone(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	replay := httpapi.NewStandaloneHandler(reopened, nil, httpapi.Standalone{PushQueue: push.NewQueue(reopened)})
	resp := httptest.NewRecorder()
	replay.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/api/push/events?deviceId=phone&since=0", nil))
	var page push.PollResult
	if err = json.Unmarshal(resp.Body.Bytes(), &page); err != nil || page.Seq != 3 || len(page.Events) != 3 || len(ids) != 3 {
		t.Fatalf("poll: %s (%v)", resp.Body, err)
	}
	for i, route := range []string{"feed:x", "feed:youtube", "recent"} {
		event := page.Events[i]
		if event.EventID == "" || event.EventID != ids[i] || event.Data["route"] != route || event.Data["title"] == "" || event.Data["body"] == "" {
			t.Fatalf("event %d: %+v", i, event)
		}
	}
}
