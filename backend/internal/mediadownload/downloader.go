package mediadownload

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/yexca/kano-navi/backend/internal/mediaformat"
	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
	"github.com/yexca/kano-navi/backend/internal/variants"
)

// MaxBytes is the default download size limit, the operator's
// mediaMaxMegabytes before any change (see Bounds.MaxBytes).
const MaxBytes = 10 * 1024 * 1024

type Error struct{ Code string }

func (e *Error) Error() string { return e.Code }

type Download struct {
	Content                  []byte
	MIME, ETag, LastModified string
	// NotModified reports a 304 answer to a revalidation; Content is empty.
	NotModified bool
}
type Client struct {
	http *http.Client
	// videoHTTP requests video files: the same transport without the
	// whole-request timeout, which a large file would outlast.
	videoHTTP *http.Client
	// videoIdleTimeout overrides the video idle timeout when set.
	videoIdleTimeout time.Duration
	// maxBytes is this call's download size limit; zero is MaxBytes.
	maxBytes int64
	// now reads the clock for the step's time budget.
	now func() time.Time
}

func NewClient(client *http.Client) *Client {
	if client == nil {
		client = &http.Client{}
	}
	copy := *client
	copy.Timeout = 10 * time.Second
	copy.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	video := copy
	video.Timeout = 0
	return &Client{http: &copy, videoHTTP: &video, now: time.Now}
}
func AllowedURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	// X media, YouTube thumbnails, Bilibili covers (i0.hdslb.com and its
	// numbered siblings), each on a real subdomain of its CDN, and niconico
	// thumbnails on their one host.
	if !(host == "pbs.twimg.com" || strings.HasSuffix(host, ".twimg.com") || strings.HasSuffix(host, ".ytimg.com") || strings.HasSuffix(host, ".hdslb.com") || host == NiconicoThumbnailHost) {
		return false
	}
	for key := range u.Query() {
		key = strings.ToLower(key)
		for _, word := range []string{"password", "secret", "token", "api_key", "apikey", "auth"} {
			if strings.Contains(key, word) {
				return false
			}
		}
	}
	return true
}
func (c *Client) Fetch(ctx context.Context, raw string) (Download, error) {
	return c.fetch(ctx, raw, "", "")
}

// fetch sends the stored validators so an unchanged file costs a 304.
func (c *Client) fetch(ctx context.Context, raw, etag, lastModified string) (Download, error) {
	out := Download{}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for redirects := 0; redirects <= 3; redirects++ {
		if !AllowedURL(raw) {
			return out, &Error{"media_destination_rejected"}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
		if err != nil {
			return out, &Error{"media_destination_rejected"}
		}
		req.Header.Set("Accept", "image/avif,image/webp,image/png,image/jpeg,image/gif")
		req.Header.Set("User-Agent", "kano-navi-go/media-cache")
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		if lastModified != "" {
			req.Header.Set("If-Modified-Since", lastModified)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return out, &Error{"media_timeout"}
			}
			return out, &Error{"media_unavailable"}
		}
		if resp.StatusCode == http.StatusNotModified && (etag != "" || lastModified != "") {
			resp.Body.Close()
			return Download{NotModified: true}, nil
		}
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			resp.Body.Close()
			location := resp.Header.Get("Location")
			target, e := req.URL.Parse(location)
			if redirects == 3 || location == "" || e != nil {
				return out, &Error{"media_redirect_rejected"}
			}
			raw = target.String()
			continue
		}
		defer resp.Body.Close()
		if resp.StatusCode == 404 || resp.StatusCode == 410 {
			return out, &Error{"media_missing"}
		}
		if resp.StatusCode == http.StatusTooManyRequests {
			return out, &Error{"media_rate_limited"}
		}
		if resp.StatusCode >= 500 {
			return out, &Error{"media_unavailable"}
		}
		if resp.StatusCode != 200 {
			return out, &Error{"media_http_error"}
		}
		limit := c.limit()
		if resp.ContentLength > limit {
			return out, &Error{"media_response_oversized"}
		}
		content, e := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if e != nil {
			return out, &Error{"media_body_unavailable"}
		}
		if int64(len(content)) > limit {
			return out, &Error{"media_response_oversized"}
		}
		actual := mediaformat.Sniff(content)
		declared, _, e := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		if actual == "" || (e == nil && mediaformat.Extension(declared) != "" && actual != declared) {
			return out, &Error{"media_invalid_image"}
		}
		return Download{Content: content, MIME: actual, ETag: resp.Header.Get("ETag"), LastModified: resp.Header.Get("Last-Modified")}, nil
	}
	return out, &Error{"media_redirect_rejected"}
}

// limit is the largest response body the client reads.
func (c *Client) limit() int64 {
	if c.maxBytes > 0 {
		return c.maxBytes
	}
	return MaxBytes
}

// thumbnailPath matches YouTube's fixed-size thumbnail files.
var thumbnailPath = regexp.MustCompile(`^/(vi|vi_webp)/([A-Za-z0-9_-]{11})/(maxresdefault|sddefault|hqdefault)(_live)?\.(jpg|webp)$`)

// thumbnailSizes is YouTube's size order; hqdefault exists for every video,
// while the larger files are generated only for some.
var thumbnailSizes = []string{"maxresdefault", "sddefault", "hqdefault"}

// thumbnailWidths are the widths of YouTube's fixed sizes.
var thumbnailWidths = map[string]int{"maxresdefault": 1280, "sddefault": 640, "hqdefault": 480}

// thumbnailSize names the fixed size of a YouTube thumbnail URL; "" for
// any other URL.
func thumbnailSize(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || !strings.HasSuffix(strings.ToLower(u.Hostname()), ".ytimg.com") {
		return ""
	}
	if m := thumbnailPath.FindStringSubmatch(u.Path); m != nil {
		return m[3]
	}
	return ""
}

// NiconicoThumbnailHost serves niconico video thumbnails.
const NiconicoThumbnailHost = "nicovideo.cdn.nimg.jp"

// niconicoLarge matches a niconico thumbnail's large (.L) size, which only
// newer videos have.
var niconicoLarge = regexp.MustCompile(`^/thumbnails/[0-9]+/[0-9]+(?:\.[0-9]+)?\.L$`)

// ThumbnailFallbacks lists the smaller variants of a thumbnail URL to try, in
// order, when that size was never generated: YouTube's smaller sizes (a live
// variant ends with the plain hqdefault.jpg, which outlives the stream) and
// the plain size of a niconico large thumbnail. Other URLs have none.
func ThumbnailFallbacks(raw string) []string {
	u, err := url.Parse(raw)
	if err == nil && strings.ToLower(u.Hostname()) == NiconicoThumbnailHost && u.RawQuery == "" && niconicoLarge.MatchString(u.Path) {
		return []string{"https://" + NiconicoThumbnailHost + strings.TrimSuffix(u.Path, ".L")}
	}
	if err != nil || !strings.HasSuffix(strings.ToLower(u.Hostname()), ".ytimg.com") {
		return nil
	}
	m := thumbnailPath.FindStringSubmatch(u.Path)
	if m == nil {
		return nil
	}
	dir, id, size, live, ext := m[1], m[2], m[3], m[4], m[5]
	base := "https://" + u.Host + "/"
	out := []string{}
	smaller := false
	for _, candidate := range thumbnailSizes {
		if smaller {
			out = append(out, base+dir+"/"+id+"/"+candidate+live+"."+ext)
		}
		smaller = smaller || candidate == size
	}
	if live != "" {
		out = append(out, base+"vi/"+id+"/hqdefault.jpg")
	}
	return out
}

// ThumbnailUpgrades lists the larger sizes of a YouTube thumbnail URL to try,
// largest first, before the URL itself: a feed or an API answer can name
// hqdefault or sddefault for a video that also has a larger file. Other URLs
// have none.
func ThumbnailUpgrades(raw string) []string {
	u, err := url.Parse(raw)
	if err != nil || !strings.HasSuffix(strings.ToLower(u.Hostname()), ".ytimg.com") {
		return nil
	}
	m := thumbnailPath.FindStringSubmatch(u.Path)
	if m == nil {
		return nil
	}
	dir, id, size, live, ext := m[1], m[2], m[3], m[4], m[5]
	out := []string{}
	for _, candidate := range thumbnailSizes {
		if candidate == size {
			break
		}
		out = append(out, "https://"+u.Host+"/"+dir+"/"+id+"/"+candidate+live+"."+ext)
	}
	return out
}

// fetchAsset requests the larger sizes of a YouTube thumbnail, then the asset
// itself and, while YouTube or niconico reports a size as missing, the next
// smaller one; the first file served wins. A larger size that fails for good
// (a rejected redirect, an invalid or oversized file) is skipped too, while a
// transient failure ends the attempt so the cached file is not replaced by a
// smaller one. The bytes stay under the original URL, so a later
// revalidation picks up the larger size once YouTube generates it. The
// cached file's validators go only to the URL it came from: by its width for
// a YouTube size, else the asset's own URL and its smaller sizes.
func (c *Client) fetchAsset(ctx context.Context, asset sqlite.PendingMedia) (Download, error) {
	upgrades := ThumbnailUpgrades(asset.SourceURL)
	candidates := append(upgrades, asset.SourceURL)
	candidates = append(candidates, ThumbnailFallbacks(asset.SourceURL)...)
	var d Download
	var err error
	for i, next := range candidates {
		if i > 0 && !tryNext(err, i-1 < len(upgrades)) {
			break
		}
		etag, modified := "", ""
		if cachedFrom(next, i < len(upgrades), asset.Width) {
			etag, modified = asset.ETag, asset.LastModified
		}
		d, err = c.fetch(ctx, next, etag, modified)
	}
	return d, err
}

// tryNext reports whether the failure of a candidate moves on to the next:
// a missing size always does, and a larger size's lasting failure does.
func tryNext(err error, upgrade bool) bool {
	var e *Error
	if !errors.As(err, &e) {
		return false
	}
	return e.Code == "media_missing" || upgrade && !sqlite.MediaRetryable(e.Code)
}

// cachedFrom reports whether the cached file may have come from candidate,
// so its validators can be sent there: the YouTube size of the cached width
// when that is known, else any URL but a larger size.
func cachedFrom(candidate string, upgrade bool, width int) bool {
	if size := thumbnailSize(candidate); width > 0 && size != "" {
		return thumbnailWidths[size] == width
	}
	return !upgrade
}

// Measured counts ready files cached before dimension probing whose width and
// height were filled by this run, and Resized the ready images whose smaller
// copies it made. Remaining counts never-checked assets left
// queued when the step ended, and Stopped names the bound that ended it with
// work possibly left (empty when the queue ran dry).
type Summary struct {
	Attempted, Ready, Unchanged, Missing, Failed, Measured, Remaining, Resized int
	Stopped                                                                    string
}

// Bounds limit one media step: Batch assets are claimed per queue read, at
// most Files are attempted, and no new file starts after Budget. Then at most
// Variants ready images get their smaller copies, none started after
// VariantBudget; zero Variants makes none. MaxBytes is the largest file
// downloaded, the operator's setting; zero is MaxBytes.
type Bounds struct {
	Batch, Files, Variants int
	Budget, VariantBudget  time.Duration
	MaxBytes               int64
}

// StepBounds drain a large backlog, such as a history window's images, over a
// few runs while leaving the run time the later steps need.
var StepBounds = Bounds{Batch: 20, Files: 500, Budget: 5 * time.Minute, Variants: 100, VariantBudget: 2 * time.Minute}

// Stop reasons recorded in Summary.Stopped.
const (
	StoppedFileCap     = "media_file_cap"
	StoppedTimeBudget  = "media_time_budget"
	StoppedRateLimited = "media_rate_limited"
	StoppedNoProgress  = "media_no_progress"
)

// measureBatch bounds how many older files one media step measures.
const measureBatch = 50

// DownloadPending reads the queue in batches until it is empty or a bound
// stops it. Each asset is attempted at most once per call, so an asset that
// stays queued (a failed write, a clock skew) cannot loop; a batch with
// nothing new ends the call. A 429 ends it at once rather than spending the
// rest of the batch against a rate limit.
func (c *Client) DownloadPending(ctx context.Context, store *sqlite.Store, bounds Bounds) (Summary, error) {
	out := Summary{}
	if bounds.Batch < 1 || bounds.Files < 1 || bounds.MaxBytes < 0 {
		return out, errors.New("media_bounds_invalid")
	}
	if bounds.MaxBytes > 0 {
		run := *c
		run.maxBytes = bounds.MaxBytes
		c = &run
	}
	deadline := c.now().Add(bounds.Budget)
	tried := map[string]bool{}
drain:
	for {
		if out.Attempted >= bounds.Files {
			out.Stopped = StoppedFileCap
			break
		}
		assets, err := store.PendingMedia(ctx, min(bounds.Batch, bounds.Files-out.Attempted))
		if err != nil {
			return out, err
		}
		if len(assets) == 0 {
			break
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
			code, err := c.downloadAsset(ctx, store, asset, &out)
			if err != nil {
				return out, err
			}
			if code == "media_rate_limited" {
				out.Stopped = StoppedRateLimited
				break drain
			}
		}
		if !progressed {
			out.Stopped = StoppedNoProgress
			break
		}
	}
	// Newly ready images get their copies first; older ones without copies
	// follow within the same bounds, so requests never decode.
	if bounds.Variants > 0 {
		resized, err := variants.Make(ctx, store, variants.Roots{}, variants.Media, variants.Bounds{Files: bounds.Variants, Budget: bounds.VariantBudget, Now: c.now})
		if err != nil {
			return out, err
		}
		out.Resized = resized.Made + resized.Kept
	}
	measured, err := store.MeasureMediaDimensions(ctx, measureBatch)
	if err != nil {
		return out, err
	}
	out.Measured = measured
	if out.Remaining, err = store.RemainingMedia(ctx); err != nil {
		return out, err
	}
	return out, nil
}

// downloadAsset fetches and records one asset, counting it in out, and
// returns the failure code ("" when it is ready or unchanged).
func (c *Client) downloadAsset(ctx context.Context, store *sqlite.Store, asset sqlite.PendingMedia, out *Summary) (string, error) {
	d, err := c.fetchAsset(ctx, asset)
	if err == nil && d.NotModified {
		if err = store.MarkMediaUnchanged(ctx, asset); err != nil {
			return "", err
		}
		out.Attempted++
		out.Unchanged++
		return "", nil
	}
	status, code := "ready", ""
	if err != nil {
		status = "failed"
		code = "media_unavailable"
		var e *Error
		if errors.As(err, &e) {
			code = e.Code
		}
		if code == "media_missing" {
			status = "missing"
		}
	}
	if err = store.SaveMediaDownload(ctx, asset, d.Content, d.MIME, d.ETag, d.LastModified, status, code); err != nil {
		if status != "ready" {
			return "", err
		}
		// The downloaded bytes could not be published. The asset records a
		// retryable failure and the step goes on with the rest; a store that
		// cannot record even that, such as a lost lease, ends the step.
		status, code = "failed", "media_write_failed"
		if err = store.SaveMediaDownload(ctx, asset, nil, "", "", "", status, code); err != nil {
			return "", err
		}
	}
	out.Attempted++
	switch status {
	case "ready":
		out.Ready++
	case "missing":
		out.Missing++
	default:
		out.Failed++
	}
	return code, nil
}
