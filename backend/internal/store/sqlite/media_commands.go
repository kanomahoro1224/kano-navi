package sqlite

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/yexca/kano-navi/backend/internal/digest"
	"github.com/yexca/kano-navi/backend/internal/mediaformat"
)

// PendingMedia is an image the media step requests. ETag and LastModified are
// set only for a ready file that is being revalidated.
// PendingMedia is one asset to download or revalidate. ETag, LastModified
// and Width describe the cached file of a ready asset (empty or 0 otherwise).
type PendingMedia struct {
	ID, Source, SourceURL, ETag, LastModified string
	Width                                     int
}

const (
	// mediaRecheckAfter spaces retries of a transient failure and
	// revalidations of a thumbnail that may still be replaced.
	mediaRecheckAfter = 30 * time.Minute
	// mediaLiveWindow is how long after its start or publication a video's
	// thumbnail is revalidated; an upcoming stream's is revalidated until then.
	mediaLiveWindow = 24 * time.Hour
	// mediaUpgradeAfter is the shortest spacing of the checks of a YouTube
	// thumbnail cached narrower than maxresdefault for a larger size YouTube
	// may have; the spacing grows with the file's age.
	mediaUpgradeAfter = 30 * 24 * time.Hour
	// youtubeMaxresWidth is the width of a maxresdefault thumbnail.
	youtubeMaxresWidth = 1280
)

// retryableMediaErrors are the download failures retried with backoff.
const retryableMediaErrors = `('media_timeout','media_unavailable','media_http_error','media_body_unavailable','media_rate_limited','media_write_failed','media_missing')`

func (s *Store) PendingMedia(ctx context.Context, limit int) ([]PendingMedia, error) {
	if s == nil || !s.workflowWritable {
		return nil, ErrSourceWrite
	}
	if limit < 1 || limit > 100 {
		return nil, ErrSourceWrite
	}
	now := time.Now()
	recheck, live := workflowTime(now.Add(-mediaRecheckAfter)), workflowTime(now.Add(-mediaLiveWindow))
	// Never-checked assets come first, newest owner first, so the latest video
	// or post the board shows is not left behind by a same-sync tie on
	// created_at. Each owner lookup is a primary-key probe via media_links_media_idx.
	// Transient download failures are retried, and a ready YouTube thumbnail of
	// an upcoming or recent video is revalidated because its URL stays the same
	// when the creator replaces the image. So is the thumbnail of any video
	// whose watch page was read after the file was last checked: a follow-up
	// check or an operator's refresh request. A ready thumbnail whose last
	// revalidation failed with a code that is not retried waits for such a
	// watch-page read, never for the timer, so one bad answer cannot stop its
	// checks for good. A linked YouTube fixed-size thumbnail whose cached file
	// is narrower than maxresdefault is checked for the larger size the
	// downloader asks for first: 30 days after its last check, or as long
	// after it as the file had been cached by then, so the checks of a video
	// YouTube never made a larger size for grow rarer.
	rows, err := s.db.QueryContext(ctx, `SELECT id,source,source_url,etag,last_modified,width FROM (
		SELECT a.id,a.source,a.source_url,a.last_checked_at,a.created_at,
		CASE WHEN a.status='ready' THEN COALESCE(a.etag,'') ELSE '' END AS etag,
		CASE WHEN a.status='ready' THEN COALESCE(a.last_modified,'') ELSE '' END AS last_modified,
		CASE WHEN a.status='ready' THEN COALESCE(a.width,0) ELSE 0 END AS width,(
			SELECT MAX(COALESCE(
				(SELECT julianday(COALESCE(v.scheduled_at,v.published_at)) FROM videos v WHERE ml.owner_type='video' AND v.id=ml.owner_id),
				(SELECT julianday(p.published_at) FROM posts p WHERE ml.owner_type='post' AND p.id=ml.owner_id),
				(SELECT julianday(p.published_at) FROM posts p WHERE ml.owner_type='asset' AND ml.owner_id GLOB 'schedule-x-*' AND p.id=substr(ml.owner_id,12)),
				(SELECT julianday(COALESCE(xs.reposted_at,xs.published_at)) FROM x_statuses xs WHERE ml.owner_type='x_status' AND xs.id=ml.owner_id)
			)) FROM media_links ml WHERE ml.media_id=a.id
		) AS owner_instant
		FROM media_assets a WHERE a.source IN('x','youtube','bilibili','niconico') AND length(a.id)=64 AND a.id NOT GLOB '*[^a-f0-9]*' AND (
			a.status='pending'
			OR (a.status IN('failed','missing','ready') AND a.last_error IN`+retryableMediaErrors+`
				AND CASE WHEN a.next_retry_at IS NOT NULL THEN julianday(a.next_retry_at)<=julianday(?)
					ELSE COALESCE(julianday(a.last_checked_at),julianday(a.created_at),0)<=julianday(CASE WHEN a.last_error IN('media_missing','media_http_error') THEN ? ELSE ? END) END
				AND NOT (a.status='missing' AND EXISTS (SELECT 1 FROM media_links ml WHERE ml.media_id=a.id AND ml.owner_type='work-video')
					AND NOT EXISTS (SELECT 1 FROM media_links ml WHERE ml.media_id=a.id AND ml.owner_type<>'work-video')))
			OR (a.status='ready' AND a.last_error IS NULL AND a.source='youtube' AND julianday(COALESCE(a.last_checked_at,a.fetched_at,a.created_at))<=julianday(?)
				AND EXISTS (SELECT 1 FROM media_links ml JOIN videos v ON v.id=ml.owner_id WHERE ml.media_id=a.id AND ml.owner_type='video' AND ml.role='thumbnail'
					AND (v.is_upcoming=1 OR julianday(COALESCE(v.scheduled_at,v.published_at))>=julianday(?))))
			OR (a.status='ready' AND (a.last_error IS NULL OR a.last_error NOT IN`+retryableMediaErrors+`) AND a.source='youtube'
				AND EXISTS (SELECT 1 FROM media_links ml JOIN videos v ON v.id=ml.owner_id WHERE ml.media_id=a.id AND ml.owner_type='video' AND ml.role='thumbnail'
					AND julianday(v.live_checked_at)>julianday(COALESCE(a.last_checked_at,a.fetched_at,a.created_at))))
			OR (a.status='ready' AND a.last_error IS NULL AND a.source='youtube' AND a.width>0 AND a.width<?
				AND (a.source_url GLOB '*/maxresdefault*' OR a.source_url GLOB '*/sddefault*' OR a.source_url GLOB '*/hqdefault*')
				AND julianday(?)-julianday(COALESCE(a.last_checked_at,a.fetched_at,a.created_at))
					>=MAX(?,julianday(COALESCE(a.last_checked_at,a.fetched_at,a.created_at))-julianday(a.created_at))
				AND EXISTS (SELECT 1 FROM media_links ml WHERE ml.media_id=a.id))
		)
	) ORDER BY last_checked_at IS NOT NULL,COALESCE(owner_instant,0) DESC,COALESCE(last_checked_at,created_at),id LIMIT ?`, workflowTime(now), workflowTime(now.Add(-24*time.Hour)), recheck, recheck, live, youtubeMaxresWidth, workflowTime(now), mediaUpgradeAfter.Hours()/24, limit)
	if err != nil {
		return nil, ErrSourceWrite
	}
	defer rows.Close()
	out := []PendingMedia{}
	for rows.Next() {
		var a PendingMedia
		if rows.Scan(&a.ID, &a.Source, &a.SourceURL, &a.ETag, &a.LastModified, &a.Width) != nil {
			return nil, ErrSourceWrite
		}
		out = append(out, a)
	}
	if rows.Err() != nil {
		return nil, ErrSourceWrite
	}
	return out, nil
}

// RemainingMedia counts the assets PendingMedia would claim that were never
// checked: images discovered but not yet downloaded. Due retries and
// revalidations are not counted.
func (s *Store) RemainingMedia(ctx context.Context) (int, error) {
	if s == nil || !s.workflowWritable {
		return 0, ErrSourceWrite
	}
	var count int
	if s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_assets a WHERE a.source IN('x','youtube','bilibili','niconico') AND length(a.id)=64 AND a.id NOT GLOB '*[^a-f0-9]*' AND a.status='pending' AND a.last_checked_at IS NULL`).Scan(&count) != nil {
		return 0, ErrSourceWrite
	}
	return count, nil
}

// Successful writes publish an immutable content-addressed file and metadata
// under the same source lease. Failures retain a previously ready snapshot.
// An X video file's failure is recorded here too; its bytes are written by
// SaveVideoFile.
func (s *Store) SaveMediaDownload(ctx context.Context, asset PendingMedia, content []byte, mime, etag, lastModified, status, code string) error {
	video := asset.Source == mediaSourceXVideo && status != "ready"
	if s == nil || !s.workflowWritable || !safeHash(asset.ID) || !(cachedMediaSource(asset.Source) || video) {
		return ErrSourceWrite
	}
	if status != "ready" && status != "failed" && status != "missing" {
		return ErrSourceWrite
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ErrSourceWrite
	}
	defer tx.Rollback()
	if err = fenceSourceWrite(ctx, tx); err != nil {
		return err
	}
	instant := time.Now()
	now := workflowTime(instant)
	if status != "ready" {
		var attempts int
		if err = tx.QueryRowContext(ctx, `SELECT retry_attempts FROM media_assets WHERE id=? AND source_url=?`, asset.ID, asset.SourceURL).Scan(&attempts); err != nil {
			return ErrSourceWrite
		}
		attempts = min(max(attempts, 0), 11) + 1
		var retryAt any
		if delay := mediaRetryDelay(code, attempts); delay > 0 {
			retryAt = workflowTime(instant.Add(delay))
		}
		_, err = tx.ExecContext(ctx, `UPDATE media_assets SET status=CASE WHEN status='ready' THEN status ELSE ? END,last_error=?,last_checked_at=?,updated_at=?,retry_attempts=?,next_retry_at=? WHERE id=? AND source_url=?`, status, code, now, now, attempts, retryAt, asset.ID, asset.SourceURL)
	} else {
		if len(content) == 0 || len(content) > maxCachedMediaBytes || mediaformat.Sniff(content) != mime || mediaformat.Extension(mime) == "" {
			return ErrSourceWrite
		}
		hash := digest.SHA256Hex(content)
		relative := asset.Source + "/sha256/" + hash[:2] + "/" + hash + "." + mediaformat.Extension(mime)
		root, e := os.OpenRoot(s.dataRoot)
		if e != nil {
			return ErrSourceWrite
		}
		defer root.Close()
		dir := filepath.Dir(filepath.FromSlash(relative))
		if root.MkdirAll(dir, 0755) != nil {
			return ErrSourceWrite
		}
		// Root operations confine all resolution (including symlink races) to
		// data/. A temporary file in the target directory is atomically renamed.
		b := make([]byte, 16)
		if _, e = rand.Read(b); e != nil {
			return ErrSourceWrite
		}
		temp := filepath.Join(dir, ".download-"+hex.EncodeToString(b))
		f, e := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return ErrSourceWrite
		}
		defer root.Remove(temp)
		_, writeErr := f.Write(content)
		syncErr := f.Sync()
		closeErr := f.Close()
		if writeErr != nil || syncErr != nil || closeErr != nil {
			return ErrSourceWrite
		}
		// An existing immutable file is reusable only after its hash agrees.
		// The content address is authoritative: any other file there, such as
		// a truncated or corrupt one, is replaced by the verified bytes.
		reusable := false
		if existing, e := root.Open(filepath.FromSlash(relative)); e == nil {
			info, statErr := existing.Stat()
			var actual []byte
			if statErr == nil && info.Mode().IsRegular() && info.Size() == int64(len(content)) {
				actual, _ = io.ReadAll(io.LimitReader(existing, maxCachedMediaBytes+1))
			}
			existing.Close()
			reusable = digest.SHA256Hex(actual) == hash
		}
		if !reusable && root.Rename(temp, filepath.FromSlash(relative)) != nil {
			return ErrSourceWrite
		}
		// The file now holds hash, so serving it needs no second read.
		s.rememberMediaFile(relative, hash)
		// A revalidation that downloads the same bytes changes nothing the board
		// shows, so only a new version advances the revision.
		var previous string
		if err = tx.QueryRowContext(ctx, `SELECT CASE WHEN status='ready' THEN COALESCE(sha256,'') ELSE '' END FROM media_assets WHERE id=? AND source_url=?`, asset.ID, asset.SourceURL).Scan(&previous); err != nil {
			return ErrSourceWrite
		}
		// The replaced file stays in the cache as a version an operator can
		// pin, and each video that showed it records it as history.
		if previous != "" && previous != hash {
			if err = recordMediaVersion(ctx, tx, asset.ID, now); err != nil {
				return ErrSourceWrite
			}
		}
		width, height := probedDimensions(content)
		_, err = tx.ExecContext(ctx, `UPDATE media_assets SET status='ready',cache_path=?,mime_type=?,byte_size=?,sha256=?,width=?,height=?,etag=?,last_modified=?,last_error=NULL,retry_attempts=0,next_retry_at=NULL,fetched_at=?,last_checked_at=?,updated_at=? WHERE id=? AND source_url=?`, relative, mime, len(content), hash, width, height, nullable(etag), nullable(lastModified), now, now, now, asset.ID, asset.SourceURL)
		var promoted bool
		if err == nil {
			promoted, err = syncAccountAvatarFromMediaAssetTx(ctx, tx, asset.ID, relative, mime, int64(len(content)), hash, width, height, now, "")
		}
		if err == nil && (previous != hash || promoted) {
			err = bumpRevision(ctx, tx, now)
		}
	}
	if err == nil && status != "ready" {
		err = failAccountAvatarFromMediaAssetTx(ctx, tx, asset.ID, code, now)
	}
	if err != nil || tx.Commit() != nil {
		return ErrSourceWrite
	}
	return nil
}

// MarkMediaUnchanged records a revalidation the server answered with 304: the
// ready file stays current and the check time moves on.
func (s *Store) MarkMediaUnchanged(ctx context.Context, asset PendingMedia) error {
	if s == nil || !s.workflowWritable || !safeHash(asset.ID) {
		return ErrSourceWrite
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ErrSourceWrite
	}
	defer tx.Rollback()
	if err = fenceSourceWrite(ctx, tx); err != nil {
		return err
	}
	now := workflowTime(time.Now())
	if _, err = tx.ExecContext(ctx, `UPDATE media_assets SET last_error=NULL,retry_attempts=0,next_retry_at=NULL,last_checked_at=?,updated_at=? WHERE id=? AND source_url=? AND status='ready'`, now, now, asset.ID, asset.SourceURL); err != nil || tx.Commit() != nil {
		return ErrSourceWrite
	}
	return nil
}

// probedDimensions reads the image header. A header that cannot be read
// stores 0×0, so the backfill does not try it again; reads treat 0 as unknown.
func probedDimensions(content []byte) (int, int) {
	width, height, ok := mediaformat.Dimensions(content)
	if !ok {
		return 0, 0
	}
	return width, height
}

// MeasureMediaDimensions fills width and height for ready files cached before
// dimensions were probed, a bounded batch per call. It reads each contained
// file's header only and returns how many rows it measured.
func (s *Store) MeasureMediaDimensions(ctx context.Context, limit int) (int, error) {
	if s == nil || !s.workflowWritable || limit < 1 || limit > 200 {
		return 0, ErrSourceWrite
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,cache_path,sha256 FROM media_assets WHERE status='ready' AND width IS NULL AND cache_path IS NOT NULL AND sha256 IS NOT NULL ORDER BY updated_at DESC,id LIMIT ?`, limit)
	if err != nil {
		return 0, ErrSourceWrite
	}
	type unmeasured struct{ id, path, hash string }
	pending := []unmeasured{}
	for rows.Next() {
		var item unmeasured
		if rows.Scan(&item.id, &item.path, &item.hash) != nil {
			rows.Close()
			return 0, ErrSourceWrite
		}
		pending = append(pending, item)
	}
	rows.Close()
	if rows.Err() != nil || len(pending) == 0 {
		return 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, ErrSourceWrite
	}
	defer tx.Rollback()
	if err = fenceSourceWrite(ctx, tx); err != nil {
		return 0, err
	}
	now := workflowTime(time.Now())
	measured := 0
	for _, item := range pending {
		width, height := 0, 0
		// A file that is missing or replaced keeps 0×0 like an unreadable
		// header; the dashboard already reports such files as missing.
		if path, pathErr := s.resolveMediaPath(item.path); pathErr == nil {
			if content, _, readErr := readContainedFile(path, maxCachedMediaBytes); readErr == nil {
				if digest.SHA256Hex(content) == item.hash {
					width, height = probedDimensions(content)
				}
			}
		}
		if _, err = tx.ExecContext(ctx, `UPDATE media_assets SET width=?,height=? WHERE id=? AND sha256=? AND width IS NULL`, width, height, item.id, item.hash); err != nil {
			return 0, ErrSourceWrite
		}
		if width > 0 {
			measured++
		}
	}
	if measured > 0 {
		if err = bumpRevision(ctx, tx, now); err != nil {
			return 0, ErrSourceWrite
		}
	}
	if tx.Commit() != nil {
		return 0, ErrSourceWrite
	}
	return measured, nil
}

// MediaRetryable reports whether a download failure code is retried with
// backoff; unsafe destinations, invalid images and oversized responses are not.
func MediaRetryable(code string) bool { return mediaRetryDelay(code, 1) > 0 }

// Unsafe destinations, invalid images and oversized responses are not retried.
// Missing or forbidden media is checked daily. Transient failures back off from
// the existing recheck interval, with both the delay and attempt count bounded.
func mediaRetryDelay(code string, attempts int) time.Duration {
	switch code {
	case "media_missing", "media_http_error":
		return 24 * time.Hour
	case "media_timeout", "media_unavailable", "media_body_unavailable", "media_rate_limited", "media_write_failed":
		return min(mediaRecheckAfter*time.Duration(1<<min(max(attempts-1, 0), 6)), 24*time.Hour)
	}
	return 0
}
