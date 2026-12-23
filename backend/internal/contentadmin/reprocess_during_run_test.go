package contentadmin

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yexca/kano-navi/backend/internal/jsvalue"
	"github.com/yexca/kano-navi/backend/internal/schedule"
	"github.com/yexca/kano-navi/backend/internal/secretstore"
	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
)

const reprocessStamp = "2026-04-01T00:00:00.000Z"

// modelTransport answers every model call with answer; it never reaches a
// network. answer runs while the extractor waits on the call, between the
// post's start marker and the write that ends the call.
type modelTransport struct {
	mu     sync.Mutex
	calls  int
	answer func(call int, host string) (int, string)
}

func (m *modelTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	m.mu.Lock()
	m.calls++
	call := m.calls
	m.mu.Unlock()
	status, body := m.answer(call, r.URL.Host)
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}},
		Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func modelAnswer(classification string) string {
	events := []any{}
	if classification == "schedule" {
		events = append(events, jsvalue.Obj("title", "歌枠", "detail", nil, "date", "2099-05-03", "time", "21:00",
			"endTime", nil, "timePrecision", "exact", "status", "scheduled", "eventType", "stream", "url", nil,
			"confidence", 0.9, "evidence", "synthetic evidence"))
	}
	result := jsvalue.Stringify(jsvalue.Obj("classification", classification, "events", events,
		"confidence", 0.9, "evidence", "synthetic evidence", "reason", "synthetic reason", "action", "add"))
	return jsvalue.Stringify(jsvalue.Obj("choices", []any{jsvalue.Obj("message", jsvalue.Obj("content", result))}))
}

// A reprocess request an operator makes while the post's model call runs is
// not consumed by that call: whichever way the call ends, the post stays
// queued on the route the operator chose, with the backoff the request
// cleared, and the next scan runs it there.
func TestReprocessRequestedDuringTheModelCallStaysQueued(t *testing.T) {
	const failing, answering = "failing.example.test", "answering.example.test"
	for _, test := range []struct {
		name string
		// requested queues the post before the run, so the run consumes a
		// request when its call starts.
		requested bool
		providers []string
		// answer is the first run's model answer; a zero status cancels the
		// run.
		answer func(host string) (int, string)
	}{
		{"success", true, []string{answering}, func(string) (int, string) { return http.StatusOK, modelAnswer("schedule") }},
		{"uncertain", true, []string{answering}, func(string) (int, string) { return http.StatusOK, modelAnswer("uncertain") }},
		{"failed", true, []string{failing}, func(string) (int, string) { return http.StatusInternalServerError, `{}` }},
		{"cancelled", true, []string{answering}, func(string) (int, string) { return 0, "" }},
		{"next provider", true, []string{failing, answering}, func(host string) (int, string) {
			if host == failing {
				return http.StatusInternalServerError, `{}`
			}
			return http.StatusOK, modelAnswer("schedule")
		}},
		{"keyword candidate", false, []string{answering}, func(string) (int, string) { return http.StatusOK, modelAnswer("schedule") }},
	} {
		t.Run(test.name, func(t *testing.T) {
			store, err := sqlite.OpenInitialized(filepath.Join(t.TempDir(), "database", "kano.sqlite"), true, true)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			db := store.DB()
			exec := func(query string, args ...any) {
				t.Helper()
				if _, err := db.Exec(query, args...); err != nil {
					t.Fatalf("exec %q: %v", query, err)
				}
			}
			// One call per model, so a failure moves on without a retry wait.
			exec(`INSERT INTO app_settings (key, value, updated_at) VALUES ('sync_extraction_lookback_days', '0', ?), ('sync_llm_model_attempts', '1', ?)`, reprocessStamp, reprocessStamp)
			ciphertext, err := secretstore.Encrypt("synthetic-provider-key", "synthetic-secrets-key")
			if err != nil {
				t.Fatal(err)
			}
			for i, host := range test.providers {
				exec(`INSERT INTO llm_providers (id, name, protocol, base_url, model, enabled, vision_capable, capabilities_json,
					timeout_ms, max_retries, api_key_ciphertext, created_at, updated_at)
					VALUES (?, ?, 'openai-chat-completions', ?, '', 1, 0, '["text"]', 30000, 2, ?, ?, ?)`,
					host, host, "https://"+host+"/v1", ciphertext, reprocessStamp, reprocessStamp)
				exec(`INSERT INTO llm_models (provider_id, model_id, tags_json, enabled, created_at, updated_at)
					VALUES (?, 'model', '["text"]', 1, ?, ?)`, host, reprocessStamp, reprocessStamp)
				exec(`INSERT INTO llm_route_targets (route, provider_id, model_id, priority, created_at, updated_at)
					VALUES ('schedule', ?, 'model', ?, ?, ?)`, host, i, reprocessStamp, reprocessStamp)
			}
			exec(`INSERT INTO posts (id, source, account_handle, type, label, text, published_at, url)
				VALUES ('post-1', 'x', 'synthetic_handle', 'daily', '', '明日 21時から歌枠配信します', '2026-04-28T03:00:00.000Z',
				'https://x.com/synthetic_handle/status/post-1')`)
			request := func(route string) {
				t.Helper()
				tx, err := db.Begin()
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Rollback()
				if err = queuePostReprocess(context.Background(), tx, "post-1", &route, reprocessStamp); err != nil {
					t.Fatalf("queue reprocess: %v", err)
				}
				if err = tx.Commit(); err != nil {
					t.Fatal(err)
				}
			}
			state := func() string {
				t.Helper()
				var got string
				if err := db.QueryRow(`SELECT status || '|' || route || '|' || reprocess_requested || '|' || COALESCE(last_error, '-') || '|' ||
					failure_count || '|' || COALESCE(next_attempt_at, '-') || '|' || COALESCE(settled_stamp, '-')
					FROM post_llm_states WHERE post_id = 'post-1'`).Scan(&got); err != nil {
					t.Fatal(err)
				}
				return got
			}
			if test.requested {
				request("schedule_message")
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			transport := &modelTransport{}
			transport.answer = func(call int, host string) (int, string) {
				if call == 1 {
					// The operator asks again, for the board route, while the
					// first call waits for its answer.
					request("schedule_board")
				}
				status, body := test.answer(host)
				if status == 0 {
					cancel()
					return http.StatusInternalServerError, `{}`
				}
				return status, body
			}
			run := schedule.New(store, schedule.Options{
				SecretsKey: "synthetic-secrets-key",
				HTTPClient: &http.Client{Transport: transport},
				Getenv:     func(string) string { return "" },
			})
			if _, err = run.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
				t.Fatalf("run: %v", err)
			}
			if got := state(); got != "queued|schedule_board|1|-|0|-|-" {
				t.Fatalf("state after the call = %q, want the later request queued", got)
			}

			// The next scan runs the request on the board route and consumes it.
			transport.answer = func(int, string) (int, string) { return http.StatusOK, modelAnswer("schedule") }
			before := transport.calls
			if _, err = run.Run(context.Background()); err != nil {
				t.Fatalf("second run: %v", err)
			}
			if transport.calls == before {
				t.Fatal("the queued request made no model call")
			}
			if got := state(); got != "success|schedule_board|0|-|0|-|-" {
				t.Fatalf("state after the next scan = %q", got)
			}
			var events int
			if err = db.QueryRow(`SELECT COUNT(*) FROM events WHERE source_item_id = 'post-1'`).Scan(&events); err != nil || events != 1 {
				t.Fatalf("events = %d, %v", events, err)
			}
		})
	}
}
