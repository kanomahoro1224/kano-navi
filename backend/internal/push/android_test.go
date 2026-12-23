package push

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
	"golang.org/x/oauth2"
)

func TestVendorErrorsDoNotRetireOtherTokens(t *testing.T) {
	account, _ := testAccount(t)
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		status, body := 200, `{"code":"80100000","msg":"{\"illegal_tokens\":[\"bad\",\"different-batch\"]}"}`
		if r.URL.Host == "fcm.googleapis.com" {
			status, body = http.StatusNotFound, `{"error":{"status":"NOT_FOUND"}}`
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	client := &http.Client{Transport: transport}
	hw, err := New(Options{Account: account, Client: client})
	if err != nil {
		t.Fatal(err)
	}
	rejected, err := hw.Send(t.Context(), Notification{androidCategory: CategoryPost}, []string{"bad", "valid"})
	if err != nil || len(rejected) != 1 || rejected[0] != "bad" {
		t.Fatalf("bad HMS cleanup: %v %v", rejected, err)
	}
	firebase := FCM{endpoint: "https://fcm.googleapis.com/v1/projects/example/messages:send", http: client,
		tokens: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "example"})}
	if stale, err := firebase.send(t.Context(), map[string]string{"event_id": "event"}, []string{"example", "example"}); err == nil || len(stale) != 0 {
		t.Fatalf("generic 404 cleared tokens: %v %v", stale, err)
	}
}

func TestSameMessageAcrossHarmonyHMSFCMAndReconnect(t *testing.T) {
	store := notifyStore(t)
	ctx := t.Context()
	for _, device := range []sqlite.PushDevice{
		{DeviceID: "phone", Platform: "android", Token: "example-hms", FCMToken: "example-fcm", Locale: "zh-TW", Enabled: true, NotifyPost: true},
		{DeviceID: "tablet", Token: "example-harmony", Locale: "zh-Hant", Enabled: true, NotifyPost: true},
		{DeviceID: "filtered", Platform: "android", Token: "example-muted", FCMToken: "example-muted", Enabled: true},
	} {
		if err := store.RegisterPushDevice(ctx, device); err != nil {
			t.Fatal(err)
		}
	}
	var hms, fcm map[string]string
	var harmony struct {
		Title, Body string
		NotifyID    int
		Category    string
		ClickAction struct{ Data map[string]string }
	}
	authCalls := 0
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		answer := func(status int, body string) (*http.Response, error) {
			return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		}
		if r.Method != "POST" {
			t.Errorf("method %s", r.Method)
		}
		if r.URL.Host == "oauth2.googleapis.com" {
			authCalls++
			if r.URL.Path != "/token" || r.FormValue("assertion") == "" {
				t.Error("missing assertion")
			}
			return answer(200, `{"access_token":"example","token_type":"Bearer","expires_in":3600}`)
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		switch r.URL.Path {
		case "/v3/project/messages:send":
			var v struct {
				Payload struct{ Notification json.RawMessage }
				Target  struct{ Token []string }
			}
			if json.Unmarshal(raw, &v) != nil || json.Unmarshal(v.Payload.Notification, &harmony) != nil || len(v.Target.Token) != 1 || v.Target.Token[0] != "example-harmony" {
				t.Errorf("v3: %s", raw)
			}
		case "/v2/project/messages:send":
			var v struct {
				Message struct {
					Data         string
					Token        []string
					Notification struct{ Title, Body string }
					Android      struct {
						TTL, Category string
						Notification  struct {
							NotifyID       int                `json:"notify_id"`
							ChannelID      string             `json:"channel_id"`
							ForegroundShow *bool              `json:"foreground_show"`
							Click          struct{ Type int } `json:"click_action"`
						}
					}
				}
			}
			if json.Unmarshal(raw, &v) != nil || json.Unmarshal([]byte(v.Message.Data), &hms) != nil || len(v.Message.Token) != 1 || v.Message.Token[0] != "example-hms" || r.Header.Get("push-type") != "" {
				t.Errorf("v2: %s", raw)
			}
			msg := v.Message
			notice := msg.Android.Notification
			if msg.Notification.Title != harmony.Title || msg.Notification.Body != harmony.Body ||
				msg.Android.Category != harmony.Category || msg.Android.TTL != "86400s" ||
				notice.NotifyID != harmony.NotifyID || notice.ChannelID != "kano_push_updates" ||
				notice.Click.Type != 3 || notice.ForegroundShow == nil || *notice.ForegroundShow {
				t.Errorf("HMS notification does not match the HarmonyOS notification: %s", raw)
			}
		case "/v1/projects/project/messages:send":
			var v struct {
				Message struct {
					Data         map[string]string
					Token        string
					Notification any
				}
			}
			if json.Unmarshal(raw, &v) != nil || v.Message.Notification != nil || v.Message.Token != "example-fcm" || r.URL.Host != "fcm.googleapis.com" || r.Header.Get("Authorization") != "Bearer example" {
				t.Errorf("FCM: %s", raw)
			}
			fcm = v.Message.Data
			return answer(404, `{"error":{"details":[{"errorCode":"UNREGISTERED"}]}}`)
		default:
			t.Errorf("unrecognized endpoint %s", r.URL.Path)
		}
		return answer(200, `{"code":"80000000"}`)
	})}
	account, _ := testAccount(t)
	hw, err := New(Options{Account: account, Client: client})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "service.json")
	raw, _ := json.Marshal(map[string]string{"client_email": "test@example.invalid", "project_id": account.ProjectID, "private_key": account.PrivateKey, "private_key_id": account.KeyID})
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if disabled, err := LoadFCM("", client); disabled != nil || err != nil {
		t.Fatal("FCM should be optional")
	}
	firebase, err := LoadFCM(path, client)
	if err != nil {
		t.Fatal(err)
	}
	queue := NewQueue(store)
	d := NewDispatcher(hw, store, WithFCM(firebase), WithQueue(queue))
	update := Update{Platform: "twitter", Kind: "post", Author: "鹿乃", Text: "こんばんは", URL: "https://example.invalid/post"}
	if err := d.Dispatch(ctx, []Update{update, update}); err != nil {
		t.Fatal(err)
	}
	result, err := queue.Wait(ctx, "phone", 0, time.Second)
	if err != nil || len(result.Events) != 1 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	data := result.Events[0].Data
	if !maps.Equal(data, fcm) || !maps.Equal(data, hms) || data["event_id"] == "" || data["seq"] != "1" || data["title"] != harmony.Title || data["body"] != harmony.Body || data["route"] != "feed:x" || data["route"] != harmony.ClickAction.Data["route"] || harmony.NotifyID != notifyID(update) {
		t.Fatalf("data=%v fcm=%v hms=%v harmony=%+v", data, fcm, hms, harmony)
	}
	if authCalls != 1 {
		t.Fatalf("auth calls=%d", authCalls)
	}
	devices, err := store.PushDevices(ctx)
	if err != nil || len(devices) != 3 {
		t.Fatalf("devices=%+v err=%v", devices, err)
	}
	for _, device := range devices {
		if device.DeviceID == "phone" && (device.Token != "example-hms" || device.FCMToken != "") {
			t.Fatalf("expired FCM removed the wrong token: %+v", device)
		}
	}
}

func TestBilibiliLiveRetryIsNotAnotherNotification(t *testing.T) {
	ctx := t.Context()
	store := notifyStore(t)
	device := sqlite.PushDevice{DeviceID: "phone", Platform: "android", Token: "example", Enabled: true, NotifyLive: true, NotifyVideo: true}
	if err := store.RegisterPushDevice(ctx, device); err != nil {
		t.Fatal(err)
	}
	calls := 0
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"code":"80000000"}`)), Request: r}, nil
	})}
	account, _ := testAccount(t)
	hw, err := New(Options{Account: account, Client: client})
	if err != nil {
		t.Fatal(err)
	}
	start := Update{ID: "session:1", Platform: "bilibili", Kind: "live_start", Author: "鹿乃"}
	end := start
	end.Kind = "live_end"
	next := start
	next.ID = "session:2"
	for _, batch := range [][]Update{
		{start}, {start}, {start, {Platform: "youtube", Kind: "video"}}, {end}, {next},
	} {
		// A fresh dispatcher cannot depend on an in-memory list of past sends.
		d := NewDispatcher(hw, store, WithQueue(NewQueue(store)))
		if err := d.DispatchPosts(ctx, batch); err != nil {
			t.Fatal(err)
		}
	}
	page, err := store.ReadPushEvents(ctx, device.DeviceID, 0)
	if err != nil || calls != 4 || page.Seq != 4 || len(page.Events) != 4 {
		t.Fatalf("vendor calls=%d seq=%d events=%d err=%v", calls, page.Seq, len(page.Events), err)
	}
	for _, event := range page.Events {
		if strings.Contains(event.ID, "session:") || strings.Contains(string(event.Payload), "session:") {
			t.Fatal("raw live session ID saved in public event")
		}
	}
}

func TestMixedBatchIsPollableBeforeAnyVendorResponse(t *testing.T) {
	store := notifyStore(t)
	ctx := t.Context()
	queue := NewQueue(store)
	for _, device := range []sqlite.PushDevice{
		{DeviceID: "ja", Platform: "android", Token: "example", Locale: "ja", Enabled: true, NotifyPost: true, NotifyVideo: true},
		{DeviceID: "en", Platform: "android", Locale: "en", Enabled: true, NotifyPost: true, NotifyVideo: true},
	} {
		if err := store.RegisterPushDevice(ctx, device); err != nil {
			t.Fatal(err)
		}
	}
	calls := 0
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			ja, err := queue.Wait(ctx, "ja", 0, 0)
			if err != nil || ja.Seq != 2 || len(ja.Events) != 2 {
				t.Errorf("incomplete batch during send: seq=%d events=%d err=%v", ja.Seq, len(ja.Events), err)
			}
			en, err := queue.Wait(ctx, "en", 0, 0)
			if err != nil || en.Seq != 2 || len(en.Events) != 1 || en.Events[0].Kind != "video" {
				t.Errorf("immediate video missing or untranslated post leaked: %+v %v", en, err)
			}
		}
		return &http.Response{StatusCode: http.StatusBadGateway, Body: io.NopCloser(strings.NewReader("{}")), Request: r}, nil
	})}
	account, _ := testAccount(t)
	hw, err := New(Options{Account: account, Client: client})
	if err != nil {
		t.Fatal(err)
	}
	d := NewDispatcher(hw, store, WithQueue(queue))
	err = d.DispatchPosts(ctx, []Update{
		{ID: "post", Kind: "post", Platform: "twitter", Text: "お知らせ"},
		{ID: "video", Kind: "video", Platform: "youtube", Title: "video"},
	})
	if err == nil || calls != 2 {
		t.Fatalf("calls=%d error=%v", calls, err)
	}
}

func TestFailedBatchCommitStillDeliversWithoutAPollCursor(t *testing.T) {
	store := notifyStore(t)
	ctx := t.Context()
	device := sqlite.PushDevice{DeviceID: "phone", Platform: "android", FCMToken: "example", Enabled: true, NotifyVideo: true}
	if err := store.RegisterPushDevice(ctx, device); err != nil {
		t.Fatal(err)
	}
	// Fail after the first insert has already received a sequence number.
	if _, err := store.DB().ExecContext(ctx, `CREATE TRIGGER fail_second BEFORE INSERT ON push_events
WHEN EXISTS (SELECT 1 FROM push_events) BEGIN SELECT RAISE(ABORT,'test rollback'); END`); err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var v struct {
			Message struct{ Data map[string]string }
		}
		if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
			t.Error(err)
		}
		data := v.Message.Data
		if data["event_id"] == "" || data["seq"] != "0" || data["title"] == "" || data["body"] == "" {
			t.Errorf("uncommitted delivery %+v", data)
		}
		ids[data["event_id"]] = true
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"name":"sent"}`)), Request: r}, nil
	})}
	fcm := &FCM{endpoint: "https://fcm.googleapis.com/v1/projects/example/messages:send", http: client,
		tokens: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "example"})}
	d := NewDispatcher(nil, store, WithQueue(NewQueue(store)), WithFCM(fcm))
	if err := d.Dispatch(ctx, []Update{{Kind: "video", Author: "one"}, {Kind: "video", Author: "two"}}); err == nil || len(ids) != 2 {
		t.Fatalf("deliveries=%d error=%v", len(ids), err)
	}
	if page, err := store.ReadPushEvents(ctx, "phone", 0); err != nil || page.Seq != 0 || len(page.Events) != 0 {
		t.Fatalf("partial commit: %+v %v", page, err)
	}
}

func TestQueuePreservesTranslationPasses(t *testing.T) {
	ctx := t.Context()
	store := notifyStore(t)
	q := NewQueue(store)
	d := NewDispatcher(nil, store, WithQueue(q))
	for _, locale := range []string{"ja", "en"} {
		if err := store.RegisterPushDevice(ctx, sqlite.PushDevice{Platform: "android", DeviceID: locale, Locale: locale, Enabled: true, NotifyPost: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.DispatchPosts(ctx, []Update{{ID: "p", Kind: "post", Platform: "x", Text: "原文", URL: "https://example.invalid/p"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`UPDATE push_pending SET created_at='2020-02-01T00:00:00.000Z'`); err != nil {
		t.Fatal(err)
	}
	if err := d.FlushPending(ctx); err != nil {
		t.Fatal(err)
	}
	for locale, seq := range map[string]int64{"ja": 1, "en": 2} {
		page, err := q.Wait(ctx, locale, 0, time.Second)
		if err != nil || page.Seq != 2 || len(page.Events) != 1 || page.Events[0].Seq != seq || page.Events[0].Data["body"] != "原文" {
			t.Fatalf("locale=%s page=%+v err=%v", locale, page, err)
		}
	}
}
