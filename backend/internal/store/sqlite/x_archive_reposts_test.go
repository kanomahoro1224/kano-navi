package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	xsource "github.com/yexca/kano-navi/backend/internal/source/x"
)

// Synthetic repost IDs whose Snowflake times fall on 2026-10-10, -11 and -12
// at 09:00 UTC.
const (
	selfRetweet    = "2108844986987446272"
	missingRetweet = "2109207374853046272"
	otherRetweet   = "2109569762718646272"
	missingStatus  = "1910000000000000999"
)

// An archive's self repost becomes the account's repost of its own post,
// dated by the repost's own ID; that ID's stored post is retired, and the
// reposts the board cannot show are counted, not written. A dry run writes
// nothing and a second import only finds the repost known.
func TestImportArchiveRepostsRecordsSelfReposts(t *testing.T) {
	s := openPostKindsStore(t)
	ctx := context.Background()
	if _, err := s.db.Exec(`INSERT INTO posts(id,source,account_handle,text,published_at,url,upstream_kind) VALUES(?,'x','kano','wording again','2026-10-01T03:00:00.000Z',?,'top_level')`,
		selfRetweet, "https://x.com/kano/status/"+selfRetweet); err != nil {
		t.Fatal(err)
	}
	reposts := []ArchiveRepost{
		{Account: "Kano", StatusID: kindTopLevel, Author: "kano", RetweetID: selfRetweet, Self: true},
		{Account: "kano", StatusID: missingStatus, RetweetID: missingRetweet, Self: true},
		{Account: "kano", StatusID: kindReposted, RetweetID: otherRetweet, Self: false},
		{Account: "other_synthetic", StatusID: kindTopLevel, RepostedAt: "2026-10-13T00:00:00Z", Self: true},
		{Account: "kano", StatusID: kindThread, Self: true},
		{Account: "bad handle", StatusID: kindTopLevel, Self: true},
	}
	wantSkipped := "map[external:1 invalid:1 other_account:1 status_missing:1 undated:1]"

	dry, err := s.ImportArchiveReposts(ctx, reposts, true)
	if err != nil {
		t.Fatal(err)
	}
	if dry.Added != 1 || dry.PostsRetired != 1 || fmt.Sprint(dry.Skipped) != wantSkipped {
		t.Fatalf("dry run %+v", dry)
	}
	var count int
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM x_reposts WHERE status_id=?`, kindTopLevel).Scan(&count); err != nil || count != 0 {
		t.Fatalf("dry run wrote %d reposts (%v)", count, err)
	}

	got, err := s.ImportArchiveReposts(ctx, reposts, false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Added != 1 || got.Known != 0 || got.PostsRetired != 1 || fmt.Sprint(got.Skipped) != wantSkipped {
		t.Fatalf("import %+v", got)
	}
	var author, retweet, at string
	if err = s.db.QueryRow(`SELECT author_handle, retweet_id, reposted_at FROM x_reposts WHERE status_id=? AND account_handle='kano'`, kindTopLevel).Scan(&author, &retweet, &at); err != nil {
		t.Fatal(err)
	}
	if author != "kano" || retweet != selfRetweet || at != xsource.SnowflakeTime(selfRetweet) {
		t.Fatalf("repost %s %s %s", author, retweet, at)
	}
	var blocked string
	if err = s.db.QueryRow(`SELECT status_id FROM x_repost_ids WHERE retweet_id=?`, selfRetweet).Scan(&blocked); err != nil || blocked != kindTopLevel {
		t.Fatalf("repost ID %q (%v)", blocked, err)
	}
	var deleted sql.NullString
	if err = s.db.QueryRow(`SELECT deleted_at FROM posts WHERE id=?`, selfRetweet).Scan(&deleted); err != nil || !deleted.Valid {
		t.Fatalf("the post under the repost ID stays live (%v)", err)
	}

	again, err := s.ImportArchiveReposts(ctx, reposts, false)
	if err != nil {
		t.Fatal(err)
	}
	if again.Added != 0 || again.Updated != 0 || again.Known != 1 || again.PostsRetired != 0 {
		t.Fatalf("second import %+v", again)
	}
}

// A known repost keeps its sighting's identity; the archive only fills in
// the repost ID and the time it dates.
func TestImportArchiveRepostsFillsAKnownRepost(t *testing.T) {
	s := openPostKindsStore(t)
	ctx := context.Background()
	if _, err := s.db.Exec(`INSERT INTO x_reposts(status_id,account_handle,first_seen_at) VALUES(?,'kano','2026-10-20T00:00:00.000Z')`, kindTopLevel); err != nil {
		t.Fatal(err)
	}
	got, err := s.ImportArchiveReposts(ctx, []ArchiveRepost{{Account: "kano", StatusID: kindTopLevel, RetweetID: selfRetweet, Self: true}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Updated != 1 || got.Added != 0 {
		t.Fatalf("import %+v", got)
	}
	var retweet, at, seen string
	if err = s.db.QueryRow(`SELECT retweet_id, reposted_at, first_seen_at FROM x_reposts WHERE status_id=?`, kindTopLevel).Scan(&retweet, &at, &seen); err != nil {
		t.Fatal(err)
	}
	if retweet != selfRetweet || at != xsource.SnowflakeTime(selfRetweet) || seen != "2026-10-20T00:00:00.000Z" {
		t.Fatalf("repost %s %s %s", retweet, at, seen)
	}
}

// A self repost is listed at the repost with the account's own post as its
// status, which needs no pooled copy; the post itself names the repost. A
// post the operator hides takes its self repost off the archive.
func TestSelfRepostShowsTheOwnPost(t *testing.T) {
	s := openPostKindsStore(t)
	ctx := context.Background()
	if _, err := s.ImportArchiveReposts(ctx, []ArchiveRepost{{Account: "kano", StatusID: kindTopLevel, RetweetID: selfRetweet, Self: true}}, false); err != nil {
		t.Fatal(err)
	}
	reposts, err := s.GetPostTimeline(ctx, "", "", "repost", 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	if got := itemIDs(reposts.Items); got != "repost:Kano:001 repost:sub_synthetic:910 repost:Kano:910" {
		t.Fatalf("reposts %s", got)
	}
	self := reposts.Items[0].Repost
	if self.RepostedAt != xsource.SnowflakeTime(selfRetweet) || self.Status.AuthorHandle != "kano" ||
		self.Status.Text != "@ wording "+kindTopLevel || self.Status.URL != "https://x.com/kano/status/"+kindTopLevel || self.Status.Media == nil {
		t.Fatalf("self repost %+v", self)
	}

	posts, err := s.GetPostTimeline(ctx, "", "", "post", 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range posts.Items {
		want := "[]"
		if item.ID == kindTopLevel {
			want = "[{Kano " + xsource.SnowflakeTime(selfRetweet) + "}]"
		}
		if got := fmt.Sprint(item.OwnReposts); got != want && !(want == "[]" && item.OwnReposts == nil) {
			t.Fatalf("%s own reposts %s, want %s", item.ID, got, want)
		}
	}

	if _, err = s.db.Exec(`UPDATE posts SET hidden_at='2026-10-21T00:00:00Z' WHERE id=?`, kindTopLevel); err != nil {
		t.Fatal(err)
	}
	reposts, err = s.GetPostTimeline(ctx, "", "", "repost", 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	if got := itemIDs(reposts.Items); got != "repost:sub_synthetic:910 repost:Kano:910" {
		t.Fatalf("reposts after hiding %s", got)
	}
}

// ReadArchiveReposts reads the archive's reposts table read-only, in record
// order; a file without one is unreadable.
func TestReadArchiveReposts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "posts.sqlite")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=rwc")
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE reposts (id INTEGER PRIMARY KEY AUTOINCREMENT, source TEXT NOT NULL DEFAULT 'x', account_handle TEXT NOT NULL, status_id TEXT NOT NULL,
			author_handle TEXT, retweet_id TEXT UNIQUE, reposted_at TEXT, is_self INTEGER NOT NULL DEFAULT 0, source_origin TEXT NOT NULL)`,
		`INSERT INTO reposts(account_handle,status_id,author_handle,retweet_id,reposted_at,is_self,source_origin) VALUES('Synthetic_A','` + kindTopLevel + `','Synthetic_A','` + selfRetweet + `','2026-10-10T09:00:00Z',1,'wayback')`,
		`INSERT INTO reposts(account_handle,status_id,author_handle,reposted_at,is_self,source_origin) VALUES('Synthetic_A','` + kindReposted + `','other_synthetic',NULL,0,'x-export')`,
		`INSERT INTO reposts(source,account_handle,status_id,is_self,source_origin) VALUES('bilibili','1','2',1,'bilibili')`,
	} {
		if _, err = db.Exec(stmt); err != nil {
			t.Fatalf("%v: %s", err, stmt)
		}
	}
	db.Close()
	got, err := ReadArchiveReposts(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprint([]ArchiveRepost{
		{Account: "Synthetic_A", StatusID: kindTopLevel, Author: "Synthetic_A", RetweetID: selfRetweet, RepostedAt: "2026-10-10T09:00:00Z", Self: true},
		{Account: "Synthetic_A", StatusID: kindReposted, Author: "other_synthetic"},
	})
	if fmt.Sprint(got) != want {
		t.Fatalf("reposts %v, want %s", got, want)
	}
	if _, err = ReadArchiveReposts(context.Background(), filepath.Join(dir, "missing.sqlite")); err == nil {
		t.Fatal("a missing archive read")
	}
}
