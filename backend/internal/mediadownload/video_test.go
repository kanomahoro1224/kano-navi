package mediadownload

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yexca/kano-navi/backend/internal/digest"
	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
	"github.com/yexca/kano-navi/backend/internal/testutil"
)

// syntheticMP4 opens with an MP4 file's ftyp box.
const syntheticMP4 = "\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom" + "synthetic video bytes"

// videoStore opens a snapshot with one X post per file, each file linked to
// its post as a pending x-video asset; it returns each asset's ID.
func videoStore(t *testing.T, files ...string) (*sqlite.Store, string, []string) {
	t.Helper()
	p := testutil.NewSnapshot(t)
	store, err := sqlite.OpenWorkflowCore(p, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	ids := []string{}
	for i, u := range files {
		id := digest.SHA256Hex(u)
		post := "190000000000000090" + string(rune('0'+i))
		testutil.Exec(t, p, `INSERT INTO posts(id,source,account_handle,text,published_at,url,raw_json) VALUES(?,'x','kano_2525','clip','2026-10-11T00:00:00.000Z',?,'{}')`, post, "https://x.com/kano_2525/status/"+post)
		testutil.Exec(t, p, `INSERT INTO media_assets(id,source,source_url,status,created_at,updated_at) VALUES(?,'x-video',?,'pending','2026-01-01T00:00:00.000Z','2026-01-01T00:00:00.000Z')`, id, u)
		testutil.Exec(t, p, `INSERT INTO media_links(media_id,owner_type,owner_id,role,position,kind,created_at,updated_at) VALUES(?,'post',?,'post-video',0,'video','2026-01-01T00:00:00.000Z','2026-01-01T00:00:00.000Z')`, id, post)
		ids = append(ids, id)
	}
	return store, p, ids
}

func videoClient(respond func(*http.Request) *http.Response) (*Client, *int) {
	calls := 0
	return NewClient(&http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		calls++
		return respond(r), nil
	})}), &calls
}

func mp4Response(body string) *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"video/mp4"}}, ContentLength: int64(len(body)), Body: io.NopCloser(strings.NewReader(body))}
}

func assetState(t *testing.T, store *sqlite.Store, id string) string {
	t.Helper()
	var status string
	var code, path sql.NullString
	if err := store.DB().QueryRow(`SELECT status,last_error,cache_path FROM media_assets WHERE id=?`, id).Scan(&status, &code, &path); err != nil {
		t.Fatal(err)
	}
	return status + ":" + code.String + ":" + path.String
}

// A queued video file streams into the x namespace at its content address,
// becomes ready and is served as video/mp4.
func TestDownloadVideosStoresAndServesTheFile(t *testing.T) {
	store, p, ids := videoStore(t, "https://video.twimg.com/tweet_video/loop.mp4")
	client, calls := videoClient(func(*http.Request) *http.Response { return mp4Response(syntheticMP4) })
	ctx := context.Background()
	summary, err := client.DownloadVideos(ctx, store, VideoBounds{Files: 5, Budget: time.Minute, MaxBytes: 1 << 20})
	if err != nil || summary != (VideoSummary{Attempted: 1, Ready: 1}) || *calls != 1 {
		t.Fatalf("summary=%+v err=%v calls=%d", summary, err, *calls)
	}
	hash := digest.SHA256Hex(syntheticMP4)
	want := "ready::x/sha256/" + hash[:2] + "/" + hash + ".mp4"
	if got := assetState(t, store, ids[0]); got != want {
		t.Fatalf("asset=%s", got)
	}
	if content, err := os.ReadFile(filepath.Join(filepath.Dir(filepath.Dir(p)), "x", "sha256", hash[:2], hash+".mp4")); err != nil || string(content) != syntheticMP4 {
		t.Fatalf("file=%q err=%v", content, err)
	}
	stream, err := store.OpenMedia(ctx, ids[0], "")
	if err != nil {
		t.Fatal(err)
	}
	stream.File.Close()
	if stream.MIMEType != "video/mp4" || stream.ETag != hash || stream.Size != int64(len(syntheticMP4)) {
		t.Fatalf("stream=%+v", stream)
	}
	// A ready file is never requested again.
	if summary, err = client.DownloadVideos(ctx, store, VideoBounds{Files: 5, Budget: time.Minute, MaxBytes: 1 << 20}); err != nil || summary.Attempted != 0 || *calls != 1 {
		t.Fatalf("second summary=%+v err=%v calls=%d", summary, err, *calls)
	}
}

// Each failure records its code: a file over the limit, declared or read, a
// body that is not an MP4 file, a redirect off the video host, a missing
// file. Only the missing one is retried.
func TestDownloadVideosRecordsEachFailure(t *testing.T) {
	for _, tc := range []struct {
		name    string
		respond func(*http.Request) *http.Response
		state   string
		retry   bool
	}{
		{"declared too large", func(*http.Request) *http.Response { return mp4Response(syntheticMP4 + strings.Repeat("x", 64)) }, "failed:media_response_oversized:", false},
		{"read too large", func(*http.Request) *http.Response {
			r := mp4Response(syntheticMP4 + strings.Repeat("x", 64))
			r.ContentLength = -1
			return r
		}, "failed:media_response_oversized:", false},
		{"not mp4", func(*http.Request) *http.Response {
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"video/mp4"}}, Body: io.NopCloser(strings.NewReader("<html>not a video</html>"))}
		}, "failed:media_invalid_video:", false},
		{"declared html", func(*http.Request) *http.Response {
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader(syntheticMP4))}
		}, "failed:media_invalid_video:", false},
		{"redirect off host", func(*http.Request) *http.Response {
			return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://pbs.twimg.com/tweet_video/loop.mp4"}}, Body: io.NopCloser(strings.NewReader(""))}
		}, "failed:media_destination_rejected:", false},
		{"missing", func(*http.Request) *http.Response {
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(""))}
		}, "missing:media_missing:", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, _, ids := videoStore(t, "https://video.twimg.com/tweet_video/loop.mp4")
			client, _ := videoClient(tc.respond)
			if _, err := client.DownloadVideos(context.Background(), store, VideoBounds{Files: 5, Budget: time.Minute, MaxBytes: int64(len(syntheticMP4) + 8)}); err != nil {
				t.Fatal(err)
			}
			if got := assetState(t, store, ids[0]); got != tc.state {
				t.Fatalf("asset=%s", got)
			}
			var retryAt sql.NullString
			if err := store.DB().QueryRow(`SELECT next_retry_at FROM media_assets WHERE id=?`, ids[0]).Scan(&retryAt); err != nil {
				t.Fatal(err)
			}
			if retryAt.Valid != tc.retry {
				t.Fatalf("next_retry_at=%v", retryAt)
			}
		})
	}
}

// A limit of 0 downloads nothing; a 429 ends the pass; a deleted post's file
// is not claimed.
func TestDownloadVideosBounds(t *testing.T) {
	store, p, ids := videoStore(t, "https://video.twimg.com/tweet_video/a.mp4", "https://video.twimg.com/tweet_video/b.mp4", "https://video.twimg.com/tweet_video/c.mp4")
	client, calls := videoClient(func(*http.Request) *http.Response {
		return &http.Response{StatusCode: 429, Body: io.NopCloser(strings.NewReader(""))}
	})
	ctx := context.Background()
	if summary, err := client.DownloadVideos(ctx, store, VideoBounds{Files: 5, Budget: time.Minute}); err != nil || summary != (VideoSummary{}) || *calls != 0 {
		t.Fatalf("off summary=%+v err=%v calls=%d", summary, err, *calls)
	}
	testutil.Exec(t, p, `UPDATE posts SET deleted_at='2026-10-12T00:00:00.000Z' WHERE id IN (SELECT owner_id FROM media_links WHERE media_id=?)`, ids[2])
	summary, err := client.DownloadVideos(ctx, store, VideoBounds{Files: 5, Budget: time.Minute, MaxBytes: 1 << 20})
	if err != nil || summary.Attempted != 1 || summary.Failed != 1 || summary.Stopped != StoppedRateLimited || summary.Remaining != 1 || *calls != 1 {
		t.Fatalf("summary=%+v err=%v calls=%d", summary, err, *calls)
	}
	if got := assetState(t, store, ids[2]); got != "pending::" {
		t.Fatalf("deleted post's file=%s", got)
	}
}

// Only HTTPS on video.twimg.com is a video destination.
func TestAllowedVideoURL(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://video.twimg.com/tweet_video/a.mp4":         true,
		"https://video.twimg.com:443/tweet_video/a.mp4":     true,
		"https://pbs.twimg.com/tweet_video/a.mp4":           false,
		"http://video.twimg.com/tweet_video/a.mp4":          false,
		"https://video.twimg.com.invalid/tweet_video/a.mp4": false,
		"https://video.twimg.com/a.mp4?token=synthetic":     false,
		"https://video.twimg.com:8443/tweet_video/a.mp4":    false,
	} {
		if got := AllowedVideoURL(raw); got != want {
			t.Errorf("AllowedVideoURL(%q)=%v", raw, got)
		}
	}
}
