package contentadmin

import (
	"net/http"
	"testing"
	"time"

	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
)

// The operator's setting for the posts X no longer has leaves them out until
// it is turned on; off, a post the operator showed by hand stays shown. A
// change moves the public revision, and saving the same value does not.
func TestPostSettingsShowDeletedPosts(t *testing.T) {
	f := newFixture(t, true)
	const gone, shown = "1900000000000000401", "1900000000000000402"
	f.exec(`INSERT INTO posts(id,source,account_handle,text,published_at,url,upstream_kind,upstream_deleted_at,shown_at) VALUES
		(?,'x','synthetic','gone','2026-10-01T00:00:00.000Z','https://x.com/synthetic/status/1900000000000000401','top_level','2026-10-05T00:00:00.000Z',NULL),
		(?,'x','synthetic','kept','2026-10-01T00:00:00.000Z','https://x.com/synthetic/status/1900000000000000402','unlisted','2026-10-05T00:00:00.000Z','2026-10-06T00:00:00.000Z')`, gone, shown)
	f.module.now = func() time.Time { return time.Date(2026, 10, 13, 1, 2, 3, 0, time.UTC) }
	visible := func() string {
		return f.text(`SELECT COALESCE(group_concat(id, ','), '') FROM (SELECT id FROM posts p WHERE ` + sqlite.PostVisibleSQL("p") + ` ORDER BY id)`)
	}
	read := func() any {
		got := f.request(http.MethodGet, "/posts/settings", "", nil)
		got.expect(t, http.StatusOK, "")
		return got.json["showDeleted"]
	}
	if read() != false || visible() != shown {
		t.Fatalf("unset: showDeleted=%v visible=%s, want only the post shown by hand", read(), visible())
	}

	before := f.revision()
	f.put("/posts/settings", map[string]any{"showDeleted": false}).expect(t, http.StatusOK, "")
	if f.revision() != before {
		t.Fatal("saving the default moved the revision")
	}
	on := f.put("/posts/settings", map[string]any{"showDeleted": true})
	on.expect(t, http.StatusOK, "")
	if on.json["showDeleted"] != true || read() != true || visible() != gone+","+shown || f.revision() == before {
		t.Fatalf("on: %s visible %s revision %s", on.raw, visible(), f.revision())
	}
	if got := f.text(`SELECT value||'|'||updated_at FROM app_settings WHERE key=?`, sqlite.PostsShowDeletedSetting); got != "1|2026-10-13T01:02:03.000Z" {
		t.Fatalf("stored %s", got)
	}
	again := f.revision()
	f.put("/posts/settings", map[string]any{"showDeleted": true}).expect(t, http.StatusOK, "")
	if f.revision() != again {
		t.Fatal("saving the same setting moved the revision")
	}
	f.put("/posts/settings", map[string]any{"showDeleted": false}).expect(t, http.StatusOK, "")
	if read() != false || visible() != shown || f.revision() == again {
		t.Fatalf("off again: visible %s, want only the post shown by hand", visible())
	}

	for _, body := range []map[string]any{{}, {"showDeleted": "yes"}, {"showDeleted": 1}, {"hidden": true}} {
		f.put("/posts/settings", body).expectInvalid(t, "showDeleted must be true or false")
	}
}

// The Works page's setting is stored on its own: it leaves deleted uploads
// out until it is turned on, and leaves the posts' setting as it is.
func TestWorksSettingsShowDeletedUploads(t *testing.T) {
	f := newFixture(t, true)
	read := func(path string) any {
		got := f.request(http.MethodGet, path, "", nil)
		got.expect(t, http.StatusOK, "")
		return got.json["showDeleted"]
	}
	if read("/works/settings") != false {
		t.Fatal("unset: deleted uploads are listed")
	}
	before := f.revision()
	f.put("/works/settings", map[string]any{"showDeleted": true}).expect(t, http.StatusOK, "")
	if read("/works/settings") != true || read("/posts/settings") != false || f.revision() == before {
		t.Fatalf("on: works=%v posts=%v revision %s", read("/works/settings"), read("/posts/settings"), f.revision())
	}
	if got := f.text(`SELECT value FROM app_settings WHERE key=?`, sqlite.WorksShowDeletedSetting); got != "1" {
		t.Fatalf("stored %s", got)
	}
	f.put("/works/settings", map[string]any{}).expectInvalid(t, "showDeleted must be true or false")
}
