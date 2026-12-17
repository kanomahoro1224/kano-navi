package schedule

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yexca/kano-navi/backend/internal/jsvalue"
	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
)

// dump lists every row of table in rowid order, every column included.
func (f *fixture) dump(table string) string {
	f.t.Helper()
	rows, err := f.db.Query(`SELECT * FROM ` + table + ` ORDER BY rowid`)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		f.t.Fatal(err)
	}
	var out strings.Builder
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err = rows.Scan(pointers...); err != nil {
			f.t.Fatal(err)
		}
		fmt.Fprintf(&out, "%v\n", values)
	}
	if err = rows.Err(); err != nil {
		f.t.Fatal(err)
	}
	return out.String()
}

// handOver claims a run for a worker, lets its lease expire, recovers the
// run and claims it again for a second worker, as the executor does after a
// worker stalls. It returns the stale lease and the current one.
func (f *fixture) handOver() (stale, current sqlite.WorkflowLease) {
	f.t.Helper()
	ctx := context.Background()
	definition := sqlite.WorkflowDefinition{ID: sqlite.AdhocFetchWorkflow, Steps: []string{"schedule"}}
	run, err := f.store.CreateWorkflowRun(ctx, definition, "operator", "", map[string]bool{"schedule": false}, time.Now())
	if err != nil {
		f.t.Fatal(err)
	}
	if stale, err = f.store.ClaimWorkflowRun(ctx, run.ID, "stale-worker", time.Now(), time.Minute); err != nil {
		f.t.Fatal(err)
	}
	f.exec(`UPDATE workflow_leases SET expires_at='2026-01-01T00:00:00.000Z'`)
	if recovered, err := f.store.RecoverWorkflowRuns(ctx, time.Now()); err != nil || recovered != 1 {
		f.t.Fatalf("recovered %d runs: %v", recovered, err)
	}
	if current, err = f.store.ClaimWorkflowRun(ctx, run.ID, "fresh-worker", time.Now(), time.Minute); err != nil {
		f.t.Fatal(err)
	}
	if current.Generation <= stale.Generation {
		f.t.Fatalf("generation %d after %d", current.Generation, stale.Generation)
	}
	return stale, current
}

// A worker whose run lost its lease to another generation cannot write a
// model result: the post's events, their evidence and the dashboard revision
// stay as they were. The run's current owner writes it.
func TestStaleLeaseCannotApplyAnExtraction(t *testing.T) {
	f := newFixture(t)
	f.addPost("p1", "", "synthetic post", "2026-04-01T00:00:00.000Z", "")
	f.applyEntries("p1", "schedule", listedStream("Synthetic stream", "20:00", nil, nil))
	stale, current := f.handOver()

	published := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	result := jsvalue.Obj("classification", "schedule", "events", []any{listedStream("Synthetic stream", "21:00", nil, nil)},
		"confidence", 0.9, "evidence", "e", "reason", nil, "action", "add")
	normalized, err := xProfile.normalizeResult(result, "p1", "https://x.com/synthetic_handle/status/p1", "", published, published)
	if err != nil {
		t.Fatal(err)
	}
	events, evidence, revision := f.dump("events"), f.dump("event_sources"), f.number(revisionQuery)
	ctx := context.Background()
	if err = f.run.applyExtraction(sqlite.WithSourceLease(ctx, stale), "x", "p1", 2, normalized); !errors.Is(err, sqlite.ErrLeaseLost) {
		t.Fatalf("stale apply = %v, want ErrLeaseLost", err)
	}
	if f.dump("events") != events || f.dump("event_sources") != evidence || f.number(revisionQuery) != revision {
		t.Fatal("a stale lease changed the events, their evidence or the revision")
	}

	if err = f.run.applyExtraction(sqlite.WithSourceLease(ctx, current), "x", "p1", 2, normalized); err != nil {
		t.Fatalf("current apply: %v", err)
	}
	if f.dump("events") == events || f.number(revisionQuery) <= revision {
		t.Fatal("the current lease did not write the result")
	}
}

// A stale lease cannot record a schedule image verdict either: the image's
// public verdict and the revision stay as they were.
func TestStaleLeaseCannotRecordAnImageVerdict(t *testing.T) {
	f, _ := boardFixture(t)
	f.scan()
	const assetID = "schedule-2026-04-27"
	review, err := getAssetReview(context.Background(), f.db, assetID)
	if err != nil || review == nil || review.llmStatus != "schedule" {
		t.Fatalf("review = %+v, %v", review, err)
	}
	stale, _ := f.handOver()
	reviews, revision := f.dump("schedule_asset_reviews"), f.number(revisionQuery)
	applied, err := f.run.upsertAssetReview(sqlite.WithSourceLease(context.Background(), stale), reviewUpdate{
		assetID: assetID, expectURL: review.url, expectVersion: review.assetVersion, llmStatus: "not_schedule",
	})
	if !errors.Is(err, sqlite.ErrLeaseLost) || applied {
		t.Fatalf("stale verdict = %v, %v; want ErrLeaseLost", applied, err)
	}
	if f.dump("schedule_asset_reviews") != reviews || f.number(revisionQuery) != revision {
		t.Fatal("a stale lease changed the image verdict or the revision")
	}
}

// A scan that finds its lease lost when it writes a model result stops there:
// it does not ask the model again and writes no event.
func TestLostLeaseStopsTheScanAfterTheCall(t *testing.T) {
	f := messageFixture(t)
	stale, _ := f.handOver()
	revision := f.number(revisionQuery)
	// Run reports the lost lease as a store failure, without its detail.
	if _, err := f.run.Run(sqlite.WithSourceLease(context.Background(), stale)); !errors.Is(err, ErrStore) {
		t.Fatalf("run = %v, want ErrStore", err)
	}
	if f.provider.count() != 1 || f.number(`SELECT COUNT(*) FROM events`) != 0 || f.number(revisionQuery) != revision {
		t.Fatalf("%d calls, %d events, revision %d -> %d", f.provider.count(), f.number(`SELECT COUNT(*) FROM events`), revision, f.number(revisionQuery))
	}
}
