package sqlite

import (
	"context"
	"database/sql"
	"testing"

	ytsource "github.com/yexca/kano-navi/backend/internal/source/youtube"
	"github.com/yexca/kano-navi/backend/internal/testutil"
)

func TestYoutubeWritesPreserveLocksTombstonesAndCursorOnRollback(t *testing.T) {
	p := testutil.NewSnapshot(t)
	s, err := OpenWorkflowCore(p, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	channel := "UCAAAAAAAAAAAAAAAAAAAAAA"
	result := ytsource.Result{Videos: []ytsource.Video{{ID: "AAAAAAAAAAA", Title: "reservation", PublishedAt: "2026-01-01T00:00:00Z", ScheduledAt: "2026-01-02T17:00:00Z", URL: "https://www.youtube.com/watch?v=AAAAAAAAAAA", ThumbnailURL: "https://i.ytimg.com/vi/AAAAAAAAAAA/hqdefault.jpg", Kind: "UPCOMING LIVE", IsUpcoming: true}}, NextCursor: "AAAAAAAAAAA", NextCursorTime: "2026-01-01T00:00:00Z", Queue: []string{"AAAAAAAAAAA"}}
	if err = s.WriteYoutubeRecent(ctx, channel, result); err != nil {
		t.Fatal(err)
	}
	testutil.Exec(t, p, `UPDATE events SET title='manual',time_precision='unknown',manual_locked=1,provenance='manual',deleted_at='2026-01-01T01:00:00Z',cancellation_status='manual_confirmed',cancellation_reason='operator' WHERE id='youtube-AAAAAAAAAAA'`)
	result.Videos[0].Title = "changed automatically"
	result.Videos[0].ScheduledAt = "2026-01-04T00:00:00Z"
	if err = s.WriteYoutubeRecent(ctx, channel, result); err != nil {
		t.Fatal(err)
	}
	db, _ := sql.Open("sqlite", p)
	defer db.Close()
	var title, date, deleted, cancel string
	var precision string
	if err = db.QueryRow(`SELECT title,starts_on,deleted_at,cancellation_status,time_precision FROM events`).Scan(&title, &date, &deleted, &cancel, &precision); err != nil {
		t.Fatal(err)
	}
	if title != "manual" || date != "2026-01-03" || deleted == "" || cancel != "manual_confirmed" || precision != "unknown" {
		t.Fatalf("manual fields changed %s %s %s %s %s", title, date, deleted, cancel, precision)
	}
	var links, evidence int
	_ = db.QueryRow(`SELECT COUNT(*) FROM media_links`).Scan(&links)
	_ = db.QueryRow(`SELECT COUNT(*) FROM event_sources`).Scan(&evidence)
	if links != 1 || evidence != 1 {
		t.Fatalf("duplicate identities links=%d evidence=%d", links, evidence)
	}
	feed := result
	feed.Videos = append([]ytsource.Video{}, result.Videos...)
	feed.Videos[0].FeedOnly = true
	feed.Videos[0].Title = "RSS cannot replace checked details"
	feed.Videos[0].IsUpcoming = false
	if err = s.WriteYoutubeRecent(ctx, channel, feed); err != nil {
		t.Fatal(err)
	}
	var retainedTitle string
	_ = db.QueryRow(`SELECT title FROM videos`).Scan(&retainedTitle)
	if retainedTitle != "changed automatically" {
		t.Fatal("RSS replaced existing checked snapshot")
	}
	revision, _ := s.GetDashboardRevision(ctx)
	testutil.Exec(t, p, `CREATE TRIGGER reject_sync BEFORE UPDATE ON sync_state BEGIN SELECT RAISE(ABORT,'fixture'); END`)
	result.Videos[0].Title = "must roll back"
	result.NextCursor = "BBBBBBBBBBB"
	result.NextCursorTime = "2026-01-05T00:00:00Z"
	if err = s.WriteYoutubeRecent(ctx, channel, result); err == nil {
		t.Fatal("expected transaction rollback")
	}
	var video, cursor string
	_ = db.QueryRow(`SELECT title FROM videos`).Scan(&video)
	_ = db.QueryRow(`SELECT cursor_id FROM sync_state WHERE source='youtube'`).Scan(&cursor)
	if video == "must roll back" || cursor != "AAAAAAAAAAA" {
		t.Fatalf("partial write title=%s cursor=%s", video, cursor)
	}
	after, _ := s.GetDashboardRevision(ctx)
	if after != revision {
		t.Fatal("rolled back revision changed")
	}
}

func TestYoutubeSyncRepairsUnknownEventTimePrecision(t *testing.T) {
	p := testutil.NewSnapshot(t)
	s, err := OpenWorkflowCore(p, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	const channel = "UCAAAAAAAAAAAAAAAAAAAAAA"
	video := ytsource.Video{
		ID: "AAAAAAAAAAA", Title: "reservation", PublishedAt: "2026-01-01T00:00:00Z",
		ScheduledAt: "2026-01-02T17:00:00Z", URL: "https://www.youtube.com/watch?v=AAAAAAAAAAA",
		Kind: "UPCOMING LIVE", IsUpcoming: true,
	}
	result := ytsource.Result{Videos: []ytsource.Video{video}, NextCursor: video.ID, NextCursorTime: video.PublishedAt}
	if err = s.WriteYoutubeRecent(ctx, channel, result); err != nil {
		t.Fatal(err)
	}
	testutil.Exec(t, p, `UPDATE events SET time_precision='unknown' WHERE id='youtube-AAAAAAAAAAA'`)
	if err = s.WriteYoutubeRecent(ctx, channel, result); err != nil {
		t.Fatal(err)
	}
	var precision string
	if err = s.DB().QueryRow(`SELECT time_precision FROM events WHERE id='youtube-AAAAAAAAAAA'`).Scan(&precision); err != nil {
		t.Fatal(err)
	}
	if precision != "exact" {
		t.Fatalf("time precision=%q, want exact", precision)
	}
}

func TestYoutubeFeedFormatSurvivesWatchReadsAndLeavesOthersUnknown(t *testing.T) {
	p := testutil.NewSnapshot(t)
	s, err := OpenWorkflowCore(p, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	channel := "UCAAAAAAAAAAAAAAAAAAAAAA"
	// BBBBBBBBBBB is stored before the feed names its format; CCCCCCCCCCC is
	// an older row the feed no longer lists, short enough to look like a Short.
	testutil.Exec(t, p, `INSERT INTO videos(id,source,title,published_at,url,kind) VALUES('BBBBBBBBBBB','youtube','stored','2026-01-01T00:00:00Z','https://www.youtube.com/watch?v=BBBBBBBBBBB','VIDEO');
		INSERT INTO videos(id,source,title,published_at,url,kind,duration_seconds) VALUES('CCCCCCCCCCC','youtube','older','2025-12-01T00:00:00Z','https://www.youtube.com/watch?v=CCCCCCCCCCC','VIDEO',30)`)
	short := ytsource.Video{ID: "AAAAAAAAAAA", Title: "new short", PublishedAt: "2026-01-02T00:00:00Z", URL: "https://www.youtube.com/watch?v=AAAAAAAAAAA", ThumbnailURL: "https://i.ytimg.com/vi/AAAAAAAAAAA/hqdefault.jpg", Kind: "VIDEO", FeedOnly: true}
	verdicts := map[string]bool{"AAAAAAAAAAA": true, "BBBBBBBBBBB": false, "ZZZZZZZZZZZ": true}
	result := ytsource.Result{Videos: []ytsource.Video{short}, Shorts: verdicts, NextCursor: "AAAAAAAAAAA", NextCursorTime: "2026-01-02T00:00:00Z"}
	formats := func() string {
		t.Helper()
		var out string
		if err := s.DB().QueryRow(`SELECT group_concat(id||'='||COALESCE(is_short,'unknown'),',') FROM (SELECT id,is_short FROM videos ORDER BY id)`).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	revision, _ := s.GetDashboardRevision(ctx)
	if err = s.WriteYoutubeRecent(ctx, channel, result); err != nil {
		t.Fatal(err)
	}
	// A verdict for a video the snapshot does not hold creates no row.
	if got := formats(); got != "AAAAAAAAAAA=1,BBBBBBBBBBB=0,CCCCCCCCCCC=unknown" {
		t.Fatalf("formats=%s", got)
	}
	if after, _ := s.GetDashboardRevision(ctx); after == revision {
		t.Fatal("a new format did not advance the revision")
	}
	// A watch-page read names no format and keeps the feed's.
	checked := short
	checked.FeedOnly, checked.Title, checked.DurationSeconds = false, "checked short", 31
	if err = s.WriteYoutubeRecent(ctx, channel, ytsource.Result{Videos: []ytsource.Video{checked}, NextCursor: "AAAAAAAAAAA", NextCursorTime: "2026-01-02T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	if got := formats(); got != "AAAAAAAAAAA=1,BBBBBBBBBBB=0,CCCCCCCCCCC=unknown" {
		t.Fatalf("formats after watch read=%s", got)
	}
	// The same verdicts again change nothing the board shows.
	revision, _ = s.GetDashboardRevision(ctx)
	if err = s.WriteYoutubeRecent(ctx, channel, ytsource.Result{Shorts: verdicts, NextCursor: "AAAAAAAAAAA", NextCursorTime: "2026-01-02T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	if after, _ := s.GetDashboardRevision(ctx); after != revision {
		t.Fatal("unchanged formats advanced the revision")
	}
}

func TestYoutubePremiereIsAReleaseThatKeepsItsReportedEnd(t *testing.T) {
	p := testutil.NewSnapshot(t)
	s, err := OpenWorkflowCore(p, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	premiere := ytsource.Video{ID: "EEEEEEEEEEE", Title: "premiere", PublishedAt: "2026-01-02T03:00:00Z", ScheduledAt: "2026-01-02T09:00:09Z", EndedAt: "2026-01-02T09:06:55Z", URL: "https://www.youtube.com/watch?v=EEEEEEEEEEE", Kind: "MUSIC", Premiere: true}
	live := ytsource.Video{ID: "DDDDDDDDDDD", Title: "waiting room", PublishedAt: "2026-01-02T17:00:00Z", ScheduledAt: "2026-01-03T12:00:00Z", URL: "https://www.youtube.com/watch?v=DDDDDDDDDDD", Kind: "UPCOMING LIVE", IsUpcoming: true}
	write := func(videos ...ytsource.Video) {
		t.Helper()
		if err := s.WriteYoutubeRecent(ctx, "UCAAAAAAAAAAAAAAAAAAAAAA", ytsource.Result{Videos: videos, NextCursor: "DDDDDDDDDDD", NextCursorTime: "2026-01-02T17:00:00Z"}); err != nil {
			t.Fatal(err)
		}
	}
	write(premiere, live)
	// A later check that cannot read the end keeps the one already reported.
	premiere.EndedAt = ""
	write(premiere)
	db, _ := sql.Open("sqlite", p)
	defer db.Close()
	for id, want := range map[string][2]string{"youtube-EEEEEEEEEEE": {"release", "2026-01-02T09:06:55Z"}, "youtube-DDDDDDDDDDD": {"stream", ""}} {
		var eventType string
		var endsAt sql.NullString
		if err = db.QueryRow(`SELECT event_type,ends_at FROM events WHERE id=?`, id).Scan(&eventType, &endsAt); err != nil {
			t.Fatal(err)
		}
		if eventType != want[0] || endsAt.String != want[1] {
			t.Fatalf("%s type=%s ends=%v", id, eventType, endsAt)
		}
	}
}

func TestPendingMediaPrefersNewestOwnerOverSameSyncTie(t *testing.T) {
	p := testutil.NewSnapshot(t)
	s, err := OpenWorkflowCore(p, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	// One sync registers every thumbnail with the same created_at, oldest first.
	ids := []string{"AAAAAAAAAAA", "BBBBBBBBBBB", "CCCCCCCCCCC", "DDDDDDDDDDD", "EEEEEEEEEEE"}
	result := ytsource.Result{NextCursor: ids[len(ids)-1], NextCursorTime: "2026-01-05T00:00:00Z"}
	thumbs := map[string]string{}
	for i, id := range ids {
		thumb := "https://i.ytimg.com/vi/" + id + "/hqdefault.jpg"
		media, _, err := mediaIdentity(thumb)
		if err != nil {
			t.Fatal(err)
		}
		thumbs[id] = media
		result.Videos = append(result.Videos, ytsource.Video{ID: id, Title: "video " + id, PublishedAt: "2026-01-0" + string(rune('1'+i)) + "T00:00:00Z", URL: "https://www.youtube.com/watch?v=" + id, ThumbnailURL: thumb, Kind: "VIDEO"})
	}
	if err = s.WriteYoutubeRecent(ctx, "UCAAAAAAAAAAAAAAAAAAAAAA", result); err != nil {
		t.Fatal(err)
	}
	pending, err := s.PendingMedia(ctx, 2)
	if err != nil || len(pending) != 2 || pending[0].ID != thumbs["EEEEEEEEEEE"] || pending[1].ID != thumbs["DDDDDDDDDDD"] {
		t.Fatalf("newest thumbnails not first pending=%#v err=%v", pending, err)
	}
	// A previously checked asset stays behind never-checked ones even when its
	// owner is the newest video.
	testutil.Exec(t, p, `UPDATE media_assets SET last_checked_at='2026-01-06T00:00:00Z' WHERE id=?`, thumbs["EEEEEEEEEEE"])
	pending, err = s.PendingMedia(ctx, len(ids))
	if err != nil || len(pending) != len(ids) {
		t.Fatalf("pending=%#v err=%v", pending, err)
	}
	for i, id := range []string{"DDDDDDDDDDD", "CCCCCCCCCCC", "BBBBBBBBBBB", "AAAAAAAAAAA", "EEEEEEEEEEE"} {
		if pending[i].ID != thumbs[id] {
			t.Fatalf("position %d is %s, want thumbnail of %s", i, pending[i].ID, id)
		}
	}
}

func TestYoutubePremiereVerdictSurvivesChecksThatCannotTell(t *testing.T) {
	p := testutil.NewSnapshot(t)
	s, err := OpenWorkflowCore(p, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	const channel = "UCAAAAAAAAAAAAAAAAAAAAAA"
	// A premiere whose title reads as a stream.
	premiere := ytsource.Video{ID: "EEEEEEEEEEE", Title: "初配信 premiere", PublishedAt: "2026-01-02T03:00:00Z", ScheduledAt: "2026-01-02T09:00:09Z", URL: "https://www.youtube.com/watch?v=EEEEEEEEEEE", Kind: "LIVE ARCHIVE", Premiere: true, PremiereKnown: true}
	check := func(v ytsource.Video, wantType, wantFlag string) {
		t.Helper()
		if err := s.WriteYoutubeRecent(ctx, channel, ytsource.Result{Videos: []ytsource.Video{v}}); err != nil {
			t.Fatal(err)
		}
		var eventType, flag string
		if err := s.DB().QueryRow(`SELECT e.event_type,COALESCE(v.is_premiere,'unknown') FROM events e JOIN videos v ON v.id=e.source_item_id WHERE e.id='youtube-EEEEEEEEEEE'`).Scan(&eventType, &flag); err != nil {
			t.Fatal(err)
		}
		if eventType != wantType || flag != wantFlag {
			t.Fatalf("type=%s premiere=%s, want %s %s", eventType, flag, wantType, wantFlag)
		}
	}
	check(premiere, "release", "1")
	// A check that cannot tell keeps the event a release.
	unknown := premiere
	unknown.Premiere, unknown.PremiereKnown = false, false
	check(unknown, "release", "1")
	state, err := s.YoutubeRecentState(ctx, channel)
	if v := state.Videos["EEEEEEEEEEE"]; err != nil || !v.Premiere || !v.PremiereKnown {
		t.Fatalf("state=%#v err=%v", v, err)
	}
	// A check that can tell replaces the verdict.
	stream := premiere
	stream.Premiere = false
	check(stream, "stream", "0")
}

func TestYoutubeUnclassifiedAnswerKeepsTheStoredKindAndEvent(t *testing.T) {
	p := testutil.NewSnapshot(t)
	s, err := OpenWorkflowCore(p, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	const channel = "UCAAAAAAAAAAAAAAAAAAAAAA"
	// A premiere stored before any check could tell, with the release event
	// an X notice gave it and an open refresh request.
	testutil.Exec(t, p, `INSERT INTO videos(id,source,title,published_at,url,thumbnail_url,kind,is_upcoming,refresh_requested_at,raw_json) VALUES('EEEEEEEEEEE','youtube','??? - cover.','2026-01-02T03:20:58Z','https://www.youtube.com/watch?v=EEEEEEEEEEE','https://i2.ytimg.com/vi/EEEEEEEEEEE/hqdefault.jpg','MUSIC',0,'2026-01-03T00:00:00Z','{}')`)
	testutil.Exec(t, p, `INSERT INTO events(id,source,source_item_id,source_key,title,detail,starts_on,timezone,time_precision,status,event_type,url,is_upcoming,provenance,manual_locked,created_at,updated_at,raw_json) VALUES('youtube-EEEEEEEEEEE','youtube','EEEEEEEEEEE','reservation','??? - cover.','A cover video was posted.','2026-01-02','Asia/Tokyo','unknown','released','release','https://www.youtube.com/watch?v=EEEEEEEEEEE',1,'automatic',0,'2026-01-02T04:00:00Z','2026-01-02T04:00:00Z','{}')`)
	answer := ytsource.Video{ID: "EEEEEEEEEEE", Title: "Kanade - cover.", PublishedAt: "2026-01-02T03:20:58Z", ScheduledAt: "2026-01-02T09:00:09Z", EndedAt: "2026-01-02T09:06:55Z", URL: "https://www.youtube.com/watch?v=EEEEEEEEEEE", ThumbnailURL: "https://i.ytimg.com/vi/EEEEEEEEEEE/maxresdefault.jpg", Kind: "MUSIC", LiveStatus: ytsource.LiveStatusEnded, DurationSeconds: 289, Unclassified: true}
	// A stream with no event yet gets none from an unclassified answer.
	orphan := ytsource.Video{ID: "OOOOOOOOOOO", Title: "finished", ScheduledAt: "2026-01-02T10:00:00Z", EndedAt: "2026-01-02T12:00:00Z", URL: "https://www.youtube.com/watch?v=OOOOOOOOOOO", Kind: "LIVE ARCHIVE", LiveStatus: ytsource.LiveStatusEnded, Unclassified: true}
	if err = s.WriteYoutubeRecent(ctx, channel, ytsource.Result{Videos: []ytsource.Video{answer, orphan}}); err != nil {
		t.Fatal(err)
	}
	var title, kind, scheduled, premiere, checked, refresh string
	var duration int
	if err = s.DB().QueryRow(`SELECT title,kind,scheduled_at,COALESCE(is_premiere,'unknown'),COALESCE(live_checked_at,''),COALESCE(refresh_requested_at,''),duration_seconds FROM videos WHERE id='EEEEEEEEEEE'`).Scan(&title, &kind, &scheduled, &premiere, &checked, &refresh, &duration); err != nil {
		t.Fatal(err)
	}
	if title != "Kanade - cover." || kind != "MUSIC" || scheduled != "2026-01-02T09:00:09Z" || premiere != "unknown" || checked == "" || refresh != "" || duration != 289 {
		t.Fatalf("video title=%s kind=%s scheduled=%s premiere=%s checked=%q refresh=%q duration=%d", title, kind, scheduled, premiere, checked, refresh, duration)
	}
	var eventTitle, detail, eventType, endsAt string
	if err = s.DB().QueryRow(`SELECT title,detail,event_type,COALESCE(ends_at,'') FROM events WHERE id='youtube-EEEEEEEEEEE'`).Scan(&eventTitle, &detail, &eventType, &endsAt); err != nil {
		t.Fatal(err)
	}
	if eventTitle != "Kanade - cover." || detail != "A cover video was posted." || eventType != "release" || endsAt != "2026-01-02T09:06:55Z" {
		t.Fatalf("event title=%s detail=%s type=%s ends=%s", eventTitle, detail, eventType, endsAt)
	}
	var orphans int
	if err = s.DB().QueryRow(`SELECT COUNT(*) FROM events WHERE source_item_id='OOOOOOOOOOO'`).Scan(&orphans); err != nil || orphans != 0 {
		t.Fatalf("orphan events=%d err=%v", orphans, err)
	}
}

// A detail answer that cannot tell the form never turns a stored stream or
// premiere back into unknown, even for a video the recent state did not load.
func TestUnknownFormKeepsTheStoredStreamOrPremiere(t *testing.T) {
	p := testutil.NewSnapshot(t)
	s, err := OpenWorkflowCore(p, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, row := range [][2]string{{"SSSSSSSSSSS", "stream"}, {"PPPPPPPPPPP", "premiere"}, {"UUUUUUUUUUU", "unknown"}} {
		testutil.Exec(t, p, `INSERT INTO videos(id,source,title,scheduled_at,url,kind,is_upcoming,raw_json) VALUES(?,'youtube','synthetic','2026-01-02T09:00:00Z',?,?,0,'{}')`,
			row[0], "https://www.youtube.com/watch?v="+row[0], row[1])
	}
	answers := []ytsource.Video{}
	for _, id := range []string{"SSSSSSSSSSS", "PPPPPPPPPPP", "UUUUUUUUUUU"} {
		answers = append(answers, ytsource.Video{ID: id, Title: "synthetic", ScheduledAt: "2026-01-02T09:00:00Z", URL: "https://www.youtube.com/watch?v=" + id, Kind: ytsource.KindUnknown, LiveStatus: ytsource.LiveStatusEnded, Unclassified: true})
	}
	if err = s.WriteYoutubeRecent(context.Background(), "UCAAAAAAAAAAAAAAAAAAAAAA", ytsource.Result{Videos: answers}); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"SSSSSSSSSSS": "stream", "PPPPPPPPPPP": "premiere", "UUUUUUUUUUU": "unknown"} {
		var kind string
		if err = s.DB().QueryRow(`SELECT kind FROM videos WHERE id=?`, id).Scan(&kind); err != nil {
			t.Fatal(err)
		}
		if kind != want {
			t.Errorf("%s kind=%s, want %s", id, kind, want)
		}
	}
}

// A creator's rename asks again about a title judgement that found no
// content; a content label the title gave, or an operator's title, stays.
func TestRenamedTitleIsJudgedAgain(t *testing.T) {
	p := testutil.NewSnapshot(t)
	s, err := OpenWorkflowCore(p, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const start = "2026-01-02T09:00:00Z"
	rows := []struct{ id, tag, eventTag, manualTitle string }{
		{"NOLABEL0001", "", "", ""},
		{"FORMLABEL01", "", "live", ""},
		{"CONTENT0001", "game", "game", ""},
		{"OPERATOR001", "", "", "operator title"},
	}
	for _, row := range rows {
		testutil.Exec(t, p, `INSERT INTO videos(id,source,title,scheduled_at,url,kind,is_upcoming,manual_title,tag,tag_source,tag_attempted_at,raw_json) VALUES(?,'youtube','placeholder',?,?,'stream',0,NULLIF(?,''),NULLIF(?,''),'title',?,'{}')`,
			row.id, start, "https://www.youtube.com/watch?v="+row.id, row.manualTitle, row.tag, start)
		testutil.Exec(t, p, `INSERT INTO events(id,source,source_item_id,source_key,title,detail,starts_on,starts_at,timezone,time_precision,status,event_type,url,is_upcoming,provenance,manual_locked,tag,tag_source,tag_attempted_at,created_at,updated_at,raw_json) VALUES(?,'youtube',?,'reservation','placeholder','YouTube Live','2026-01-02',?,'Asia/Tokyo','exact','ended','stream',?,0,'automatic',0,NULLIF(?,''),'title',?,?,?,'{}')`,
			"youtube-"+row.id, row.id, start, "https://www.youtube.com/watch?v="+row.id, row.eventTag, start, start, start)
	}
	answers := []ytsource.Video{}
	for _, row := range rows {
		answers = append(answers, ytsource.Video{ID: row.id, Title: "renamed", ScheduledAt: start, URL: "https://www.youtube.com/watch?v=" + row.id, Kind: ytsource.KindStream, LiveStatus: ytsource.LiveStatusEnded, PremiereKnown: true})
	}
	if err = s.WriteYoutubeRecent(context.Background(), "UCAAAAAAAAAAAAAAAAAAAAAA", ytsource.Result{Videos: answers}); err != nil {
		t.Fatal(err)
	}
	state := func(table, id string) string {
		var got string
		if err := s.DB().QueryRow(`SELECT COALESCE(tag,'')||'|'||COALESCE(tag_source,'')||'|'||CASE WHEN tag_attempted_at IS NULL THEN '' ELSE 'attempted' END FROM `+table+` WHERE id=?`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	for id, want := range map[string][2]string{
		"NOLABEL0001": {"||", "||"},
		"FORMLABEL01": {"||", "||"},
		"CONTENT0001": {"game|title|attempted", "game|title|attempted"},
		"OPERATOR001": {"|title|attempted", "||"},
	} {
		if got := state("videos", id); got != want[0] {
			t.Errorf("video %s state=%q, want %q", id, got, want[0])
		}
		if got := state("events", "youtube-"+id); got != want[1] {
			t.Errorf("event %s state=%q, want %q", id, got, want[1])
		}
	}
}

func TestYoutubeWritesKeepWhoCanWatch(t *testing.T) {
	s, _ := openLiveStore(t)
	ctx := context.Background()
	write := func(result ytsource.Result) {
		t.Helper()
		result.NextCursor, result.NextCursorTime = "AAAAAAAAAAA", "2026-01-01T00:00:00Z"
		if err := s.WriteYoutubeRecent(ctx, liveChannel, result); err != nil {
			t.Fatal(err)
		}
	}
	upload := liveVideo("AAAAAAAAAAA", "", false)
	upload.Availability = ytsource.AvailabilityPublic
	members := liveVideo("BBBBBBBBBBB", "2026-01-03T10:00:00Z", false)
	members.Availability = ytsource.AvailabilityMembers
	write(ytsource.Result{Videos: []ytsource.Video{upload, members}})
	availability := func(id string) string {
		t.Helper()
		return liveText(t, s, `SELECT availability FROM videos WHERE id=?`, id)
	}
	if availability("AAAAAAAAAAA") != "public" || availability("BBBBBBBBBBB") != "members" {
		t.Fatalf("written=%s,%s", availability("AAAAAAAAAAA"), availability("BBBBBBBBBBB"))
	}
	// A members-only video is a members entry whatever its title says.
	if got := liveText(t, s, `SELECT event_type FROM events WHERE id='youtube-BBBBBBBBBBB'`); got != "member" {
		t.Fatalf("event type=%s", got)
	}
	// A check that cannot tell keeps the stored value; a failed page that
	// told changes only that.
	upload.Availability = ""
	write(ytsource.Result{Videos: []ytsource.Video{upload}})
	if availability("AAAAAAAAAAA") != "public" {
		t.Fatalf("unknown replaced=%s", availability("AAAAAAAAAAA"))
	}
	revision := liveText(t, s, `SELECT value FROM app_settings WHERE key='dashboard_revision'`)
	write(ytsource.Result{Availability: map[string]string{"AAAAAAAAAAA": ytsource.AvailabilityPrivate, "ZZZZZZZZZZZ": ytsource.AvailabilityRemoved}})
	if availability("AAAAAAAAAAA") != "private" || liveText(t, s, `SELECT title FROM videos WHERE id='AAAAAAAAAAA'`) != upload.Title {
		t.Fatalf("failed page=%s", availability("AAAAAAAAAAA"))
	}
	if liveText(t, s, `SELECT COUNT(*) FROM videos WHERE id='ZZZZZZZZZZZ'`) != "0" {
		t.Fatal("a verdict added a video")
	}
	if liveText(t, s, `SELECT value FROM app_settings WHERE key='dashboard_revision'`) == revision {
		t.Fatal("a public change kept the revision")
	}
}

// A Data API answer cannot tell a members-only video from a public one, so
// its public or unlisted keeps a stored members verdict and the members entry,
// even for a video the run did not load; a watch page that says public
// replaces it.
func TestDataAPIAnswerKeepsAStoredMembersVerdict(t *testing.T) {
	s, _ := openLiveStore(t)
	ctx := context.Background()
	write := func(v ytsource.Video) {
		t.Helper()
		result := ytsource.Result{Videos: []ytsource.Video{v}, NextCursor: v.ID, NextCursorTime: "2026-01-01T00:00:00Z"}
		if err := s.WriteYoutubeRecent(ctx, liveChannel, result); err != nil {
			t.Fatal(err)
		}
	}
	members := liveVideo("BBBBBBBBBBB", "2026-01-03T10:00:00Z", false)
	members.Availability = ytsource.AvailabilityMembers
	write(members)
	verdict := func() (string, string) {
		t.Helper()
		return liveText(t, s, `SELECT availability FROM videos WHERE id='BBBBBBBBBBB'`), liveText(t, s, `SELECT event_type FROM events WHERE id='youtube-BBBBBBBBBBB'`)
	}
	for _, privacy := range []string{ytsource.AvailabilityPublic, ytsource.AvailabilityUnlisted} {
		answer := members
		answer.Availability, answer.MembersUnknown = privacy, true
		write(answer)
		if availability, event := verdict(); availability != "members" || event != "member" {
			t.Fatalf("%s answer=%s,%s", privacy, availability, event)
		}
	}
	page := members
	page.Availability = ytsource.AvailabilityPublic
	write(page)
	if availability, event := verdict(); availability != "public" || event != "stream" {
		t.Fatalf("watch page=%s,%s", availability, event)
	}
}

func TestReservationRestoresAnAutomaticallyRetiredEvent(t *testing.T) {
	p := testutil.NewSnapshot(t)
	s, err := OpenWorkflowCore(p, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	channel := "UCAAAAAAAAAAAAAAAAAAAAAA"
	result := ytsource.Result{Videos: []ytsource.Video{{ID: "AAAAAAAAAAA", Title: "reservation", PublishedAt: "2026-01-01T00:00:00Z", ScheduledAt: "2026-01-02T17:00:00Z", URL: "https://www.youtube.com/watch?v=AAAAAAAAAAA", ThumbnailURL: "https://i.ytimg.com/vi/AAAAAAAAAAA/hqdefault.jpg", Kind: "UPCOMING LIVE", IsUpcoming: true}}, NextCursor: "AAAAAAAAAAA", NextCursorTime: "2026-01-01T00:00:00Z", Queue: []string{"AAAAAAAAAAA"}}
	if err = s.WriteYoutubeRecent(ctx, channel, result); err != nil {
		t.Fatal(err)
	}
	// Re-extraction retired the event's X evidence and then the event, without
	// an operator: it stays unlocked.
	testutil.Exec(t, p, `INSERT INTO event_sources(event_id,source,source_item_id,source_key,url,raw_json,created_at,updated_at,deleted_at)
		VALUES('youtube-AAAAAAAAAAA','x','post-1','2026-01-03T02:00:synthetic','https://x.com/synthetic/status/1','{}','2026-01-01T00:00:00Z','2026-01-01T01:00:00Z','2026-01-01T01:00:00Z')`)
	testutil.Exec(t, p, `UPDATE events SET title='retired',deleted_at='2026-01-01T01:00:00Z' WHERE id='youtube-AAAAAAAAAAA'`)
	if err = s.WriteYoutubeRecent(ctx, channel, result); err != nil {
		t.Fatal(err)
	}
	db, _ := sql.Open("sqlite", p)
	defer db.Close()
	var title string
	var deleted sql.NullString
	if err = db.QueryRow(`SELECT title,deleted_at FROM events WHERE id='youtube-AAAAAAAAAAA'`).Scan(&title, &deleted); err != nil {
		t.Fatal(err)
	}
	if title != "reservation" || deleted.Valid {
		t.Fatalf("the reservation did not restore the retired event: %s deleted=%v", title, deleted)
	}
}

// An ended broadcast stays ended: later checks that call it upcoming or name
// no state move neither the video nor its event back.
func TestYoutubeEndedBroadcastStaysEnded(t *testing.T) {
	p := testutil.NewSnapshot(t)
	s, err := OpenWorkflowCore(p, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	ended := ytsource.Video{ID: "FFFFFFFFFFF", Title: "stream", PublishedAt: "2026-01-02T03:00:00Z", ScheduledAt: "2026-01-02T12:00:00Z", EndedAt: "2026-01-02T14:00:00Z", URL: "https://www.youtube.com/watch?v=FFFFFFFFFFF", Kind: "stream", LiveStatus: ytsource.LiveStatusEnded}
	write := func(v ytsource.Video) {
		t.Helper()
		if err := s.WriteYoutubeRecent(ctx, "UCAAAAAAAAAAAAAAAAAAAAAA", ytsource.Result{Videos: []ytsource.Video{v}, NextCursor: "FFFFFFFFFFF", NextCursorTime: "2026-01-02T03:00:00Z"}); err != nil {
			t.Fatal(err)
		}
	}
	write(ended)
	upcoming := ended
	upcoming.EndedAt, upcoming.LiveStatus, upcoming.IsUpcoming = "", ytsource.LiveStatusUpcoming, true
	unnamed := ended
	unnamed.EndedAt, unnamed.LiveStatus = "", ""
	db, _ := sql.Open("sqlite", p)
	defer db.Close()
	for _, later := range []ytsource.Video{upcoming, unnamed} {
		write(later)
		var liveStatus, eventStatus sql.NullString
		var videoUpcoming, eventUpcoming int
		if err = db.QueryRow(`SELECT v.live_status,v.is_upcoming,e.status,e.is_upcoming FROM videos v JOIN events e ON e.id='youtube-'||v.id WHERE v.id=?`, ended.ID).Scan(&liveStatus, &videoUpcoming, &eventStatus, &eventUpcoming); err != nil {
			t.Fatal(err)
		}
		if liveStatus.String != "ended" || videoUpcoming != 0 || eventStatus.String != "ended" || eventUpcoming != 0 {
			t.Fatalf("after %q: live=%v upcoming=%d event=%v upcoming=%d", later.LiveStatus, liveStatus, videoUpcoming, eventStatus, eventUpcoming)
		}
	}
}

// A reservation known only to its day is a date-only entry; the start a later
// check reports replaces it, and a later date-only answer leaves that start.
func TestYoutubeDateOnlyReservationKeepsNoTime(t *testing.T) {
	p := testutil.NewSnapshot(t)
	s, err := OpenWorkflowCore(p, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	dateOnly := ytsource.Video{ID: "GGGGGGGGGGG", Title: "waiting room", PublishedAt: "2026-11-01T03:00:00Z", ScheduledOn: "2026-11-05", URL: "https://www.youtube.com/watch?v=GGGGGGGGGGG", Kind: "unknown", IsUpcoming: true, LiveStatus: ytsource.LiveStatusUpcoming}
	timed := dateOnly
	timed.ScheduledOn, timed.ScheduledAt = "", "2026-11-05T12:00:00Z"
	read := func(label string, startsOn, startsAt, precision string) {
		t.Helper()
		var on, precisionGot string
		var at, scheduled sql.NullString
		if err := s.DB().QueryRow(`SELECT e.starts_on,e.starts_at,e.time_precision,v.scheduled_at FROM events e JOIN videos v ON v.id=e.source_item_id WHERE e.id='youtube-GGGGGGGGGGG'`).Scan(&on, &at, &precisionGot, &scheduled); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		if on != startsOn || at.String != startsAt || precisionGot != precision || scheduled.String != startsAt {
			t.Fatalf("%s: starts_on=%s starts_at=%v precision=%s scheduled_at=%v", label, on, at, precisionGot, scheduled)
		}
	}
	for _, step := range []struct {
		label                         string
		video                         ytsource.Video
		startsOn, startsAt, precision string
	}{
		{"date only", dateOnly, "2026-11-05", "", "unknown"},
		{"timed", timed, "2026-11-05", "2026-11-05T12:00:00Z", "exact"},
		{"date only again", dateOnly, "2026-11-05", "2026-11-05T12:00:00Z", "exact"},
	} {
		if err := s.WriteYoutubeRecent(ctx, "UCAAAAAAAAAAAAAAAAAAAAAA", ytsource.Result{Videos: []ytsource.Video{step.video}, NextCursor: step.video.ID, NextCursorTime: step.video.PublishedAt}); err != nil {
			t.Fatal(err)
		}
		read(step.label, step.startsOn, step.startsAt, step.precision)
	}
	// The date-only answer still carries everything else it reports.
	renamed := dateOnly
	renamed.Title = "renamed waiting room"
	if err := s.WriteYoutubeRecent(ctx, "UCAAAAAAAAAAAAAAAAAAAAAA", ytsource.Result{Videos: []ytsource.Video{renamed}, NextCursor: renamed.ID, NextCursorTime: renamed.PublishedAt}); err != nil {
		t.Fatal(err)
	}
	read("date only renamed", "2026-11-05", "2026-11-05T12:00:00Z", "exact")
	var title string
	if err := s.DB().QueryRow(`SELECT title FROM events WHERE id='youtube-GGGGGGGGGGG'`).Scan(&title); err != nil || title != renamed.Title {
		t.Fatalf("title=%q err=%v, want the date-only answer's title", title, err)
	}
}
