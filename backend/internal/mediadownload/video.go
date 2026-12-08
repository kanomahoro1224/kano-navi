package mediadownload

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
)

// VideoHost serves X's video and GIF files.
const VideoHost = "video.twimg.com"

const (
	// videoIdleTimeout ends a video request whose headers or next body bytes
	// take longer than this.
	videoIdleTimeout = 30 * time.Second
	// videoFileTimeout bounds one video request, redirects and body included.
	videoFileTimeout = 10 * time.Minute
	// videoOverrun is how long a file started within the pass's budget may
	// run past it, so the pass stays within the run's 20 minutes.
	videoOverrun = 2 * time.Minute
)

// VideoBounds limit the media step's video pass: at most Files files are
// attempted and no new file starts after Budget. MaxBytes is the largest
// file downloaded, the operator's setting; zero downloads none.
type VideoBounds struct {
	Files    int
	Budget   time.Duration
	MaxBytes int64
}

// VideoStepBounds leave the run time the later steps need; a long backlog
// arrives over a few runs.
var VideoStepBounds = VideoBounds{Files: 20, Budget: 3 * time.Minute}

// VideoSummary is the video pass's outcome, counted like Summary.
type VideoSummary struct {
	Attempted, Ready, Missing, Failed, Remaining int
	Stopped                                      string
}

// AllowedVideoURL reports whether raw is an X video file the video pass may
// request: HTTPS on port 443 of video.twimg.com, without userinfo, a
// fragment or a credential-like query key.
func AllowedVideoURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && strings.ToLower(u.Hostname()) == VideoHost && AllowedURL(raw)
}

// DownloadVideos downloads the queued X video files within bounds, after the
// images. Each file is attempted at most once per call, and a 429 ends the
// call at once.
func (c *Client) DownloadVideos(ctx context.Context, store *sqlite.Store, bounds VideoBounds) (VideoSummary, error) {
	out := VideoSummary{}
	if bounds.Files < 1 || bounds.MaxBytes < 0 {
		return out, errors.New("media_bounds_invalid")
	}
	if bounds.MaxBytes == 0 {
		return out, nil
	}
	deadline := c.now().Add(bounds.Budget)
	tried := map[string]bool{}
drain:
	for {
		if out.Attempted >= bounds.Files {
			out.Stopped = StoppedFileCap
			break
		}
		assets, err := store.PendingVideos(ctx, min(bounds.Files-out.Attempted, 20))
		if err != nil {
			return out, err
		}
		progressed := false
		for _, asset := range assets {
			if tried[asset.ID] {
				continue
			}
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			if !c.now().Before(deadline) {
				out.Stopped = StoppedTimeBudget
				break drain
			}
			tried[asset.ID], progressed = true, true
			code, err := c.downloadVideo(ctx, store, asset, bounds.MaxBytes, deadline.Add(videoOverrun))
			if err != nil {
				return out, err
			}
			out.Attempted++
			switch code {
			case "":
				out.Ready++
			case "media_missing":
				out.Missing++
			default:
				out.Failed++
			}
			if code == "media_rate_limited" {
				out.Stopped = StoppedRateLimited
				break drain
			}
		}
		if !progressed {
			break
		}
	}
	var err error
	out.Remaining, err = store.RemainingVideos(ctx)
	return out, err
}

// downloadVideo streams one file into the cache, or records why it could
// not, and returns the failure code ("" when it is ready).
func (c *Client) downloadVideo(ctx context.Context, store *sqlite.Store, asset sqlite.PendingMedia, limit int64, until time.Time) (string, error) {
	code := c.fetchVideo(ctx, store, asset, limit, until)
	if code == "" {
		return "", nil
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	status := "failed"
	if code == "media_missing" {
		status = "missing"
	}
	return code, store.SaveMediaDownload(ctx, asset, nil, "", "", "", status, code)
}

// fetchVideo requests one file, following at most three redirects that each
// stay on the video host, and hands its body to the store. A request is let
// go when its headers or its next body bytes take longer than
// videoIdleTimeout, or the whole of it longer than videoFileTimeout or past
// until.
func (c *Client) fetchVideo(ctx context.Context, store *sqlite.Store, asset sqlite.PendingMedia, limit int64, until time.Time) string {
	ctx, cancel := context.WithTimeout(ctx, min(videoFileTimeout, until.Sub(c.now())))
	defer cancel()
	idle := time.AfterFunc(c.videoIdle(), cancel)
	defer idle.Stop()
	raw := asset.SourceURL
	for redirects := 0; redirects <= 3; redirects++ {
		if !AllowedVideoURL(raw) {
			return "media_destination_rejected"
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
		if err != nil {
			return "media_destination_rejected"
		}
		req.Header.Set("Accept", "video/mp4")
		req.Header.Set("User-Agent", "kano-navi-go/media-cache")
		resp, err := c.videoHTTP.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return "media_timeout"
			}
			return "media_unavailable"
		}
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			resp.Body.Close()
			location := resp.Header.Get("Location")
			target, e := req.URL.Parse(location)
			if redirects == 3 || location == "" || e != nil {
				return "media_redirect_rejected"
			}
			raw = target.String()
			continue
		}
		defer resp.Body.Close()
		switch {
		case resp.StatusCode == 404 || resp.StatusCode == 410:
			return "media_missing"
		case resp.StatusCode == http.StatusTooManyRequests:
			return "media_rate_limited"
		case resp.StatusCode >= 500:
			return "media_unavailable"
		case resp.StatusCode != 200:
			return "media_http_error"
		case resp.ContentLength > limit:
			return "media_response_oversized"
		}
		if declared, _, e := mime.ParseMediaType(resp.Header.Get("Content-Type")); e == nil && declared != "video/mp4" && declared != "application/octet-stream" {
			return "media_invalid_video"
		}
		body := &idleReader{r: resp.Body, timer: idle, after: c.videoIdle()}
		err = store.SaveVideoFile(ctx, asset, body, limit, resp.Header.Get("ETag"), resp.Header.Get("Last-Modified"))
		switch {
		case err == nil:
			return ""
		case errors.Is(err, sqlite.ErrVideoFileTooLarge):
			return "media_response_oversized"
		case errors.Is(err, sqlite.ErrVideoFileInvalid):
			return "media_invalid_video"
		case errors.Is(err, sqlite.ErrVideoFileBody) && ctx.Err() != nil:
			return "media_timeout"
		case errors.Is(err, sqlite.ErrVideoFileBody):
			return "media_body_unavailable"
		}
		return "media_write_failed"
	}
	return "media_redirect_rejected"
}

func (c *Client) videoIdle() time.Duration {
	if c.videoIdleTimeout > 0 {
		return c.videoIdleTimeout
	}
	return videoIdleTimeout
}

// idleReader restarts the request's idle timer whenever the body yields
// bytes, and stops it at the body's end, so writing the file out is not
// cut short.
type idleReader struct {
	r     io.Reader
	timer *time.Timer
	after time.Duration
}

func (r *idleReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	switch {
	case err != nil:
		r.timer.Stop()
	case n > 0:
		r.timer.Reset(r.after)
	}
	return n, err
}
