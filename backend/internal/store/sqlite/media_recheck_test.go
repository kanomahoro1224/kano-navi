package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/yexca/kano-navi/backend/internal/digest"
	"github.com/yexca/kano-navi/backend/internal/testutil"
)

func TestPendingMediaRetriesTransientFailuresAndRechecksLiveThumbnails(t *testing.T) {
	p := testutil.NewSnapshot(t)
	s, err := OpenWorkflowCore(p, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	ago := func(d time.Duration) string { return workflowTime(now.Add(-d)) }
	for _, v := range []struct {
		id, start string
		upcoming  int
	}{
		{"upcoming", workflowTime(now.Add(48 * time.Hour)), 1},
		{"soon", workflowTime(now.Add(24 * time.Hour)), 1},
		{"recent", ago(2 * time.Hour), 0},
		{"old", ago(72 * time.Hour), 0},
		{"rejected", workflowTime(now.Add(48 * time.Hour)), 1},
		{"rejected-read", workflowTime(now.Add(24 * time.Hour)), 1},
	} {
		testutil.Exec(t, p, `INSERT INTO videos (id,source,title,published_at,url,is_upcoming) VALUES (?,'youtube',?,?,?,?)`, v.id, v.id, v.start, "https://www.youtube.com/watch?v="+v.id, v.upcoming)
	}
	// This video's watch page was read after its thumbnail's rejected check.
	testutil.Exec(t, p, `UPDATE videos SET live_checked_at=? WHERE id='rejected-read'`, ago(time.Minute))
	cases := []struct {
		name, source, status, lastError, checked, owner string
		want                                            bool
	}{
		{"never checked", "x", "pending", "", "", "", true},
		{"transient failure", "x", "failed", "media_timeout", ago(time.Hour), "", true},
		{"fresh failure", "x", "failed", "media_timeout", ago(time.Minute), "", false},
		{"permanent failure", "x", "failed", "media_invalid_image", ago(time.Hour), "", false},
		{"missing", "youtube", "missing", "media_missing", ago(time.Hour), "", false},
		{"missing retry", "youtube", "missing", "media_missing", ago(25 * time.Hour), "", true},
		{"bilibili retry", "bilibili", "failed", "media_rate_limited", ago(time.Hour), "", true},
		{"upcoming stream", "youtube", "ready", "", ago(time.Hour), "upcoming", true},
		{"recent video", "youtube", "ready", "", ago(time.Hour), "recent", true},
		// A video has one thumbnail link, so this case has its own video.
		{"recently checked", "youtube", "ready", "", ago(time.Minute), "soon", false},
		{"old video", "youtube", "ready", "", ago(time.Hour), "old", false},
		{"unlinked ready", "youtube", "ready", "", ago(time.Hour), "", false},
		// A revalidation rejected with a code that is not retried keeps the
		// file; the timer leaves it, and a later watch-page read checks it.
		{"rejected revalidation", "youtube", "ready", "media_invalid_image", ago(time.Hour), "rejected", false},
		{"rejected then read", "youtube", "ready", "media_response_oversized", ago(time.Hour), "rejected-read", true},
	}
	for _, c := range cases {
		u := "https://i.ytimg.com/vi/" + c.name + "/hqdefault.jpg"
		testutil.Exec(t, p, `INSERT INTO media_assets(id,source,source_url,status,last_error,last_checked_at,etag,created_at,updated_at) VALUES(?,?,?,?,NULLIF(?,''),NULLIF(?,''),'"synthetic"',?,?)`, digest.SHA256Hex(u), c.source, u, c.status, c.lastError, c.checked, ago(96*time.Hour), ago(96*time.Hour))
		if c.owner != "" {
			testutil.Exec(t, p, `INSERT INTO media_links(media_id,owner_type,owner_id,role,position,created_at,updated_at) VALUES(?,'video',?,'thumbnail',0,'2026-01-01T00:00:00.000Z','2026-01-01T00:00:00.000Z')`, digest.SHA256Hex(u), c.owner)
		}
	}
	pending, err := s.PendingMedia(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	selected := map[string]PendingMedia{}
	for _, item := range pending {
		selected[item.SourceURL] = item
	}
	for _, c := range cases {
		item, got := selected["https://i.ytimg.com/vi/"+c.name+"/hqdefault.jpg"]
		if got != c.want {
			t.Fatalf("%s selected = %v, want %v", c.name, got, c.want)
		}
		// Only a ready file is revalidated with its stored validator.
		if got && (item.ETag != "") != (c.status == "ready") {
			t.Fatalf("%s etag = %q", c.name, item.ETag)
		}
	}
}

func TestRemainingMediaCountsOnlyNeverCheckedQueuedAssets(t *testing.T) {
	p := testutil.NewSnapshot(t)
	s, err := OpenWorkflowCore(p, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	checked := workflowTime(time.Now().Add(-time.Hour))
	for _, c := range []struct{ name, source, status, checked string }{
		{"x pending", "x", "pending", ""},
		{"youtube pending", "youtube", "pending", ""},
		{"bilibili pending", "bilibili", "pending", ""},
		{"checked pending", "x", "pending", checked},
		{"ready", "x", "ready", checked},
		{"due retry", "x", "failed", checked},
		{"avatar", "avatar", "pending", ""},
	} {
		u := "https://pbs.twimg.com/media/" + c.name + ".jpg"
		testutil.Exec(t, p, `INSERT INTO media_assets(id,source,source_url,status,last_error,last_checked_at,created_at,updated_at) VALUES(?,?,?,?,CASE WHEN ?='failed' THEN 'media_timeout' END,NULLIF(?,''),'2026-01-01T00:00:00.000Z','2026-01-01T00:00:00.000Z')`, digest.SHA256Hex(u), c.source, u, c.status, c.status, c.checked)
	}
	testutil.Exec(t, p, `INSERT INTO media_assets(id,source,source_url,status,created_at,updated_at) VALUES('x-0123456789abcdef0123456789abcdef','x','https://pbs.twimg.com/media/legacy.jpg','pending','2026-01-01T00:00:00.000Z','2026-01-01T00:00:00.000Z')`)
	if remaining, err := s.RemainingMedia(context.Background()); err != nil || remaining != 3 {
		t.Fatalf("remaining=%d err=%v", remaining, err)
	}
}

func TestPendingMediaChecksNarrowYouTubeThumbnailsForALargerSize(t *testing.T) {
	p := testutil.NewSnapshot(t)
	s, err := OpenWorkflowCore(p, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	ago := func(d time.Duration) string { return workflowTime(now.Add(-d)) }
	day := 24 * time.Hour
	month := 31 * day
	// Most files were cached 40 days ago, so the 30-day spacing applies.
	recent := ago(40 * day)
	cases := []struct {
		name, file, lastError, checked, created string
		width                                   int
		linked, want                            bool
	}{
		{"hq old check", "hqdefault.jpg", "", ago(month), recent, 480, true, true},
		{"sd old check", "sddefault.jpg", "", ago(month), recent, 640, true, true},
		{"stepped-down maxres", "maxresdefault.jpg", "", ago(month), recent, 480, true, true},
		{"hq checked this month", "hqdefault.jpg", "", ago(day), recent, 480, true, false},
		{"already maxres", "maxresdefault.jpg", "", ago(month), recent, 1280, true, false},
		{"not measured", "hqdefault.jpg", "", ago(month), recent, 0, true, false},
		{"custom file", "custom.jpg", "", ago(month), recent, 480, true, false},
		{"rejected check", "hqdefault.jpg", "media_invalid_image", ago(month), recent, 480, true, false},
		{"unlinked", "hqdefault.jpg", "", ago(month), recent, 480, false, false},
		// The spacing grows with the file's age at its last check: a file
		// cached 300 days before its check waits 300 days for the next.
		{"old file checked lately", "hqdefault.jpg", "", ago(100 * day), ago(400 * day), 480, true, false},
		{"old file long unchecked", "hqdefault.jpg", "", ago(300 * day), ago(400 * day), 480, true, true},
	}
	for i, c := range cases {
		u := "https://i.ytimg.com/vi/" + c.name + "/" + c.file
		owner := "old-video-" + string(rune('a'+i))
		testutil.Exec(t, p, `INSERT INTO videos (id,source,title,published_at,url,is_upcoming) VALUES (?,'youtube',?,?,?,0)`, owner, owner, ago(365*24*time.Hour), "https://www.youtube.com/watch?v="+owner)
		testutil.Exec(t, p, `INSERT INTO media_assets(id,source,source_url,status,last_error,last_checked_at,width,height,etag,created_at,updated_at) VALUES(?,'youtube',?,'ready',NULLIF(?,''),?,?,?,'"synthetic"',?,?)`, digest.SHA256Hex(u), u, c.lastError, c.checked, c.width, c.width*3/4, c.created, c.created)
		if c.linked {
			testutil.Exec(t, p, `INSERT INTO media_links(media_id,owner_type,owner_id,role,position,created_at,updated_at) VALUES(?,'video',?,'thumbnail',0,'2026-01-01T00:00:00.000Z','2026-01-01T00:00:00.000Z')`, digest.SHA256Hex(u), owner)
		}
	}
	pending, err := s.PendingMedia(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	selected := map[string]PendingMedia{}
	for _, item := range pending {
		selected[item.SourceURL] = item
	}
	for _, c := range cases {
		item, got := selected["https://i.ytimg.com/vi/"+c.name+"/"+c.file]
		if got != c.want {
			t.Fatalf("%s selected = %v, want %v", c.name, got, c.want)
		}
		if got && item.ETag != `"synthetic"` {
			t.Fatalf("%s is checked without its validator: %#v", c.name, item)
		}
	}
}
