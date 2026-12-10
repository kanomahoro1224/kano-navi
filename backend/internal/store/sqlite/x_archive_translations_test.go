package sqlite

import (
	"context"
	"fmt"
	"testing"
)

const (
	keepStored   = "1900000000000000931"
	keepAdded    = "1900000000000000932"
	keepChanged  = "1900000000000000933"
	keepStatus   = "1900000000000000934"
	keepUnknown  = "1900000000000000935"
	keepReposted = "1900000000000000936"
)

// archiveTranslationTables are the archive's translation tables, as the
// reference archive defines them.
var archiveTranslationTables = []string{
	`CREATE TABLE post_translations (post_id TEXT NOT NULL, locale TEXT NOT NULL, text TEXT NOT NULL, origin TEXT NOT NULL DEFAULT 'machine',
		provider_id TEXT, model_id TEXT, source_sha256 TEXT, translated_at TEXT, PRIMARY KEY (post_id, locale))`,
	`CREATE TABLE referenced_tweet_translations (ref_tweet_id TEXT NOT NULL, locale TEXT NOT NULL, text TEXT NOT NULL, origin TEXT NOT NULL DEFAULT 'machine',
		provider_id TEXT, model_id TEXT, source_sha256 TEXT, translated_at TEXT, PRIMARY KEY (ref_tweet_id, locale))`,
}

func archiveTranslation(table, id, locale, text, wording string) string {
	return fmt.Sprintf(`INSERT INTO %s VALUES('%s','%s','%s','machine','synthetic-provider','synthetic-model','%s','2026-12-01T00:00:00Z')`,
		table, id, locale, text, TranslationHash(wording))
}

// With KeepStored, a stored post keeps its wording and counters and takes
// only the archive's deletion mark; a post and a repost the board lacks are
// added, a known repost is left alone.
func TestKeepStoredAddsOnlyWhatTheBoardLacks(t *testing.T) {
	post := func(id, text string) string {
		return fmt.Sprintf(`INSERT INTO posts(id,source,account_handle,published_at,text,url,upstream_kind,likes) VALUES('%s','x','kano','2026-10-01T03:00:00Z','%s','https://x.com/kano/status/%s','top_level',1)`,
			id, text, id)
	}
	dir := writeArchive(t, []string{
		`INSERT INTO accounts VALUES('x','kano','active')`,
		post(keepStored, "archive wording"),
		`UPDATE posts SET is_deleted=1, upstream_deleted_at='2026-11-22T17:16:32Z' WHERE id='` + keepStored + `'`,
		post(keepAdded, "new wording"),
		`INSERT INTO reposts(account_handle,status_id,author_handle,retweet_id,reposted_at) VALUES('kano','` + keepReposted + `','artist_synthetic',NULL,'2026-10-02T00:00:00Z'),
			('kano','` + keepStatus + `','artist_synthetic',NULL,'2026-10-03T00:00:00Z')`,
	}, nil)
	s := archiveStore(t)
	db := s.DB()
	ctx := context.Background()
	archiveExec(t, db, `INSERT OR REPLACE INTO app_settings(key,value,updated_at) VALUES('x_accounts','["kano"]','')`)
	seedImported(t, db, keepStored, "kano", "board wording")
	archiveExec(t, db, `UPDATE posts SET likes=40 WHERE id=?`, keepStored)
	archiveExec(t, db, `INSERT INTO x_reposts(status_id,account_handle,author_handle,first_seen_at,reposted_at) VALUES(?,'kano','board_author','2026-10-01T00:00:00Z','2026-10-01T00:00:00Z')`, keepStatus)
	archive, err := ReadXArchive(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.ImportXArchive(ctx, archive, XArchiveOptions{KeepStored: true})
	if err != nil {
		t.Fatal(err)
	}
	if result.Added != 1 || result.Updated != 0 || result.Kept != 1 || result.MarkedDeleted != 1 || result.RepostsAdded != 1 || result.RepostsKnown != 1 {
		t.Fatalf("result %+v", result)
	}
	if got := archiveRow(t, db, `SELECT text||'|'||likes||'|'||COALESCE(upstream_deleted_at,'') FROM posts WHERE id=?`, keepStored); got != "board wording|40|2026-11-22T17:16:32.000Z" {
		t.Fatalf("stored post %s", got)
	}
	if archiveRow(t, db, `SELECT text FROM posts WHERE id=?`, keepAdded) != "new wording" {
		t.Fatal("the post the board lacked was not added")
	}
	if archiveRow(t, db, `SELECT author_handle FROM x_reposts WHERE status_id=?`, keepReposted) != "artist_synthetic" {
		t.Fatal("the repost the board lacked was not added")
	}
	if got := archiveRow(t, db, `SELECT author_handle||'|'||reposted_at FROM x_reposts WHERE status_id=?`, keepStatus); got != "board_author|2026-10-01T00:00:00Z" {
		t.Fatalf("known repost %s", got)
	}
}

// The archive's machine translations fill the locales the board has no usable
// translation of, for the wording they were made from: a fresh translation of
// any origin stays, an outdated machine row is replaced, and a translation of
// other wording or of a record the board lacks is left out.
func TestImportXArchiveFillsMissingTranslations(t *testing.T) {
	post := func(id, text string) string {
		return fmt.Sprintf(`INSERT INTO posts(id,source,account_handle,published_at,text,url,upstream_kind) VALUES('%s','x','kano','2026-10-01T03:00:00Z','%s','https://x.com/kano/status/%s','top_level')`,
			id, text, id)
	}
	dir := writeArchive(t, append(append([]string{}, archiveTranslationTables...),
		`INSERT INTO accounts VALUES('x','kano','active')`,
		post(keepAdded, "new wording"),
		post(keepStored, "stored wording"),
		post(keepChanged, "archive wording"),
		archiveTranslation("post_translations", keepAdded, "en", "new en", "new wording"),
		archiveTranslation("post_translations", keepAdded, "zh-CN", "new zh", "new wording"),
		archiveTranslation("post_translations", keepStored, "en", "archive en", "stored wording"),
		archiveTranslation("post_translations", keepStored, "zh-CN", "archive zh", "stored wording"),
		archiveTranslation("post_translations", keepStored, "ja", "archive ja", "stored wording"),
		archiveTranslation("post_translations", keepChanged, "en", "changed en", "archive wording"),
		archiveTranslation("post_translations", keepUnknown, "en", "unknown en", "unknown wording"),
		`INSERT INTO post_translations VALUES('`+keepStored+`','ko','unknown locale','machine',NULL,NULL,'x',NULL)`,
		`INSERT INTO post_translations VALUES('`+keepChanged+`','zh-CN','by hand','human',NULL,NULL,'x',NULL)`,
		archiveTranslation("referenced_tweet_translations", keepStatus, "en", "status en", "status wording"),
	), nil)
	s := archiveStore(t)
	db := s.DB()
	ctx := context.Background()
	archiveExec(t, db, `INSERT OR REPLACE INTO app_settings(key,value,updated_at) VALUES('x_accounts','["kano"]','')`)
	seedImported(t, db, keepStored, "kano", "stored wording")
	seedImported(t, db, keepChanged, "kano", "board wording")
	archiveExec(t, db, `INSERT INTO x_statuses(id,author_handle,text,url,first_seen_at,updated_at) VALUES(?,'artist_synthetic','status wording','https://x.com/artist_synthetic/status/'||?,'','')`, keepStatus, keepStatus)
	stamp := "2026-11-01T00:00:00.000Z"
	for _, row := range [][]string{
		{"en", "machine", "", "board en", "stored wording"},
		{"zh-CN", "machine", "", "outdated zh", "earlier wording"},
		{"ja", "manual", "", "manual ja", "earlier wording"},
	} {
		archiveExec(t, db, `INSERT INTO translations(owner_type,owner_id,field,locale,origin,platform,text,source_hash,created_at,updated_at) VALUES('post',?,'text',?,?,?,?,?,?,?)`,
			keepStored, row[0], row[1], row[2], row[3], TranslationHash(row[4]), stamp, stamp)
	}
	archive, err := ReadXArchive(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(archive.Translations) != 8 || archive.Skipped["unusable translation"] != 1 || archive.Skipped["translation not made by a model"] != 1 {
		t.Fatalf("read %d translations, skipped %v", len(archive.Translations), archive.Skipped)
	}
	preview, err := s.ImportXArchive(ctx, archive, XArchiveOptions{DryRun: true, KeepStored: true})
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.ImportXArchive(ctx, archive, XArchiveOptions{KeepStored: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(result.TranslationsAdded, result.TranslationsKept, result.TranslationsStale, result.TranslationsOrphaned); got != "4 2 1 1" || fmt.Sprint(preview) != fmt.Sprint(result) {
		t.Fatalf("translations %s, preview %+v", got, preview)
	}
	rows, err := db.Query(`SELECT owner_type||':'||owner_id||':'||locale||':'||origin||'='||text||'|'||COALESCE(model_id,'') FROM translations ORDER BY owner_type, owner_id, locale, origin`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := []string{}
	for rows.Next() {
		var row string
		if err = rows.Scan(&row); err != nil {
			t.Fatal(err)
		}
		got = append(got, row)
	}
	want := fmt.Sprint([]string{
		"post:" + keepStored + ":en:machine=board en|",
		"post:" + keepStored + ":ja:manual=manual ja|",
		"post:" + keepStored + ":zh-CN:machine=archive zh|synthetic-model",
		"post:" + keepAdded + ":en:machine=new en|synthetic-model",
		"post:" + keepAdded + ":zh-CN:machine=new zh|synthetic-model",
		"x_status:" + keepStatus + ":en:machine=status en|synthetic-model",
	})
	if fmt.Sprint(got) != want {
		t.Fatalf("translations\n%v\nwant\n%v", got, want)
	}
	again, err := s.ImportXArchive(ctx, archive, XArchiveOptions{KeepStored: true})
	if err != nil || again.TranslationsAdded != 0 || again.TranslationsKept != 6 {
		t.Fatalf("second run %+v err=%v", again, err)
	}
}
