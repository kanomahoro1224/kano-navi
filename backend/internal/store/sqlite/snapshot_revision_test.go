package sqlite

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/yexca/kano-navi/backend/internal/testutil"
	"github.com/yexca/kano-navi/backend/internal/works"
)

// A public projection reads the revision before its content: a write that
// commits between two of its queries leaves the response with the revision
// from before the write, so the client reloads once more instead of taking
// older content for current. Both the production read pool and a store
// without one are covered.
func TestProjectionsReadTheRevisionBeforeTheirContent(t *testing.T) {
	now := time.Date(2026, 11, 2, 4, 0, 0, 0, time.UTC)
	reads := map[string]func(context.Context, *Store) (int64, error){
		"dashboard": func(ctx context.Context, store *Store) (int64, error) {
			board, err := store.GetDashboard(ctx, 3, now)
			if err != nil {
				return 0, err
			}
			return board.Meta.Revision, nil
		},
		"calendar": func(ctx context.Context, store *Store) (int64, error) {
			page, err := store.GetCalendarPageAt(ctx, "2026-10-26", "2026-11-30", 1, 100, now)
			if err != nil {
				return 0, err
			}
			return page.Revision, nil
		},
		"post archive": func(ctx context.Context, store *Store) (int64, error) {
			page, err := store.GetPostArchive(ctx, "2026-10-26", "2026-11-30", "", "", 1, 30)
			if err != nil {
				return 0, err
			}
			return page.Revision, nil
		},
		"video archive": func(ctx context.Context, store *Store) (int64, error) {
			page, err := store.GetVideoArchive(ctx, "2026-10-26", "2026-11-30", "", 1, 20, now)
			if err != nil {
				return 0, err
			}
			return page.Revision, nil
		},
		"post months": func(ctx context.Context, store *Store) (int64, error) {
			_, revision, err := store.GetPostMonths(ctx, "")
			return revision, err
		},
		"video months": func(ctx context.Context, store *Store) (int64, error) {
			_, revision, err := store.GetVideoMonths(ctx)
			return revision, err
		},
		"works": func(ctx context.Context, store *Store) (int64, error) {
			overlay, err := store.GetWorksOverlay(ctx, works.Index{})
			if err != nil {
				return 0, err
			}
			return overlay.Revision, nil
		},
	}
	opens := map[string]func(string) (*Store, error){
		"read pool":    OpenStandalone,
		"no read pool": OpenReadOnly,
	}
	const bump = `INSERT INTO app_settings(key,value,updated_at) VALUES('dashboard_revision','1','')
		ON CONFLICT(key) DO UPDATE SET value=CAST(CAST(value AS INTEGER)+1 AS TEXT)`
	for name, read := range reads {
		for mode, open := range opens {
			t.Run(name+"/"+mode, func(t *testing.T) {
				path := testutil.NewSnapshot(t)
				testutil.Exec(t, path, bump)
				store, err := open(path)
				if err != nil {
					t.Fatal(err)
				}
				defer store.Close()
				before, err := store.GetDashboardRevision(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				steps := 0
				// The write commits after the projection's first content
				// query and before the rest.
				ctx := context.WithValue(context.Background(), readStepKey{}, func() {
					steps++
					if steps == 1 {
						testutil.Exec(t, path, bump)
					}
				})
				got, err := read(ctx, store)
				if err != nil {
					t.Fatal(err)
				}
				if steps == 0 {
					t.Fatal("the projection never reached its read step")
				}
				after, err := store.GetDashboardRevision(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				if after != before+1 {
					t.Fatalf("stored revision %d after the write, want %d", after, before+1)
				}
				if got != before {
					t.Fatalf("revision %d, want %d: the response must not carry a revision newer than its content", got, before)
				}
			})
		}
	}
}

// The calendar read through the production read pool uses the instant it is
// given, as the event view lookup does: a broadcast checked a minute before
// that instant is on air there, whatever the wall clock says.
func TestTheCalendarReadPoolKeepsTheGivenInstant(t *testing.T) {
	now := time.Date(2026, 10, 24, 11, 30, 0, 0, time.UTC)
	link := "https://www.youtube.com/watch?v=onairstream"
	path := testutil.NewSnapshot(t)
	testutil.Exec(t, path, `INSERT INTO videos (id,source,title,url,kind,live_status,live_checked_at) VALUES ('onairstream','youtube','On air',?,'stream','live',?)`,
		link, now.Add(-time.Minute).Format(time.RFC3339Nano))
	testutil.Exec(t, path, `INSERT INTO events (id,source,title,starts_on,starts_at,event_type,status,url,created_at,updated_at) VALUES ('stream','youtube','Stream','2026-10-24','2026-10-24T11:00:00.000Z','stream','scheduled',?,'','')`, link)
	store, err := OpenStandalone(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if store.readDB == nil {
		t.Fatal("the store has no read pool")
	}
	ctx := context.Background()

	page, err := store.GetCalendarPageAt(ctx, "2026-10-19", "2026-10-25", 1, 100, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].ID != "stream" {
		t.Fatalf("calendar items = %v", eventIDs(page.Items))
	}
	views, err := store.PublicEventViews(ctx, []string{"stream"}, now)
	if err != nil {
		t.Fatal(err)
	}
	event := page.Items[0]
	if event.LiveStatus == nil || *event.LiveStatus != "live" {
		t.Fatalf("calendar live status = %v, want live", event.LiveStatus)
	}
	if !reflect.DeepEqual(event.View, views["stream"]) {
		t.Fatalf("calendar view = %+v, event view %+v", event.View, views["stream"])
	}
}
