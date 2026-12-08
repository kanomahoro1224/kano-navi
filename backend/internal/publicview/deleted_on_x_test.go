package publicview

import (
	"testing"

	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
)

// A post X no longer has carries deletedOnX: true; every other post leaves
// the key out.
func TestPublicPostMarksPostsDeletedOnX(t *testing.T) {
	gone := publicPost(sqlite.Post{ID: "1900000000000000360", Source: "x", DeletedOnX: true})
	if gone["deletedOnX"] != true {
		t.Fatalf("deleted post deletedOnX=%v", gone["deletedOnX"])
	}
	if _, ok := publicPost(sqlite.Post{ID: "1900000000000000361", Source: "x"})["deletedOnX"]; ok {
		t.Fatal("a post X still has carries deletedOnX")
	}
}
