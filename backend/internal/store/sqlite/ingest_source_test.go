package sqlite

import (
	"context"
	"testing"
	"time"
)

// A Bilibili dynamic keeps its own source row and its own account spelling: the
// configured X accounts must not rewrite it, and its media is cached under the
// Bilibili source so the mirror is attributable.
func TestIngestBambinoBilibiliPost(t *testing.T) {
	_, s := repostTestStore(t)
	ctx := context.Background()
	published := ISOTime(time.Now().UTC().Add(-time.Hour))
	const id = "1150000000000000000"
	const image = "https://i0.hdslb.com/bfs/new_dyn/kano.jpg"

	if _, err := s.IngestBambinoPost(ctx, BambinoPost{
		ID:            id,
		Source:        "bilibili",
		AccountHandle: "鹿乃",
		Text:          "今天也元气满满",
		PublishedAt:   published,
		URL:           "https://t.bilibili.com/" + id,
		MediaURLs:     []string{image},
		RawJSON:       `{"ingest_hash":"synthetic"}`,
	}); err != nil {
		t.Fatal(err)
	}

	var source, text string
	var account string
	if err := s.DB().QueryRow(`SELECT source,account_handle,text FROM posts WHERE id=?`, id).Scan(&source, &account, &text); err != nil {
		t.Fatal(err)
	}
	if source != "bilibili" || account != "鹿乃" {
		t.Fatalf("source=%q account=%q", source, account)
	}
	if got := linkedMedia(t, s.DB(), id, "post-image"); got != image {
		t.Fatalf("post image link=%s", got)
	}
	var mediaSource string
	if err := s.DB().QueryRow(`SELECT source FROM media_assets WHERE source_url=?`, image).Scan(&mediaSource); err != nil {
		t.Fatal(err)
	}
	if mediaSource != "bilibili" {
		t.Fatalf("media source=%q", mediaSource)
	}
}

// Forgetting the source must keep behaving like the X-only writer it replaced.
func TestIngestBambinoPostDefaultsToX(t *testing.T) {
	_, s := repostTestStore(t)
	const id = "1900000000000000300"
	if _, err := s.IngestBambinoPost(context.Background(), BambinoPost{
		ID:            id,
		AccountHandle: "kano_2525",
		Text:          "today",
		PublishedAt:   ISOTime(time.Now().UTC().Add(-time.Hour)),
		URL:           "https://twitter.com/kano_2525/status/" + id,
		RawJSON:       `{"ingest_hash":"synthetic"}`,
	}); err != nil {
		t.Fatal(err)
	}
	var source, url string
	if err := s.DB().QueryRow(`SELECT source,url FROM posts WHERE id=?`, id).Scan(&source, &url); err != nil {
		t.Fatal(err)
	}
	if source != "x" || url != "https://x.com/kano_2525/status/"+id {
		t.Fatalf("source=%q url=%q", source, url)
	}
}

func TestIngestBambinoPostWritesUpstreamKind(t *testing.T) {
	_, s := repostTestStore(t)
	const id = "1900000000000000400"
	if _, err := s.IngestBambinoPost(context.Background(), BambinoPost{
		ID:            id,
		Source:        "x",
		AccountHandle: "kano_2525",
		Text:          "tree follow-up",
		PublishedAt:   ISOTime(time.Now().UTC().Add(-time.Hour)),
		URL:           "https://x.com/kano_2525/status/" + id,
		RawJSON:       `{"ingest_hash":"synthetic-reply"}`,
		UpstreamKind:  "self_reply",
	}); err != nil {
		t.Fatal(err)
	}
	var kind string
	if err := s.DB().QueryRow(`SELECT COALESCE(upstream_kind,'') FROM posts WHERE id=?`, id).Scan(&kind); err != nil {
		t.Fatal(err)
	}
	if kind != "self_reply" {
		t.Fatalf("upstream_kind=%q", kind)
	}
}

func TestIngestBambinoPostFillsEmptyKindOnDuplicate(t *testing.T) {
	_, s := repostTestStore(t)
	ctx := context.Background()
	const id = "1900000000000000401"
	published := ISOTime(time.Now().UTC().Add(-time.Hour))
	first, err := s.IngestBambinoPost(ctx, BambinoPost{
		ID:            id,
		Source:        "x",
		AccountHandle: "kano_2525",
		Text:          "already stored",
		PublishedAt:   published,
		URL:           "https://x.com/kano_2525/status/" + id,
		RawJSON:       `{"ingest_hash":"same-hash"}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.IngestBambinoPost(ctx, BambinoPost{
		ID:            id,
		Source:        "x",
		AccountHandle: "kano_2525",
		Text:          "already stored",
		PublishedAt:   published,
		URL:           "https://x.com/kano_2525/status/" + id,
		RawJSON:       `{"ingest_hash":"same-hash"}`,
		IngestHash:    "same-hash",
		UpstreamKind:  "reply",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !second.Duplicate {
		t.Fatal("expected a duplicate, so push is not retriggered")
	}
	if second.Revision <= first.Revision {
		t.Fatalf("revision=%d after=%d, want a bump", first.Revision, second.Revision)
	}
	var kind string
	if err := s.DB().QueryRow(`SELECT COALESCE(upstream_kind,'') FROM posts WHERE id=?`, id).Scan(&kind); err != nil {
		t.Fatal(err)
	}
	if kind != "reply" {
		t.Fatalf("upstream_kind=%q", kind)
	}
}

func TestIngestBambinoPostKeepsExistingKindWhenRetryOmitsIt(t *testing.T) {
	_, s := repostTestStore(t)
	ctx := context.Background()
	const id = "1900000000000000402"
	published := ISOTime(time.Now().UTC().Add(-time.Hour))
	if _, err := s.IngestBambinoPost(ctx, BambinoPost{
		ID:            id,
		Source:        "x",
		AccountHandle: "kano_2525",
		Text:          "first",
		PublishedAt:   published,
		URL:           "https://x.com/kano_2525/status/" + id,
		RawJSON:       `{"ingest_hash":"v1"}`,
		UpstreamKind:  "reply",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.IngestBambinoPost(ctx, BambinoPost{
		ID:            id,
		Source:        "x",
		AccountHandle: "kano_2525",
		Text:          "edited",
		PublishedAt:   published,
		URL:           "https://x.com/kano_2525/status/" + id,
		RawJSON:       `{"ingest_hash":"v2"}`,
		IngestHash:    "v2",
	}); err != nil {
		t.Fatal(err)
	}
	var kind, text string
	if err := s.DB().QueryRow(`SELECT COALESCE(upstream_kind,''),text FROM posts WHERE id=?`, id).Scan(&kind, &text); err != nil {
		t.Fatal(err)
	}
	if kind != "reply" || text != "edited" {
		t.Fatalf("kind=%q text=%q", kind, text)
	}
}
