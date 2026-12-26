package sqlite

import (
	"errors"
	"testing"
	"time"

	"github.com/yexca/kano-navi/backend/internal/testutil"
)

func TestBambinoReceiptRollbackAndRestart(t *testing.T) {
	ctx := t.Context()
	path := testutil.NewSnapshot(t)
	open := func() *Store {
		t.Helper()
		s, err := OpenStandalone(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	s := open()
	p := BambinoPost{
		ID: "1900000000000000300", Sequence: 10, Source: "x", AccountHandle: "artist",
		Text: "first", PublishedAt: ISOTime(time.Now().UTC().Add(-time.Hour)),
		URL:     "https://x.com/artist/status/1900000000000000300",
		RawJSON: `{"ingest_hash":"first","bambino_seq":10}`, IngestHash: "first",
	}
	if result, err := s.IngestBambinoPost(ctx, p); err != nil || result.Duplicate {
		t.Fatalf("new post: %+v %v", result, err)
	}
	p.Sequence, p.Text, p.AccountHandle = 12, "edited", "other"
	p.RawJSON, p.IngestHash = `{"ingest_hash":"edited","bambino_seq":12}`, "edited"
	if _, err := s.IngestBambinoPost(ctx, p); !errors.Is(err, ErrIngestConflict) {
		t.Fatalf("expected owner conflict, got %v", err)
	}
	p.AccountHandle = "artist"
	if result, err := s.IngestBambinoPost(ctx, p); err != nil || result.Duplicate {
		t.Fatalf("retry after failed write: %+v %v", result, err)
	}
	p.Sequence = 15
	if result, err := s.IngestBambinoPost(ctx, p); err != nil || !result.Duplicate {
		t.Fatalf("identical content: %+v %v", result, err)
	}
	s.Close()
	s = open()
	p.Sequence, p.Text, p.IngestHash = 14, "late", "late"
	if result, err := s.IngestBambinoPost(ctx, p); err != nil || !result.Duplicate {
		t.Fatalf("late edit after restart: %+v %v", result, err)
	}
	var text string
	if err := s.DB().QueryRowContext(ctx, "SELECT text FROM posts WHERE id=?", p.ID).Scan(&text); err != nil || text != "edited" {
		t.Fatalf("post after restart: %q %v", text, err)
	}
}
