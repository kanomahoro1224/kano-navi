package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/yexca/kano-navi/backend/internal/testutil"
)

func TestManualEventCommandsAreAtomicAndLocked(t *testing.T) {
	path := testutil.NewSnapshot(t)
	store, err := OpenAdminWrites(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	e, err := store.CreateManualEvent(context.Background(), EventInput{ID: "manual-1", Title: "Synthetic", StartsOn: "2026-10-12"})
	if err != nil {
		t.Fatal(err)
	}
	if e.Provenance != "manual" || !e.ManualLocked || e.TimePrecision != "unknown" {
		t.Fatalf("event=%+v", e)
	}
	if _, err = store.UpdateManualEvent(context.Background(), "manual-1", EventInput{Title: "Edited", StartsOn: "2026-10-12", CancellationStatus: "manual_confirmed"}); err == nil {
		t.Fatal("missing cancellation reason accepted")
	}
	if _, err = store.DeleteManualEvent(context.Background(), "manual-1"); err != nil {
		t.Fatal(err)
	}
	if e, err = store.DeleteManualEvent(context.Background(), "missing"); err == nil || e.ID != "" {
		t.Fatal("missing delete accepted")
	}
}

// An edited automatic entry keeps the extraction that produced it, and a
// single event reads back exactly as the console list shows it.
func TestEditedEventReadsBackAsTheListShowsIt(t *testing.T) {
	path := testutil.NewSnapshot(t)
	store, err := OpenAdminWrites(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()
	if _, err = store.DB().ExecContext(ctx, `INSERT INTO events(id,source,source_item_id,title,starts_on,provenance,manual_locked,confidence,extraction_id,created_at,updated_at)
 VALUES('x-synthetic','x','100','Synthetic stream','2099-01-02','automatic',0,0.5,42,'2026-01-01T00:00:00.000Z','2026-01-01T00:00:00.000Z')`); err != nil {
		t.Fatal(err)
	}
	edited, err := store.UpdateManualEvent(ctx, "x-synthetic", EventInput{Title: "Edited stream", StartsOn: "2099-01-02"})
	if err != nil {
		t.Fatal(err)
	}
	if edited.ExtractionID == nil || *edited.ExtractionID != 42 || !edited.ManualLocked || edited.Title != "Edited stream" {
		t.Fatalf("edited=%+v extraction=%v", edited, edited.ExtractionID)
	}
	listed, err := store.ListAdminEvents(ctx, AdminEventFilter{Search: "Edited stream"})
	if err != nil || len(listed.Items) != 1 {
		t.Fatalf("listed=%+v err=%v", listed, err)
	}
	if !reflect.DeepEqual(edited, listed.Items[0]) {
		t.Fatalf("single read differs from the list:\n%+v\n%+v", edited, listed.Items[0])
	}
	if _, err = store.GetAdminEvent(ctx, "missing"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing err=%v", err)
	}
}

func TestReadOnlyEventCommandsFailWithoutMutation(t *testing.T) {
	path := testutil.NewSnapshot(t)
	store, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err = store.CreateManualEvent(context.Background(), EventInput{Title: "x", StartsOn: "2026-10-12"}); err != ErrReadOnly {
		t.Fatalf("err=%v", err)
	}
}

// A sale's close time falls on its close date in Japan, whichever caller
// writes it.
func TestManualSaleCloseTimeFallsOnItsCloseDate(t *testing.T) {
	path := testutil.NewSnapshot(t)
	store, err := OpenAdminWrites(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()
	for _, endsAt := range []string{"2026-11-20T10:00:00.000Z", "2026-11-06T15:00:00.000Z", "not-an-instant"} {
		if _, err = store.CreateManualEvent(ctx, EventInput{Title: "Synthetic goods", StartsOn: "2026-11-05", EndsOn: "2026-11-06", EndsAt: endsAt, EventType: "sale"}); err != ErrEventInvalid {
			t.Fatalf("endsAt %s: err=%v", endsAt, err)
		}
	}
	// 23:59 in Japan on 6 November.
	if _, err = store.CreateManualEvent(ctx, EventInput{Title: "Synthetic goods", StartsOn: "2026-11-05", EndsOn: "2026-11-06", EndsAt: "2026-11-06T14:59:00.000Z", EventType: "sale"}); err != nil {
		t.Fatal(err)
	}
}

// A confirmation that read an event before an operator deleted it answers
// not found and leaves the locked tombstone as the delete wrote it, whether
// the delete lands before the confirmation's transaction or inside a stale
// save of the values read earlier.
func TestConfirmationNeverRestoresADeletedEvent(t *testing.T) {
	path := testutil.NewSnapshot(t)
	store, err := OpenAdminWrites(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()
	if _, err = store.DB().ExecContext(ctx, `INSERT INTO events(id,source,source_item_id,source_key,title,starts_on,provenance,manual_locked,created_at,updated_at)
 VALUES('x-synthetic','x','100','slot-1','Synthetic stream','2099-01-02','automatic',0,'2026-01-01T00:00:00.000Z','2026-01-01T00:00:00.000Z')`); err != nil {
		t.Fatal(err)
	}
	stale, err := store.GetAdminEvent(ctx, "x-synthetic")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.DeleteManualEvent(ctx, "x-synthetic"); err != nil {
		t.Fatal(err)
	}
	tombstone := func() string {
		var state string
		if err := store.DB().QueryRowContext(ctx, `SELECT provenance||'/'||manual_locked||'/'||deleted_at||'/'||updated_at||'/'||title||'/'||
 (SELECT COUNT(*) FROM event_sources WHERE event_id=events.id AND source_key='confirmed') FROM events WHERE id='x-synthetic'`).Scan(&state); err != nil {
			t.Fatal(err)
		}
		return state
	}
	deleted := tombstone()
	staleInput := EventInput{Title: stale.Title + " confirmed", StartsOn: stale.StartsOn, CancellationStatus: stale.CancellationStatus}

	merged := false
	if _, err = store.ConfirmManualEvent(ctx, "x-synthetic", func(AdminEvent) (EventInput, error) {
		merged = true
		return staleInput, nil
	}); !errors.Is(err, sql.ErrNoRows) || merged {
		t.Fatalf("confirming a tombstone err=%v merged=%v", err, merged)
	}
	// The confirmation's save itself refuses the tombstone, so a delete that
	// commits after the values were read cannot be undone by them either.
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err = saveManualEvent(ctx, tx, "x-synthetic", staleInput, true); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("stale confirmation save err=%v", err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if got := tombstone(); got != deleted || !strings.HasPrefix(got, "manual/1/") {
		t.Fatalf("tombstone=%s, want %s", got, deleted)
	}
}

// A confirmation merges its overrides into the event as it stands in the
// confirmation's transaction, not into a copy read before a later edit.
func TestConfirmationMergesTheCurrentEvent(t *testing.T) {
	path := testutil.NewSnapshot(t)
	store, err := OpenAdminWrites(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()
	if _, err = store.CreateManualEvent(ctx, EventInput{ID: "manual-1", Title: "Synthetic", StartsOn: "2099-01-02"}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.GetAdminEvent(ctx, "manual-1"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.UpdateManualEvent(ctx, "manual-1", EventInput{Title: "Edited", StartsOn: "2099-01-03"}); err != nil {
		t.Fatal(err)
	}
	confirmed, err := store.ConfirmManualEvent(ctx, "manual-1", func(current AdminEvent) (EventInput, error) {
		if current.DeletedAt != nil {
			t.Errorf("merge saw a tombstone: %+v", current)
		}
		return EventInput{Title: current.Title, StartsOn: current.StartsOn}, nil
	})
	if err != nil || confirmed.Title != "Edited" || confirmed.StartsOn != "2099-01-03" {
		t.Fatalf("confirmed=%+v err=%v", confirmed, err)
	}
	// An error from merge is returned as is and saves nothing.
	refused := errors.New("synthetic refusal")
	if _, err = store.ConfirmManualEvent(ctx, "manual-1", func(AdminEvent) (EventInput, error) { return EventInput{}, refused }); !errors.Is(err, refused) {
		t.Fatalf("merge error=%v", err)
	}
	if _, err = store.ConfirmManualEvent(ctx, "missing", func(AdminEvent) (EventInput, error) { return EventInput{}, refused }); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing err=%v", err)
	}
}
