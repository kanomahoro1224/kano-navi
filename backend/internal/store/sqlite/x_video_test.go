package sqlite

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yexca/kano-navi/backend/internal/digest"
	xsource "github.com/yexca/kano-navi/backend/internal/source/x"
)

const (
	videoClip = "https://video.twimg.com/ext_tw_video/1/pu/vid/avc1/1280x720/clip.mp4"
	videoLoop = "https://video.twimg.com/tweet_video/loop.mp4"
)

func linkSummary(f *relatedFixture, postID string) string {
	return f.text(`SELECT COALESCE(group_concat(role||':'||position||':'||COALESCE(kind,'-'),','),'') FROM (SELECT * FROM media_links WHERE owner_id=? ORDER BY role,position)`, postID)
}

// A video's or GIF's MP4 file is linked beside its thumbnail, at its
// position, as a pending x-video asset the image media step never claims;
// a rewrite that names no file drops the link.
func TestVideoFilesAreLinkedButNotDownloaded(t *testing.T) {
	f := newRelatedFixture(t)
	ctx := context.Background()
	post := xsource.Post{ID: "1900000000000000840", AccountHandle: "kano_2525", Type: "daily", Text: "clip", PublishedAt: "2026-10-11T00:00:00Z",
		URL: "https://x.com/kano_2525/status/1900000000000000840", MediaURLs: []string{twimg("still"), twimg("clip")},
		MediaKinds: []string{xsource.MediaPhoto, xsource.MediaVideo}, MediaVideoURLs: []string{"", videoClip}, Raw: map[string]any{},
		Quote: &xsource.Quote{ID: "1900000000000000841", AuthorHandle: "other", Text: "loop", URL: "https://x.com/other/status/1900000000000000841",
			MediaURLs: []string{"not a url", twimg("loop")}, MediaKinds: []string{xsource.MediaPhoto, xsource.MediaGIF}, MediaVideoURLs: []string{"", videoLoop}}}
	if err := f.s.WriteXRecent(ctx, "kano_2525", xsource.Result{Account: "kano_2525", Posts: []xsource.Post{post}}, true); err != nil {
		t.Fatal(err)
	}
	if got := linkSummary(f, post.ID); got != "post-image:0:photo,post-image:1:video,post-video:1:video,quote-image:0:gif,quote-video:0:gif" {
		t.Fatalf("links=%s", got)
	}
	if got := linkedMedia(t, f.s.DB(), post.ID, rolePostVideo) + " " + linkedMedia(t, f.s.DB(), post.ID, roleQuoteVideo); got != videoClip+" "+videoLoop {
		t.Fatalf("video files=%s", got)
	}
	if got := f.text(`SELECT group_concat(source||':'||status,',') FROM media_assets WHERE source_url LIKE 'https://video.twimg.com/%'`); got != "x-video:pending,x-video:pending" {
		t.Fatalf("video assets=%s", got)
	}
	pending, err := f.s.PendingMedia(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, asset := range pending {
		if asset.Source == mediaSourceXVideo {
			t.Fatalf("the media step claimed %s", asset.SourceURL)
		}
	}
	if remaining, err := f.s.RemainingMedia(ctx); err != nil || remaining != len(pending) {
		t.Fatalf("remaining=%d pending=%d err=%v", remaining, len(pending), err)
	}

	post.MediaVideoURLs, post.Quote.MediaVideoURLs = nil, nil
	if err := f.s.WriteXRecent(ctx, "kano_2525", xsource.Result{Account: "kano_2525", Posts: []xsource.Post{post}}, true); err != nil {
		t.Fatal(err)
	}
	if got := linkSummary(f, post.ID); got != "post-image:0:photo,post-image:1:video,quote-image:0:gif" {
		t.Fatalf("rewritten links=%s", got)
	}
}

// An MP4 file an older detail answer listed as an image is an x asset the
// image cache failed on; linking it as a video file makes it a pending
// x-video asset.
func TestVideoFileTakesOverAFailedImageAsset(t *testing.T) {
	f := newRelatedFixture(t)
	ctx := context.Background()
	id, normalized, err := mediaIdentity(videoClip)
	if err != nil {
		t.Fatal(err)
	}
	now := ISOTime(time.Now())
	if _, err = f.s.DB().Exec(`INSERT INTO media_assets(id,source,source_url,status,last_error,last_checked_at,created_at,updated_at) VALUES(?,'x',?,'failed','media_invalid_image',?,?,?)`,
		id, normalized, now, now, now); err != nil {
		t.Fatal(err)
	}
	post := xsource.Post{ID: "1900000000000000842", AccountHandle: "kano_2525", Type: "daily", Text: "clip", PublishedAt: "2026-10-11T00:00:00Z",
		URL: "https://x.com/kano_2525/status/1900000000000000842", MediaURLs: []string{twimg("clip")},
		MediaKinds: []string{xsource.MediaVideo}, MediaVideoURLs: []string{videoClip}, Raw: map[string]any{}}
	if err = f.s.WriteXRecent(ctx, "kano_2525", xsource.Result{Account: "kano_2525", Posts: []xsource.Post{post}}, true); err != nil {
		t.Fatal(err)
	}
	if got := f.text(`SELECT source||':'||status||':'||COALESCE(last_error,'-')||':'||COALESCE(last_checked_at,'-') FROM media_assets WHERE id=?`, id); got != "x-video:pending:-:-" {
		t.Fatalf("asset=%s", got)
	}
}

// Startup links the MP4 files stored posts' raw_json names, own and quoted,
// once: the marker keeps a later startup from reading the posts again.
func TestVideoLinkBackfillReadsStoredPayloadsOnce(t *testing.T) {
	f := newRelatedFixture(t)
	ctx := context.Background()
	const id = "1900000000000000850"
	raw := `{"tweetID":"` + id + `","media_extended":[{"type":"image","url":"` + twimg("still") + `"},
			{"type":"video","url":"` + videoClip + `?tag=12","thumbnail_url":"` + twimg("clip") + `"}],
		"qrt":{"tweetID":"1900000000000000851","text":"loop","user_screen_name":"other",
			"media_extended":[{"type":"gif","url":"` + videoLoop + `","thumbnail_url":"` + twimg("loop") + `"}]}}`
	if _, err := f.s.DB().Exec(`INSERT INTO posts(id,source,account_handle,text,published_at,url,raw_json) VALUES(?,'x','kano_2525','clip','2026-10-11T00:00:00.000Z',?,?)`,
		id, "https://x.com/kano_2525/status/"+id, raw); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.DB().Exec(`DELETE FROM app_settings WHERE key=?`, xVideoLinksMarker); err != nil {
		t.Fatal(err)
	}
	backfill := func() {
		tx, err := f.s.DB().BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err = backfillVideoLinks(ctx, tx); err != nil {
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	backfill()
	if got := linkSummary(f, id); got != "post-video:1:video,quote-video:0:gif" {
		t.Fatalf("links=%s", got)
	}
	if _, err := f.s.DB().Exec(`DELETE FROM media_links WHERE owner_id=?`, id); err != nil {
		t.Fatal(err)
	}
	backfill()
	if got := linkSummary(f, id); got != "" {
		t.Fatalf("second run links=%s", got)
	}
}

// A video or GIF still carries the media route of its file once the file is
// cached, and a photo never does.
func TestReadyVideoFileReachesThePostMedia(t *testing.T) {
	f := newRelatedFixture(t)
	ctx := context.Background()
	post := xsource.Post{ID: "1900000000000000860", AccountHandle: "kano_2525", Type: "daily", Text: "clip", PublishedAt: "2026-10-11T00:00:00Z",
		URL: "https://x.com/kano_2525/status/1900000000000000860", MediaURLs: []string{twimg("still"), twimg("clip")},
		MediaKinds: []string{xsource.MediaPhoto, xsource.MediaVideo}, MediaVideoURLs: []string{"", videoClip}, Raw: map[string]any{}}
	if err := f.s.WriteXRecent(ctx, "kano_2525", xsource.Result{Account: "kano_2525", Posts: []xsource.Post{post}}, true); err != nil {
		t.Fatal(err)
	}
	media, err := f.s.queryPostMedia(ctx, post.ID, "post-image")
	if err != nil || len(media) != 2 || media[0].VideoURL != nil || media[1].VideoURL != nil {
		t.Fatalf("pending media=%+v err=%v", media, err)
	}
	pending, err := f.s.PendingVideos(ctx, 10)
	if err != nil || len(pending) != 1 || pending[0].SourceURL != videoClip {
		t.Fatalf("pending=%+v err=%v", pending, err)
	}
	body := "\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom synthetic"
	if err = f.s.SaveVideoFile(ctx, pending[0], strings.NewReader(body), 1<<20, "", ""); err != nil {
		t.Fatal(err)
	}
	media, err = f.s.queryPostMedia(ctx, post.ID, "post-image")
	want := "/media/" + pending[0].ID + "?v=" + digest.SHA256Hex(body)
	if err != nil || len(media) != 2 || media[0].VideoURL != nil || media[1].VideoURL == nil || *media[1].VideoURL != want {
		t.Fatalf("ready media=%+v err=%v", media, err)
	}
	if pending, err = f.s.PendingVideos(ctx, 10); err != nil || len(pending) != 0 {
		t.Fatalf("pending after=%+v err=%v", pending, err)
	}
}

// Raising the video limit queues the video files that failed as too large
// again, and raising the image limit only the images.
func TestRaisingALimitRequeuesOnlyItsOwnFiles(t *testing.T) {
	f := newRelatedFixture(t)
	ctx := context.Background()
	now := ISOTime(time.Now())
	for _, asset := range []struct{ source, url string }{{"x", twimg("big")}, {mediaSourceXVideo, videoClip}} {
		id, normalized, _ := mediaIdentity(asset.url)
		if _, err := f.s.DB().Exec(`INSERT INTO media_assets(id,source,source_url,status,last_error,created_at,updated_at) VALUES(?,?,?,'failed','media_response_oversized',?,?)`, id, asset.source, normalized, now, now); err != nil {
			t.Fatal(err)
		}
	}
	settings, err := f.s.SyncSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings.MediaVideoMaxMegabytes++
	if err = f.s.SaveSyncSettings(ctx, settings); err != nil {
		t.Fatal(err)
	}
	if got := f.text(`SELECT group_concat(source||':'||status,',') FROM (SELECT * FROM media_assets ORDER BY source)`); got != "x:failed,x-video:pending" {
		t.Fatalf("after video raise=%s", got)
	}
	settings.MediaMaxMegabytes++
	if err = f.s.SaveSyncSettings(ctx, settings); err != nil {
		t.Fatal(err)
	}
	if got := f.text(`SELECT group_concat(source||':'||status,',') FROM (SELECT * FROM media_assets ORDER BY source)`); got != "x:pending,x-video:pending" {
		t.Fatalf("after image raise=%s", got)
	}
}
