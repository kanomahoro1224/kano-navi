package schedule

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yexca/kano-navi/backend/internal/jsvalue"
	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
)

// A merged duplicate stays hidden when its post is extracted again, including
// after the post stops listing it and lists it once more.
func TestReextractionKeepsMergedEventOutOfPublicReads(t *testing.T) {
	ctx := context.Background()
	f := messageFixture(t)
	f.scan()
	eventID := f.text(`SELECT id FROM events`)
	// The reservation of the same stream starts a few seconds early.
	f.exec(`INSERT INTO events (id, source, source_item_id, source_key, title, starts_on, starts_at, time_precision,
		event_type, url, provenance, manual_locked, created_at, updated_at)
		VALUES ('youtube-AAAAAAAAAAA', 'youtube', 'AAAAAAAAAAA', 'reservation', '【歌枠】synthetic', ?, '2099-05-03T11:59:16.000Z',
		'exact', 'stream', 'https://www.youtube.com/watch?v=AAAAAAAAAAA', 'automatic', 0, ?, ?)`, songDate, testTimestamp, testTimestamp)
	now := time.Date(2099, 5, 1, 0, 0, 0, 0, time.UTC)
	if counts, err := f.store.ReconcileEventMerges(ctx, now); err != nil || counts.Merged != 1 {
		t.Fatalf("reconcile=%+v %v", counts, err)
	}
	visible := func() []string {
		t.Helper()
		page, err := f.store.GetCalendarPage(ctx, songDate, songDate, 1, 10)
		if err != nil {
			t.Fatal(err)
		}
		ids := []string{}
		for _, item := range page.Items {
			ids = append(ids, item.ID)
		}
		if page.Total != int64(len(ids)) || page.DayCounts[songDate] != int64(len(ids)) {
			t.Fatalf("calendar total=%d days=%v items=%v", page.Total, page.DayCounts, ids)
		}
		return ids
	}
	want := []string{"youtube-AAAAAAAAAAA"}
	if got := visible(); !slices.Equal(got, want) {
		t.Fatalf("visible=%v", got)
	}
	reply := func(title, date, clock, status string) {
		f.provider.respond = func(recordedRequest) (int, string) {
			return http.StatusOK, chatReply(scheduleReply(title, date, clock, status))
		}
		f.requestReprocess("post-1")
		f.scan()
	}
	merged := `SELECT status || '|' || (deleted_at IS NULL) || '|' || COALESCE(merged_into, '') FROM events WHERE id=?`

	reply(songTitle, songDate, songClock, "changed by model")
	if got := f.text(merged, eventID); got != "changed by model|1|youtube-AAAAAAAAAAA" {
		t.Fatalf("re-extracted event=%q", got)
	}
	if got := visible(); !slices.Equal(got, want) {
		t.Fatalf("re-extraction resurrected the duplicate: %v", got)
	}

	// The post stops listing the stream, then lists it again.
	reply("別枠", "2099-05-06", "20:00", "scheduled")
	if got := f.text(merged, eventID); got != "changed by model|0|youtube-AAAAAAAAAAA" {
		t.Fatalf("retired event=%q", got)
	}
	reply(songTitle, songDate, songClock, "scheduled")
	if got := f.text(merged, eventID); got != "scheduled|1|youtube-AAAAAAAAAAA" {
		t.Fatalf("listed again=%q", got)
	}
	if got := visible(); !slices.Equal(got, want) {
		t.Fatalf("relisting resurrected the duplicate: %v", got)
	}
	if counts, err := f.store.ReconcileEventMerges(ctx, now); err != nil || counts.Changed() {
		t.Fatalf("second reconcile=%+v %v", counts, err)
	}
}

// Retiring an event releases the merges into it, so a duplicate outside the
// reconciler's window is not left hidden behind a tombstone: a rule merge is
// cleared, and an operator's merge is undone as deleting the target would.
// When the post lists the event again, the reconciler merges the rule's
// duplicate again but leaves the operator's undone merge alone.
func TestRetiringAnEventReleasesMergesIntoIt(t *testing.T) {
	f := messageFixture(t)
	f.scan()
	target := f.text(`SELECT id FROM events`)
	for _, duplicate := range []struct{ id, title, owner, reason string }{
		{"x-date-only", songTitle + " 告知", "rule", "rule_a:title"},
		{"x-operator", songTitle + " 再告知", "manual", "manual"},
	} {
		f.exec(`INSERT INTO events (id, source, source_item_id, source_key, title, starts_on, time_precision,
			event_type, provenance, manual_locked, created_at, updated_at, merged_into, merge_source, merge_reason, merged_at)
			VALUES (?, 'x', ?, 'date-only', ?, ?, 'unknown', 'stream', 'automatic', 0, ?, ?, ?, ?, ?, ?)`,
			duplicate.id, "post-"+duplicate.id, duplicate.title, songDate, testTimestamp, testTimestamp, target, duplicate.owner, duplicate.reason, testTimestamp)
	}
	reply := func(title, date, clock string) {
		f.provider.respond = func(recordedRequest) (int, string) {
			return http.StatusOK, chatReply(scheduleReply(title, date, clock, "scheduled"))
		}
		f.requestReprocess("post-1")
		f.scan()
	}
	merge := `SELECT COALESCE(merged_into, '') || '|' || COALESCE(merge_source, '') || '|' || COALESCE(merge_reason, '') FROM events WHERE id=?`

	reply("別枠", "2099-05-06", "20:00")
	if got := f.text(`SELECT (deleted_at IS NULL) FROM events WHERE id=?`, target); got != "0" {
		t.Fatalf("target was not retired: %s", got)
	}
	if got := f.text(merge, "x-date-only"); got != "||" {
		t.Fatalf("the rule's duplicate stays merged into a retired event: %q", got)
	}
	undone := "|manual|unmerged_from:" + target
	if got := f.text(merge, "x-operator"); got != undone {
		t.Fatalf("the operator's duplicate stays merged into a retired event: %q", got)
	}

	reply(songTitle, songDate, songClock)
	if got := f.text(`SELECT (deleted_at IS NULL) FROM events WHERE id=?`, target); got != "1" {
		t.Fatalf("target was not restored: %s", got)
	}
	if counts, err := f.store.ReconcileEventMerges(context.Background(), time.Date(2099, 5, 1, 0, 0, 0, 0, time.UTC)); err != nil || counts.Merged != 1 {
		t.Fatalf("reconcile=%+v %v", counts, err)
	}
	if got := f.text(merge, "x-date-only"); got != target+"|rule|rule_a:title" {
		t.Fatalf("the rule's duplicate was not merged again: %q", got)
	}
	if got := f.text(merge, "x-operator"); got != undone {
		t.Fatalf("the operator's undone merge changed: %q", got)
	}
}

// A cancellation that names a merged duplicate by its own title lands on the
// event it is merged into, which the boards and the Review queue show, and
// leaves the hidden duplicate alone.
func TestCancellationOfAMergedEntryLandsOnItsShownEvent(t *testing.T) {
	ctx := context.Background()
	f := messageFixture(t)
	f.scan()
	duplicate := f.text(`SELECT id FROM events`)
	// The reservation of the same stream, titled differently, starts a few
	// seconds early, so only the duplicate has the cancelled instant.
	f.exec(`INSERT INTO events (id, source, source_item_id, source_key, title, starts_on, starts_at, time_precision,
		event_type, url, provenance, manual_locked, created_at, updated_at)
		VALUES ('youtube-AAAAAAAAAAA', 'youtube', 'AAAAAAAAAAA', 'reservation', '【歌枠】synthetic', ?, '2099-05-03T11:59:16.000Z',
		'exact', 'stream', 'https://www.youtube.com/watch?v=AAAAAAAAAAA', 'automatic', 0, ?, ?)`, songDate, testTimestamp, testTimestamp)
	if counts, err := f.store.ReconcileEventMerges(ctx, time.Date(2099, 5, 1, 0, 0, 0, 0, time.UTC)); err != nil || counts.Merged != 1 {
		t.Fatalf("reconcile=%+v %v", counts, err)
	}
	// Another stream at the cancelled instant, so only the exact title picks.
	f.exec(`INSERT INTO events (id, source, source_item_id, source_key, title, starts_on, starts_at, time_precision,
		event_type, provenance, manual_locked, created_at, updated_at)
		VALUES ('x-other', 'x', 'post-other', 'other', '雑談', ?, '2099-05-03T12:00:00.000Z', 'exact', 'stream', 'automatic', 0, ?, ?)`,
		songDate, testTimestamp, testTimestamp)

	f.addPost("post-2", "", "5/3の歌枠は中止です", "2026-04-29T03:00:00.000Z", "")
	cancel := jsvalue.Stringify(jsvalue.Obj(
		"classification", "schedule",
		"events", []any{jsvalue.Obj("title", songTitle, "detail", nil, "date", songDate, "time", songClock, "endTime", nil,
			"timePrecision", "exact", "status", "cancelled", "eventType", "stream", "url", nil, "confidence", 0.7, "evidence", "中止")},
		"confidence", 0.7, "evidence", "中止です", "reason", "配信中止", "action", "cancel"))
	f.provider.respond = func(request recordedRequest) (int, string) {
		if strings.Contains(request.body, "中止") {
			return http.StatusOK, chatReply(cancel)
		}
		return http.StatusOK, chatReply(scheduleReply(songTitle, songDate, songClock, "scheduled"))
	}
	if result := f.scan(); result.Status != "success" {
		t.Fatalf("status = %q %v", result.Status, result.Counts)
	}
	overlay := `SELECT cancellation_status || '|' || COALESCE(cancellation_source_item_id, '') FROM events WHERE id=?`
	for id, want := range map[string]string{"youtube-AAAAAAAAAAA": "llm_suspected|post-2", duplicate: "none|", "x-other": "none|"} {
		if got := f.text(overlay, id); got != want {
			t.Errorf("%s overlay = %q, want %q", id, got, want)
		}
	}
	page, err := f.store.ListAdminEvents(ctx, sqlite.AdminEventFilter{Attention: true, Today: "2099-05-01", PageSize: 100})
	if err != nil {
		t.Fatal(err)
	}
	queued := []string{}
	for _, event := range page.Items {
		if event.Review != nil && event.Review.Kind == sqlite.AttentionSuspected {
			queued = append(queued, event.ID)
		}
	}
	if want := []string{"youtube-AAAAAAAAAAA"}; !slices.Equal(queued, want) {
		t.Fatalf("suspected cancellations in the Review queue = %v, want %v", queued, want)
	}
}

// Merged rows resolve to the event they are merged into: rows of one shown
// event count once, rows of two shown events are ambiguous, and an exact
// match on a row whose shown event is gone selects nothing.
func TestCancellationTargetsResolveMergedRows(t *testing.T) {
	f := newFixture(t)
	add := func(id, title, day, into string, deleted bool) {
		t.Helper()
		var mergedInto, deletedAt any
		if into != "" {
			mergedInto = into
		}
		if deleted {
			deletedAt = testTimestamp
		}
		f.exec(`INSERT INTO events (id, source, title, starts_on, starts_at, time_precision, event_type, provenance, manual_locked,
			created_at, updated_at, merged_into, merge_source, deleted_at)
			VALUES (?, 'x', ?, ?, ?, 'exact', 'stream', 'automatic', 0, ?, ?, ?, CASE WHEN ? IS NULL THEN NULL ELSE 'manual' END, ?)`,
			id, title, day, day+"T11:00:00.000Z", testTimestamp, testTimestamp, mergedInto, mergedInto, deletedAt)
	}
	// One shown event and its duplicate on a day.
	add("shown", "Shown", "2099-06-01", "", false)
	add("shown-dup", "Duplicate", "2099-06-01", "shown", false)
	// Two shown events whose duplicates share a title.
	add("first", "First", "2099-06-02", "", false)
	add("first-dup", "Shared", "2099-06-02", "first", false)
	add("second", "Second", "2099-06-02", "", false)
	add("second-dup", "Shared", "2099-06-02", "second", false)
	// A duplicate of a retired event beside a shown one.
	add("gone", "Gone", "2099-06-03", "", true)
	add("gone-dup", "Orphan", "2099-06-03", "gone", false)
	add("beside", "Beside", "2099-06-03", "", false)
	// A chain through another duplicate.
	add("chain-root", "Root", "2099-06-04", "", false)
	add("chain-mid", "Middle", "2099-06-04", "chain-root", false)
	add("chain-leaf", "Leaf", "2099-06-04", "chain-mid", false)
	add("chain-other", "Other", "2099-06-04", "", false)

	for _, tc := range []struct {
		title, day    string
		want, matched []string
	}{
		{"Duplicate", "2099-06-01", []string{"shown"}, []string{"shown-dup"}},
		{"Unnamed", "2099-06-01", []string{"shown"}, []string{"shown", "shown-dup"}},
		{"Shared", "2099-06-02", []string{}, []string{}},
		{"Orphan", "2099-06-03", []string{}, []string{}},
		{"Unnamed", "2099-06-03", []string{"beside"}, []string{"beside"}},
		{"Leaf", "2099-06-04", []string{"chain-root"}, []string{"chain-leaf"}},
	} {
		got, matched, err := findCancellationTargets(context.Background(), f.db, []normalizedEvent{{title: tc.title, startsOn: tc.day}})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, tc.want) || !slices.Equal(matched, tc.matched) {
			t.Errorf("%s on %s = %v matched %v, want %v matched %v", tc.title, tc.day, got, matched, tc.want, tc.matched)
		}
	}
}

// A post read again with a cancellation of its own merged entry beside other
// entries keeps the evidence the cancellation names, so the entry stays and
// stays merged, while the overlay lands on the shown event it is merged into.
func TestCancellationOfAPostsOwnMergedEntryKeepsItsEvidence(t *testing.T) {
	ctx := context.Background()
	f := messageFixture(t)
	f.scan()
	duplicate := f.text(`SELECT id FROM events`)
	f.exec(`INSERT INTO events (id, source, source_item_id, source_key, title, starts_on, starts_at, time_precision,
		event_type, url, provenance, manual_locked, created_at, updated_at)
		VALUES ('youtube-AAAAAAAAAAA', 'youtube', 'AAAAAAAAAAA', 'reservation', '【歌枠】synthetic', ?, '2099-05-03T11:59:16.000Z',
		'exact', 'stream', 'https://www.youtube.com/watch?v=AAAAAAAAAAA', 'automatic', 0, ?, ?)`, songDate, testTimestamp, testTimestamp)
	if counts, err := f.store.ReconcileEventMerges(ctx, time.Date(2099, 5, 1, 0, 0, 0, 0, time.UTC)); err != nil || counts.Merged != 1 {
		t.Fatalf("reconcile=%+v %v", counts, err)
	}
	entry := func(title, date, clock, status string) any {
		return jsvalue.Obj("title", title, "detail", nil, "date", date, "time", clock, "endTime", nil,
			"timePrecision", "exact", "status", status, "eventType", "stream", "url", nil, "confidence", 0.8, "evidence", "synthetic evidence")
	}
	reply := jsvalue.Stringify(jsvalue.Obj(
		"classification", "schedule",
		"events", []any{entry(songTitle, songDate, songClock, "cancelled"), entry("別枠", "2099-05-06", "20:00", "scheduled")},
		"confidence", 0.8, "evidence", "中止と別枠", "reason", "配信中止", "action", "add"))
	f.provider.respond = func(recordedRequest) (int, string) { return http.StatusOK, chatReply(reply) }
	f.requestReprocess("post-1")
	if result := f.scan(); result.Status != "success" {
		t.Fatalf("status = %q %v", result.Status, result.Counts)
	}
	state := `SELECT (deleted_at IS NULL) || '|' || COALESCE(merged_into, '') || '|' || COALESCE(merge_source, '') FROM events WHERE id=?`
	if got := f.text(state, duplicate); got != "1|youtube-AAAAAAAAAAA|rule" {
		t.Errorf("cancelled entry = %q, want it live and merged", got)
	}
	if got := f.text(`SELECT COUNT(*) FROM event_sources WHERE event_id=? AND source_item_id='post-1' AND deleted_at IS NULL`, duplicate); got != "1" {
		t.Errorf("cancelled entry's live evidence = %s, want 1", got)
	}
	overlay := `SELECT cancellation_status || '|' || COALESCE(cancellation_source_item_id, '') FROM events WHERE id=?`
	for id, want := range map[string]string{"youtube-AAAAAAAAAAA": "llm_suspected|post-1", duplicate: "none|"} {
		if got := f.text(overlay, id); got != want {
			t.Errorf("%s overlay = %q, want %q", id, got, want)
		}
	}
	if got := f.text(`SELECT COUNT(*) FROM events WHERE title='別枠' AND deleted_at IS NULL`); got != "1" {
		t.Errorf("the post's other entry = %s, want 1", got)
	}
	page, err := f.store.ListAdminEvents(ctx, sqlite.AdminEventFilter{Attention: true, Today: "2099-05-01", PageSize: 100})
	if err != nil {
		t.Fatal(err)
	}
	queued := []string{}
	for _, event := range page.Items {
		if event.Review != nil && event.Review.Kind == sqlite.AttentionSuspected {
			queued = append(queued, event.ID)
		}
	}
	if want := []string{"youtube-AAAAAAAAAAA"}; !slices.Equal(queued, want) {
		t.Errorf("suspected cancellations in the Review queue = %v, want %v", queued, want)
	}
}
