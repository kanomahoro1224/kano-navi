package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"

	xsource "github.com/yexca/kano-navi/backend/internal/source/x"
)

const (
	archiveListed    = "1900000000000000801"
	archiveMisfiled  = "1900000000000000803"
	archiveReply     = "1900000000000000804"
	archiveThread    = "1900000000000000805"
	archiveForeign   = "1900000000000000806"
	archiveOperator  = "1900000000000000807"
	archiveNew       = "1900000000000000808"
	archiveOwnAcct   = "kano_2525"
	archiveCaptureAt = "2026-11-18T00:00:00Z"
)

func archiveStore(t *testing.T) *Store {
	t.Helper()
	s, err := OpenStandalone(filepath.Join(t.TempDir(), "database", "kano.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func archiveExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

// seedImported stores a post as an earlier third-party import wrote it.
func seedImported(t *testing.T, db *sql.DB, id, account, text string) {
	t.Helper()
	archiveExec(t, db, `INSERT INTO posts(id,source,account_handle,type,text,published_at,url,raw_json)
		VALUES(?,'x',?,'daily',?,'2020-01-01T00:00:00Z',?,'{"import":{"origin":"https://third-party.example.invalid"}}')`,
		id, account, text, "https://x.com/"+account+"/status/"+id)
}

// postState reads a post's account, wording, whether the public pages leave
// it out, and its import record.
func postState(t *testing.T, db *sql.DB, id string) (account, text string, hidden bool, reconcile string) {
	t.Helper()
	if err := db.QueryRow(`SELECT account_handle, text, NOT (`+PostVisibleSQL("p")+`), COALESCE(json_extract(raw_json,'$.import.reconcile'),'') FROM posts p WHERE id=?`, id).
		Scan(&account, &text, &hidden, &reconcile); err != nil {
		t.Fatalf("%s: %v", id, err)
	}
	return
}

// upstreamState reads a post's operator hide, upstream kind and
// deleted-upstream time, each "" when empty.
func upstreamState(t *testing.T, db *sql.DB, id string) (hiddenAt, kind, deletedAt string) {
	t.Helper()
	if err := db.QueryRow(`SELECT COALESCE(hidden_at,''), COALESCE(upstream_kind,''), COALESCE(upstream_deleted_at,'') FROM posts WHERE id=?`, id).
		Scan(&hiddenAt, &kind, &deletedAt); err != nil {
		t.Fatalf("%s: %v", id, err)
	}
	return
}

// A review records what each unlisted post is: own posts and thread replies
// show again, replies and other authors' statuses stay off as their kind,
// a gone status is deleted upstream at the review's time, an answer clears
// only a deleted-upstream mark older than itself, and the operator's hides
// are left alone, one at the import record's own time included.
func TestApplyXReconcileRecordsWhatEachUnlistedPostIs(t *testing.T) {
	s := archiveStore(t)
	db := s.DB()
	ctx := context.Background()
	ids := []string{archiveListed, archiveThread, archiveReply, archiveForeign, archiveOperator, archiveMisfiled}
	for _, id := range ids {
		seedImported(t, db, id, archiveOwnAcct, "wording")
	}
	// The earlier import marked them unlisted with its record.
	archiveExec(t, db, `UPDATE posts SET upstream_kind=?, raw_json=json_set(raw_json,'$.import.reconcile',json(?))`,
		XKindUnlisted, `{"decision":"`+XReconcileHidden+`","reason":"unlisted","at":"2026-11-15T00:00:00.000Z"}`)
	candidates, err := s.XReconcileCandidates(ctx)
	if err != nil || len(candidates) != len(ids) {
		t.Fatalf("candidates=%v err=%v", candidates, err)
	}
	// The operator hid two after the import, one at the record's own time.
	archiveExec(t, db, `UPDATE posts SET hidden_at='2026-12-01T00:00:00.000Z' WHERE id=?`, archiveOperator)
	archiveExec(t, db, `UPDATE posts SET hidden_at=json_extract(raw_json,'$.import.reconcile.at') WHERE id=?`, archiveReply)
	var recordAt string
	if err = db.QueryRow(`SELECT hidden_at FROM posts WHERE id=?`, archiveReply).Scan(&recordAt); err != nil || recordAt == "" {
		t.Fatalf("record at=%q err=%v", recordAt, err)
	}
	// Synchronization found one gone before the review read it, and another
	// after.
	archiveExec(t, db, `UPDATE posts SET upstream_deleted_at='2026-11-17T00:00:00.000Z' WHERE id=?`, archiveThread)
	archiveExec(t, db, `UPDATE posts SET upstream_deleted_at='2026-11-19T00:00:00.000Z' WHERE id=?`, archiveForeign)

	review := func(id, outcome string) XReconcileOutcome {
		return XReconcileOutcome{ID: id, Account: archiveOwnAcct, Outcome: outcome, CheckedAt: archiveCaptureAt}
	}
	applied, err := s.ApplyXReconcile(ctx, []XReconcileOutcome{
		review(archiveListed, xsource.StatusTopLevel),
		review(archiveThread, xsource.StatusSelfReply),
		review(archiveReply, xsource.StatusReply),
		review(archiveForeign, xsource.StatusForeign),
		review(archiveOperator, xsource.StatusTopLevel),
		review(archiveMisfiled, xsource.StatusGone),
		review(archiveNew, xsource.StatusTopLevel),
		{ID: archiveReply, Account: "someone_synthetic", Outcome: xsource.StatusTopLevel},
		review(archiveReply, "unexpected"),
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	if applied.Shown != 3 || applied.Kept != 3 || applied.Unknown != 3 {
		t.Fatalf("applied %+v", applied)
	}
	// A gone post shows while the operator shows the posts X no longer has.
	archiveExec(t, db, `INSERT INTO app_settings(key,value,updated_at) VALUES(?,'1','2026-12-01T00:00:00.000Z')`, PostsShowDeletedSetting)
	for id, shown := range map[string]bool{archiveListed: true, archiveThread: true, archiveReply: false, archiveForeign: false, archiveOperator: false, archiveMisfiled: true} {
		if _, _, hidden, raw := postState(t, db, id); hidden == shown || !json.Valid([]byte(raw)) {
			t.Fatalf("%s: hidden=%v reconcile=%s", id, hidden, raw)
		}
	}
	for id, want := range map[string][3]string{
		archiveListed:   {"", xsource.StatusTopLevel, ""},
		archiveThread:   {"", xsource.StatusSelfReply, ""},
		archiveReply:    {recordAt, xsource.StatusReply, ""},
		archiveForeign:  {"", xsource.StatusForeign, "2026-11-19T00:00:00.000Z"},
		archiveOperator: {"2026-12-01T00:00:00.000Z", xsource.StatusTopLevel, ""},
		archiveMisfiled: {"", XKindUnlisted, archiveCaptureAt},
	} {
		if hiddenAt, kind, deletedAt := upstreamState(t, db, id); [3]string{hiddenAt, kind, deletedAt} != want {
			t.Fatalf("%s: hidden_at=%q kind=%q deleted=%q", id, hiddenAt, kind, deletedAt)
		}
	}
	if left, _ := s.XReconcileCandidates(ctx); len(left) != 0 {
		t.Fatalf("reviewed posts still wait: %v", left)
	}
}
