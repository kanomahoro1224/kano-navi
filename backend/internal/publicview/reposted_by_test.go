package publicview

import (
	"encoding/json"
	"testing"

	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
)

// A promoted repost names the own accounts that reposted it in their order,
// as handles without "@"; every other post has an empty list, never null.
func TestPublicPostNamesItsReposters(t *testing.T) {
	reposted := publicPost(sqlite.Post{ID: "1900000000000000350", Source: "x", Promoted: true,
		RepostedBy: []string{"_SyntheticB", "kano_2525", "@bad handle"}})
	body, _ := json.Marshal(reposted["repostedBy"])
	if string(body) != `["_SyntheticB","kano_2525"]` {
		t.Fatalf("repostedBy=%s", body)
	}
	for _, post := range []sqlite.Post{{ID: "1900000000000000351", Source: "x"}, {ID: "1900000000000000352", Source: "x", RepostedBy: []string{}}} {
		body, _ = json.Marshal(publicPost(post)["repostedBy"])
		if string(body) != `[]` {
			t.Fatalf("%s repostedBy=%s", post.ID, body)
		}
	}
}

// An archive post names its own accounts' reposts as {accountHandle,
// repostedAt}, leaving out a handle the board cannot show; a post without
// any has an empty list, never null.
func TestPublicPostItemNamesItsOwnReposts(t *testing.T) {
	item := PublicPostItem(sqlite.PostItem{Post: sqlite.Post{ID: "1900000000000000360", Source: "x"}, Kind: sqlite.PostKindPost,
		OwnReposts: []sqlite.PostOwnRepost{{Account: "Synthetic_A", RepostedAt: "2026-10-10T09:00:00Z"}, {Account: "bad handle", RepostedAt: "2026-10-11T09:00:00Z"}}})
	body, _ := json.Marshal(item["ownReposts"])
	if string(body) != `[{"accountHandle":"Synthetic_A","repostedAt":"2026-10-10T09:00:00Z"}]` {
		t.Fatalf("ownReposts=%s", body)
	}
	body, _ = json.Marshal(PublicPostItem(sqlite.PostItem{Post: sqlite.Post{ID: "1900000000000000361", Source: "x"}})["ownReposts"])
	if string(body) != `[]` {
		t.Fatalf("ownReposts=%s", body)
	}
}
