package httpapi

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yexca/kano-navi/backend/internal/digest"
	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
	"github.com/yexca/kano-navi/backend/internal/testutil"
)

const postKindsSetup = `
	INSERT INTO posts (id,source,account_handle,type,text,published_at,url,upstream_kind,reply_to_status_id,reply_to_handle,conversation_id,raw_json) VALUES
	 ('1920000000000000001','x','kano_2525','daily','Own','2026-10-01T03:00:00Z','https://x.com/kano_2525/status/1920000000000000001','top_level',NULL,NULL,'1920000000000000001','{"private":"synthetic"}'),
	 ('1920000000000000002','x','kano_2525','daily','Thread','2026-10-02T03:00:00Z','https://x.com/kano_2525/status/1920000000000000002','self_reply','1920000000000000001','kano_2525','1920000000000000001',NULL),
	 ('1920000000000000003','x','kano_2525','daily','@other_synthetic answer','2026-10-03T03:00:00Z','https://x.com/kano_2525/status/1920000000000000003','reply','1920000000000000900','other_synthetic','1920000000000000900',NULL),
	 ('1920000000000000004','x','kano_2525','daily','@gone_synthetic answer','2026-10-04T03:00:00Z','https://x.com/kano_2525/status/1920000000000000004','reply','1920000000000000901','gone_synthetic','1920000000000000901',NULL);
	INSERT INTO x_statuses (id,author_handle,author_name,text,published_at,url,raw_json,replied_at,reposted_at,quote_json,first_seen_at,updated_at) VALUES
	 ('1920000000000000900','other_synthetic','Other','Parent','2026-10-02T00:00:00Z','https://x.com/other_synthetic/status/1920000000000000900','{"private":"synthetic"}','2026-10-03T03:00:00Z',NULL,NULL,'2026-10-03T00:00:00Z','2026-10-03T00:00:00Z'),
	 ('1920000000000000910','artist_synthetic','Artist','Reposted','2026-09-01T00:00:00Z','https://x.com/artist_synthetic/status/1920000000000000910','{"private":"synthetic"}',NULL,'2026-10-05T00:00:00Z',
	  '{"id":"1920000000000000920","authorHandle":"nested_synthetic","authorName":"Nested","text":"Nested","url":"https://x.com/nested_synthetic/status/1920000000000000920"}','2026-10-05T00:00:00Z','2026-10-05T00:00:00Z');
	INSERT INTO x_reposts (status_id,account_handle,author_handle,first_seen_at,retweet_id,reposted_at) VALUES
	 ('1920000000000000910','kano_2525','artist_synthetic','2026-10-05T00:00:00Z','1920000000000000999','2026-10-05T12:00:00.000Z');
	INSERT INTO app_settings (key,value,updated_at) VALUES ('dashboard_revision','3',''),('x_accounts','["Kano_2525"]','');`

func TestPostArchiveServesEachKind(t *testing.T) {
	handler := archiveHandler(t, postKindsSetup)
	for query, want := range map[string]string{
		"/api/posts":                                        "1920000000000000002,1920000000000000001",
		"/api/posts?kind=post":                              "1920000000000000002,1920000000000000001",
		"/api/posts?kind=reply":                             "1920000000000000004,1920000000000000003",
		"/api/posts?kind=repost":                            "repost-kano_2525-1920000000000000910",
		"/api/posts?kind=all&until=2026-10-05":              "repost-kano_2525-1920000000000000910,1920000000000000004,1920000000000000003,1920000000000000002,1920000000000000001",
		"/api/posts?kind=all&from=2026-10-05&to=2026-10-05": "repost-kano_2525-1920000000000000910",
	} {
		recorder := request(t, handler, http.MethodGet, query)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: status=%d body=%s", query, recorder.Code, recorder.Body)
		}
		// Neither pooled payloads nor the repost's own status ID leave.
		if body := recorder.Body.String(); strings.Contains(body, "private") || strings.Contains(body, "raw") || strings.Contains(body, "1920000000000000999") {
			t.Fatalf("%s leaked stored fields: %s", query, body)
		}
		if got := strings.Join(archiveIDs(t, decodeObject(t, recorder)), ","); got != want {
			t.Errorf("%s: items=%s, want %s", query, got, want)
		}
	}

	items := map[string]map[string]any{}
	for _, raw := range decodeObject(t, request(t, handler, http.MethodGet, "/api/posts?kind=all"))["items"].([]any) {
		item := raw.(map[string]any)
		items[item["id"].(string)] = item
	}
	if own := items["1920000000000000001"]; own["kind"] != "post" || own["replyTo"] != nil || own["replyToStatusId"] != nil || own["conversationId"] != "1920000000000000001" {
		t.Fatalf("own post=%#v", own)
	}
	if thread := items["1920000000000000002"]; thread["kind"] != "post" || thread["replyToStatusId"] != "1920000000000000001" || thread["replyTo"] != nil {
		t.Fatalf("thread=%#v", thread)
	}
	reply := items["1920000000000000003"]
	parent, _ := reply["replyTo"].(map[string]any)
	if reply["kind"] != "reply" || reply["text"] != "@other_synthetic answer" || parent == nil || parent["unavailable"] != false ||
		parent["authorHandle"] != "other_synthetic" || parent["authorName"] != "Other" || parent["text"] != "Parent" ||
		parent["url"] != "https://x.com/other_synthetic/status/1920000000000000900" || parent["authorAvatarUrl"] != nil || parent["quote"] != nil {
		t.Fatalf("reply=%#v", reply)
	}
	orphan, _ := items["1920000000000000004"]["replyTo"].(map[string]any)
	if orphan == nil || orphan["unavailable"] != true || orphan["id"] != "1920000000000000901" || orphan["authorHandle"] != "gone_synthetic" ||
		orphan["url"] != "https://x.com/gone_synthetic/status/1920000000000000901" || orphan["text"] != nil || orphan["authorName"] != nil {
		t.Fatalf("orphan=%#v", orphan)
	}
	repost := items["repost-kano_2525-1920000000000000910"]
	status, _ := repost["status"].(map[string]any)
	if repost["kind"] != "repost" || repost["accountHandle"] != "Kano_2525" || repost["accountUrl"] != "https://x.com/Kano_2525" ||
		repost["repostedAt"] != "2026-10-05T12:00:00.000Z" || status == nil || status["id"] != "1920000000000000910" ||
		status["authorHandle"] != "artist_synthetic" || status["text"] != "Reposted" || status["publishedAt"] != "2026-09-01T00:00:00Z" {
		t.Fatalf("repost=%#v", repost)
	}
	if quote, _ := status["quote"].(map[string]any); quote == nil || quote["id"] != "1920000000000000920" || quote["text"] != "Nested" {
		t.Fatalf("repost quote=%#v", status["quote"])
	}

	for _, query := range []string{"/api/posts?kind=replies", "/api/posts?kind=ALL&until=2026-10-31", "/api/posts/months?kind=quote"} {
		recorder := request(t, handler, http.MethodGet, query)
		if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), `"invalid_kind"`) {
			t.Fatalf("%s: status=%d body=%s", query, recorder.Code, recorder.Body)
		}
	}
}

func TestPostMonthsFollowTheKind(t *testing.T) {
	handler := archiveHandler(t, postKindsSetup)
	for query, want := range map[string]string{
		"/api/posts/months":             "2026-10:2:2",
		"/api/posts/months?kind=reply":  "2026-10:2:2",
		"/api/posts/months?kind=repost": "2026-10:1:1",
		"/api/posts/months?kind=all":    "2026-10:5:5",
	} {
		payload := decodeObject(t, request(t, handler, http.MethodGet, query))
		got := []string{}
		for _, raw := range payload["months"].([]any) {
			month := raw.(map[string]any)
			counts := month["accountCounts"].(map[string]any)
			got = append(got, fmt.Sprint(month["month"], ":", month["total"], ":", counts["kano_2525"]))
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s: months=%v, want %s", query, got, want)
		}
		if accounts := payload["accounts"].(map[string]any); len(accounts["x"].([]any)) != 1 {
			t.Errorf("%s: accounts=%v", query, accounts)
		}
	}
}

// TestRepostMediaGoesToTheCDN reads a repost whose reposted status has a
// ready cached picture: its route is on the CDN like a post's.
func TestRepostMediaGoesToTheCDN(t *testing.T) {
	path := testutil.NewSnapshot(t)
	root := filepath.Dir(filepath.Dir(path))
	body := []byte("synthetic-repost-image")
	hash := digest.SHA256Hex(string(body))
	id := strings.Repeat("d", 64)
	relative := filepath.ToSlash(filepath.Join("x", "sha256", hash[:2], hash+".jpg"))
	full := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, body, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(full) })
	testutil.Exec(t, path, postKindsSetup)
	testutil.Exec(t, path, `
		INSERT INTO media_assets (id,source,source_url,cache_path,mime_type,byte_size,sha256,status,fetched_at,created_at,updated_at)
		VALUES (?,'x','https://source.example.invalid/repost.jpg',?,'image/jpeg',?,?,'ready','2026-10-10T00:00:00Z','2026-01-01T00:00:00.000Z','2026-01-01T00:00:00.000Z')`,
		id, relative, len(body), hash)
	testutil.Exec(t, path, `
		INSERT INTO media_links (media_id,owner_type,owner_id,role,position,created_at,updated_at,kind)
		VALUES (?,'x_status','1920000000000000910','status-image',0,'','','photo')`, id)
	store, err := sqlite.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	cdns := NewStandaloneHandler(store, nil, Standalone{CDNBase: "https://cdn.example.invalid/kano"})
	recorder := request(t, cdns, http.MethodGet, "/api/posts?kind=repost")
	if want := `"url":"https://cdn.example.invalid/kano/media/` + id + `?v=` + hash + `"`; recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), want) {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body)
	}
}
