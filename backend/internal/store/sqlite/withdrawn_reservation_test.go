package sqlite

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/yexca/kano-navi/backend/internal/testutil"
)

// A reservation made private or removed before it aired reads as cancelled
// on the board and the calendar at once, whatever the model suspects, and
// leaves the stage and the shelf. An aired broadcast made private (even one
// whose on-air state has gone stale), an
// operator's availability correction and an operator's lock keep their state.
func TestAWithdrawnReservationReadsAsCancelled(t *testing.T) {
	path := testutil.NewSnapshot(t)
	now := time.Date(2026, 11, 2, 4, 0, 0, 0, time.UTC)
	at := func(offset time.Duration) string { return now.Add(offset).Format(time.RFC3339) }
	// Each video's event links its watch page and starts at its start.
	for _, row := range []struct {
		video, event, scheduled, availability, cancellation string
		manual, liveStatus, duration                        any
		locked                                              int
	}{
		{"WWWWWWWWWWW", "withdrawn", at(9 * time.Hour), "private", "llm_suspected", nil, nil, nil, 0},
		{"RRRRRRRRRRR", "removed", at(-time.Hour), "removed", "none", nil, nil, nil, 0},
		{"LLLLLLLLLLL", "locked", at(10 * time.Hour), "private", "none", nil, nil, nil, 1},
		{"MMMMMMMMMMM", "corrected", at(11 * time.Hour), "private", "none", "public", nil, nil, 0},
		{"PPPPPPPPPPP", "public", at(12 * time.Hour), "public", "none", nil, nil, nil, 0},
		{"AAAAAAAAAAA", "aired", at(-48 * time.Hour), "private", "none", nil, "ended", 3600, 0},
		// Made private right after it aired: the last check saw it on air,
		// long enough ago to be stale, and no length was ever reported.
		{"SSSSSSSSSSS", "stale", at(-49 * time.Hour), "private", "none", nil, "live", nil, 0},
	} {
		link := "https://www.youtube.com/watch?v=" + row.video
		testutil.Exec(t, path, `INSERT INTO videos (id,source,title,published_at,scheduled_at,url,kind,is_upcoming,availability,manual_availability,live_status,live_checked_at,duration_seconds) VALUES (?,'youtube',?,?,?,?,'stream',?,?,?,?,?,?)`,
			row.video, row.video, at(-72*time.Hour), row.scheduled, link, row.scheduled > at(0), row.availability, row.manual, row.liveStatus, at(-47*time.Hour), row.duration)
		testutil.Exec(t, path, `INSERT INTO events (id,source,title,starts_on,starts_at,time_precision,event_type,status,url,provenance,manual_locked,cancellation_status,created_at,updated_at) VALUES (?,'youtube',?,?,?,'exact','stream','scheduled',?,'automatic',?,?,'','')`,
			row.event, row.event, row.scheduled[:10], row.scheduled, link, row.locked, row.cancellation)
	}
	store, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	board, err := store.GetDashboard(ctx, 3, now)
	if err != nil {
		t.Fatal(err)
	}
	wantStates := map[string]string{"withdrawn": "cancelled", "removed": "cancelled", "locked": "upcoming", "corrected": "upcoming", "public": "upcoming", "aired": "done", "stale": "done"}
	states := map[string]string{}
	for _, event := range board.Events {
		if _, ok := wantStates[event.ID]; ok {
			states[event.ID] = event.View.State
		}
	}
	if !reflect.DeepEqual(states, wantStates) {
		t.Fatalf("board states = %v, want %v", states, wantStates)
	}
	if board.Summary.NextStream == nil || board.Summary.NextStream.ID != "MMMMMMMMMMM" {
		t.Fatalf("next stream = %+v", board.Summary.NextStream)
	}
	if board.Summary.NextEvent == nil || board.Summary.NextEvent.ID != "locked" {
		t.Fatalf("next event = %+v", board.Summary.NextEvent)
	}
	if want := []string{"MMMMMMMMMMM", "PPPPPPPPPPP"}; !reflect.DeepEqual(board.Projection.Shelf.Reservations, want) {
		t.Fatalf("reservations = %v, want %v", board.Projection.Shelf.Reservations, want)
	}
	for _, video := range board.Videos {
		withdrawn := video.ID == "WWWWWWWWWWW" || video.ID == "RRRRRRRRRRR" || video.ID == "LLLLLLLLLLL"
		if withdrawn && (!video.IsCancelled || video.View.Phase != "cancelled" || video.View.ShelfGroup != "" || video.View.FocusEligible) {
			t.Errorf("withdrawn %s: cancelled=%v view=%+v", video.ID, video.IsCancelled, video.View)
		}
		if (video.ID == "AAAAAAAAAAA" || video.ID == "SSSSSSSSSSS") && (video.IsCancelled || video.View.Phase != "past") {
			t.Errorf("aired %s: cancelled=%v view=%+v", video.ID, video.IsCancelled, video.View)
		}
	}

	page, err := store.GetCalendarPageAt(ctx, "2026-10-26", "2026-11-08", 1, 100, now)
	if err != nil {
		t.Fatal(err)
	}
	calendar := map[string]string{}
	for _, event := range page.Items {
		calendar[event.ID] = event.View.State
		if event.ID == "withdrawn" && !event.Cancelled() {
			t.Errorf("the feed would not cancel %s", event.ID)
		}
	}
	if !reflect.DeepEqual(calendar, wantStates) {
		t.Fatalf("calendar states = %v, want %v", calendar, wantStates)
	}
}

// A broadcast made private or removed while on air, such as a waiting room
// started by mistake, reads as over on the board and the calendar at once,
// whether its last check is fresh or stale, and leaves the stage to the
// stream that is really on. A members-only broadcast and an operator's
// availability correction stay on air.
func TestABroadcastTakenDownOnAirReadsAsOver(t *testing.T) {
	path := testutil.NewSnapshot(t)
	now := time.Date(2026, 11, 2, 13, 0, 0, 0, time.UTC)
	at := func(offset time.Duration) string { return now.Add(offset).Format(time.RFC3339) }
	for _, row := range []struct {
		video, event, scheduled, availability string
		manual                                any
		checked                               string
	}{
		{"FFFFFFFFFFF", "fresh", at(-50 * time.Minute), "private", nil, at(-time.Minute)},
		{"SSSSSSSSSSS", "stale", at(-40 * time.Minute), "removed", nil, at(-39 * time.Minute)},
		{"OOOOOOOOOOO", "on", at(-30 * time.Minute), "public", nil, at(-time.Minute)},
		{"MMMMMMMMMMM", "members", at(-29 * time.Minute), "members", nil, at(-time.Minute)},
		{"CCCCCCCCCCC", "corrected", at(-28 * time.Minute), "private", "public", at(-time.Minute)},
	} {
		link := "https://www.youtube.com/watch?v=" + row.video
		testutil.Exec(t, path, `INSERT INTO videos (id,source,title,published_at,scheduled_at,url,kind,is_upcoming,availability,manual_availability,live_status,live_checked_at) VALUES (?,'youtube',?,?,?,?,'stream',0,?,?,'live',?)`,
			row.video, row.video, at(-72*time.Hour), row.scheduled, link, row.availability, row.manual, row.checked)
		testutil.Exec(t, path, `INSERT INTO events (id,source,title,starts_on,starts_at,time_precision,event_type,status,url,provenance,manual_locked,cancellation_status,created_at,updated_at) VALUES (?,'youtube',?,?,?,'exact','stream','live',?,'automatic',0,'none','','')`,
			row.event, row.event, row.scheduled[:10], row.scheduled, link)
	}
	store, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	board, err := store.GetDashboard(ctx, 3, now)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"fresh": "done ended", "stale": "done ended", "on": "live live", "members": "live live", "corrected": "live live"}
	states := func(events []DashboardEvent) map[string]string {
		out := map[string]string{}
		for _, event := range events {
			if event.Cancelled() {
				t.Errorf("%s reads as cancelled", event.ID)
			}
			out[event.ID] = event.View.State + " " + valueOrEmpty(event.LiveStatus)
		}
		return out
	}
	if got := states(board.Events); !reflect.DeepEqual(got, want) {
		t.Errorf("board states = %v, want %v", got, want)
	}
	for _, video := range board.Videos {
		wantPhase := "live"
		if video.ID == "FFFFFFFFFFF" || video.ID == "SSSSSSSSSSS" {
			wantPhase = "past"
		}
		if video.View.Phase != wantPhase || video.View.FocusEligible != (wantPhase == "live") || video.IsCancelled {
			t.Errorf("video %s: cancelled=%v view=%+v", video.ID, video.IsCancelled, video.View)
		}
	}
	for _, id := range board.Projection.Focus.VideoIDs {
		if id == "FFFFFFFFFFF" || id == "SSSSSSSSSSS" {
			t.Errorf("%s stays in the focus", id)
		}
	}
	page, err := store.GetCalendarPageAt(ctx, "2026-11-02", "2026-11-08", 1, 100, now)
	if err != nil {
		t.Fatal(err)
	}
	if got := states(page.Items); !reflect.DeepEqual(got, want) {
		t.Errorf("calendar states = %v, want %v", got, want)
	}
}
