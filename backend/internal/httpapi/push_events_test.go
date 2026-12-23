package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yexca/kano-navi/backend/internal/push"
	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
)

func TestAndroidPollOutlivesWriteDeadlineAndReleasesOnShutdown(t *testing.T) {
	store, err := sqlite.OpenStandalone(filepath.Join(t.TempDir(), "poll.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	queue := push.NewQueue(store)
	handler := NewStandaloneHandler(store, nil, Standalone{PushQueue: queue})
	handler.pushPolls = make(chan struct{}, 1)
	const registration = `{"deviceId":"phone","platform":"android"}`
	for _, body := range []string{registration + "{}", registration + strings.Repeat(" ", MaxPushBodyBytes)} {
		if got := postPushDevice(t, handler, body); got.Code != http.StatusBadRequest {
			t.Fatalf("accepted trailing input, status %d", got.Code)
		}
	}
	if got := postPushDevice(t, handler, registration); got.Code != http.StatusOK {
		t.Fatal(got.Body.String())
	}
	server := httptest.NewUnstartedServer(RequestLog(Compress(handler), io.Discard))
	server.Config.WriteTimeout = 100 * time.Millisecond
	server.Config.RegisterOnShutdown(handler.CloseStreams)
	server.Start()
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	const path = "/api/push/events?deviceId=phone&since=0"
	done := make(chan int, 1)
	go func() {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+path, nil)
		resp, err := server.Client().Do(req)
		if err != nil {
			done <- 0
			return
		}
		defer resp.Body.Close()
		done <- resp.StatusCode
	}()
	for len(handler.pushPolls) == 0 && ctx.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	if ctx.Err() != nil {
		t.Fatal("no active poll")
	}
	if got := request(t, handler, http.MethodGet, path); got.Code != http.StatusTooManyRequests {
		t.Fatalf("limit returned %d", got.Code)
	}
	time.Sleep(2 * server.Config.WriteTimeout)
	if err = server.Config.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if status := <-done; status != http.StatusServiceUnavailable || len(handler.pushPolls) != 0 {
		t.Fatalf("shutdown status=%d, occupied slots=%d", status, len(handler.pushPolls))
	}
	handler.CloseStreams()
}

func TestAndroidPollUsesDispatcherAndRecoversAfterDisconnect(t *testing.T) {
	ctx := t.Context()
	store, err := sqlite.OpenStandalone(filepath.Join(t.TempDir(), "push.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	queue := push.NewQueue(store)
	dispatcher := push.NewDispatcher(nil, store, push.WithQueue(queue))
	handler := NewStandaloneHandler(store, nil, Standalone{PushQueue: queue})
	const path = "/api/push/events?deviceId=phone&since="
	for _, value := range []string{"", "-1", "1x", "9223372036854775808"} {
		if got := request(t, handler, http.MethodGet, path+value); got.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", value, got.Code)
		}
	}
	if got := request(t, handler, http.MethodGet, path+"0"); got.Code != http.StatusNotFound {
		t.Fatal(got.Code)
	}
	video := push.Update{ID: "private-source-id", Platform: "youtube", Kind: "video", Author: "Kano", Title: "Example"}
	if err := dispatcher.Dispatch(ctx, []push.Update{video}); err != nil {
		t.Fatal(err)
	}
	register := func() {
		t.Helper()
		if got := postPushDevice(t, handler, `{"platform":"android","deviceId":"phone","locale":"en-US","live":false}`); got.Code != http.StatusOK {
			t.Fatal(got.Body.String())
		}
	}
	register()
	// Do not return old content to a new installation.
	got := request(t, handler, http.MethodGet, path+"0")
	if got.Code != 200 || got.Body.String() != `{"seq":1,"events":[],"resync":false,"settings":{"live":false,"post":true,"video":true}}` {
		t.Fatal(got.Body.String())
	}
	poll := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, path+"1", nil))
		return w
	}
	waiting := make(chan *httptest.ResponseRecorder, 1)
	go func() { waiting <- poll() }()
	select {
	case <-waiting:
		t.Fatal("empty poll returned immediately")
	case <-time.After(50 * time.Millisecond):
	}
	if err := dispatcher.Dispatch(ctx, []push.Update{video, video, {Kind: "live_start", Author: "Other"}}); err != nil {
		t.Fatal(err)
	}
	select {
	case got = <-waiting:
	case <-time.After(3 * time.Second):
		t.Fatal("published event did not wake a blocked reader")
	}
	var result struct {
		Seq    int
		Events []struct {
			EventID string `json:"event_id"`
			Seq     int
			Data    map[string]string
		}
	}
	if err = json.Unmarshal(got.Body.Bytes(), &result); err != nil || result.Seq != 3 || len(result.Events) != 1 || strings.Contains(got.Body.String(), "private-source-id") {
		t.Fatalf("response=%s error=%v", got.Body.String(), err)
	}
	event := result.Events[0]
	if event.EventID == "" || event.Seq != 2 || event.Data["event_id"] != event.EventID || event.Data["title"] != "Kano posted a new video on YouTube" ||
		event.Data["body"] != "Example" || event.Data["route"] != "feed:youtube" || event.Data["category"] != "video" {
		t.Fatalf("event=%+v", event)
	}
	register()
	if replay := poll(); replay.Body.String() != got.Body.String() {
		t.Fatalf("reconnect changed unacknowledged page: %s", replay.Body.String())
	}
	if next := request(t, handler, http.MethodGet, path+"99"); next.Body.String() != `{"seq":3,"events":[],"resync":true,"settings":{"live":false,"post":true,"video":true}}` {
		t.Fatal(next.Body.String())
	}
	if idle, err := queue.Wait(ctx, "phone", 3, time.Millisecond); err != nil || idle.Seq != 3 || idle.Events == nil || len(idle.Events) != 0 {
		t.Fatalf("idle=%+v error=%v", idle, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := queue.Wait(cancelled, "phone", 3, time.Minute); err == nil {
		t.Fatal("cancelled poll did not stop")
	}
}
