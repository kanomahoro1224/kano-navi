package sqlite

import (
	"context"
	"testing"
)

// retire runs RetireUnsupportedEvent in its own transaction.
func (f *mergeFixture) retire(id string) bool {
	f.t.Helper()
	ctx := context.Background()
	tx, err := f.s.DB().BeginTx(ctx, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	defer tx.Rollback()
	retired, err := RetireUnsupportedEvent(ctx, tx, id, "2026-10-24T03:00:00.000Z")
	if err != nil {
		f.t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		f.t.Fatal(err)
	}
	return retired
}

// Retiring an event left without announcing evidence releases every merge
// into it that the rules or an operator made, so nothing stays hidden behind
// the tombstone; another owner's merge stays.
func TestRetiringAnEventReleasesMergesIntoIt(t *testing.T) {
	f := newMergeFixture(t)
	f.add("x-target", "x", "Synthetic stream", "2026-10-25", "20:00", "stream")
	f.add("x-rule", "x", "Synthetic notice", "2026-10-25", "", "stream",
		"merged_into='x-target',merge_source='rule',merge_reason='rule_a:title',merged_at='2026-10-01T00:00:00.000Z'")
	f.add("x-manual", "x", "Synthetic duplicate", "2026-10-25", "", "stream",
		"merged_into='x-target',merge_source='manual',merge_reason='manual',merged_at='2026-10-01T00:00:00.000Z'")
	f.add("x-other", "x", "Synthetic other", "2026-10-25", "", "stream",
		"merged_into='x-target',merge_source='synthetic-owner',merge_reason='owner',merged_at='2026-10-01T00:00:00.000Z'")

	if !f.retire("x-target") {
		t.Fatal("an event without evidence was not retired")
	}
	f.expect(map[string]string{
		"x-rule":   unmerged,
		"x-manual": "|manual|unmerged_from:x-target",
		"x-other":  "x-target|synthetic-owner|owner",
	})
	var mergedAt string
	if err := f.s.DB().QueryRow(`SELECT merged_at FROM events WHERE id='x-manual'`).Scan(&mergedAt); err != nil || mergedAt != "2026-10-24T03:00:00.000Z" {
		t.Fatalf("undone merge time = %q %v", mergedAt, err)
	}
	if f.retire("x-target") {
		t.Fatal("a retired event was retired again")
	}
}

// An event that keeps announcing evidence, or an operator's event, is not
// retired, and the merges into it stay.
func TestRetiringKeepsSupportedAndOperatorEvents(t *testing.T) {
	f := newMergeFixture(t)
	f.add("x-supported", "x", "Synthetic stream", "2026-10-25", "20:00", "stream")
	f.exec(`INSERT INTO event_sources(event_id,source,source_item_id,source_key,raw_json,created_at,updated_at)
		VALUES('x-supported','x','post-1','key','{}','2026-10-01T00:00:00.000Z','2026-10-01T00:00:00.000Z')`)
	f.add("x-locked", "x", "Synthetic edit", "2026-10-26", "20:00", "stream", "provenance='manual',manual_locked=1")
	for _, target := range []string{"x-supported", "x-locked"} {
		id := target + "-duplicate"
		f.add(id, "x", "Synthetic duplicate", "2026-10-25", "", "stream",
			"merged_into='"+target+"',merge_source='manual',merge_reason='manual',merged_at='2026-10-01T00:00:00.000Z'")
		if f.retire(target) {
			t.Fatalf("%s was retired", target)
		}
		f.expect(map[string]string{id: target + "|manual|manual"})
	}
}
