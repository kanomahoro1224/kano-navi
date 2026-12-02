package sqlite

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

// An X video's or GIF's MP4 file (an x-video asset, see x_video.go) is
// downloaded by the media step's video pass, streamed to disk rather than
// read into memory, under the operator's largest video setting. It is
// stored in the x namespace (x/sha256/<first-two>/<hash>.mp4) and served
// as video/mp4. A file is downloaded once and never revalidated: X never
// changes the bytes behind a video's address.

// MediaVideoMaxMegabytesLimit is the highest video download size limit an
// operator can set, in MiB, and the bound the cache serves a video within.
const MediaVideoMaxMegabytesLimit = 1024

const (
	maxCachedVideoBytes = MediaVideoMaxMegabytesLimit << 20
	mediaVideoMIME      = "video/mp4"
)

// Errors SaveVideoFile reports about the body it read; the downloader turns
// them into failure codes.
var (
	// ErrVideoFileTooLarge: the body is longer than the limit.
	ErrVideoFileTooLarge = errors.New("media video too large")
	// ErrVideoFileInvalid: the body is empty or does not start like an MP4 file.
	ErrVideoFileInvalid = errors.New("media video invalid")
	// ErrVideoFileBody: reading the body failed before its end.
	ErrVideoFileBody = errors.New("media video body unavailable")
)

// PendingVideos lists the x-video assets the video pass downloads: never
// checked files and failures whose retry is due, of posts that are not
// deleted or reposted pooled statuses, newest first.
func (s *Store) PendingVideos(ctx context.Context, limit int) ([]PendingMedia, error) {
	if s == nil || !s.workflowWritable || limit < 1 || limit > 100 {
		return nil, ErrSourceWrite
	}
	rows, err := s.db.QueryContext(ctx, `SELECT a.id,a.source,a.source_url FROM media_assets a
		WHERE a.source=? AND length(a.id)=64 AND a.id NOT GLOB '*[^a-f0-9]*' AND (
			a.status='pending'
			OR (a.status IN('failed','missing') AND a.last_error IN`+retryableMediaErrors+`
				AND a.next_retry_at IS NOT NULL AND julianday(a.next_retry_at)<=julianday(?)))
		AND (
			EXISTS (SELECT 1 FROM media_links ml JOIN posts p ON p.id=ml.owner_id
				WHERE ml.media_id=a.id AND ml.owner_type='post' AND ml.role IN(?,?) AND p.deleted_at IS NULL)
			OR EXISTS (SELECT 1 FROM media_links ml JOIN x_statuses xs ON xs.id=ml.owner_id
				WHERE ml.media_id=a.id AND ml.owner_type=? AND ml.role IN(?,?) AND xs.reposted_at IS NOT NULL)
		)
		ORDER BY a.last_checked_at IS NOT NULL,(SELECT MAX(COALESCE(
			(SELECT julianday(p.published_at) FROM posts p WHERE ml.owner_type='post' AND p.id=ml.owner_id),
			(SELECT julianday(COALESCE(xs.reposted_at,xs.published_at)) FROM x_statuses xs WHERE ml.owner_type=? AND xs.id=ml.owner_id)
		)) FROM media_links ml WHERE ml.media_id=a.id) DESC,a.created_at,a.id LIMIT ?`,
		mediaSourceXVideo, workflowTime(time.Now()), rolePostVideo, roleQuoteVideo, mediaOwnerXStatus, roleStatusVideo, roleStatusQuoteVideo, mediaOwnerXStatus, limit)
	if err != nil {
		return nil, ErrSourceWrite
	}
	defer rows.Close()
	out := []PendingMedia{}
	for rows.Next() {
		var a PendingMedia
		if rows.Scan(&a.ID, &a.Source, &a.SourceURL) != nil {
			return nil, ErrSourceWrite
		}
		out = append(out, a)
	}
	if rows.Err() != nil {
		return nil, ErrSourceWrite
	}
	return out, nil
}

// RemainingVideos counts the never-checked files PendingVideos would claim.
func (s *Store) RemainingVideos(ctx context.Context) (int, error) {
	if s == nil || !s.workflowWritable {
		return 0, ErrSourceWrite
	}
	var count int
	if s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_assets a WHERE a.source=? AND a.status='pending' AND a.last_checked_at IS NULL
		AND (
			EXISTS (SELECT 1 FROM media_links ml JOIN posts p ON p.id=ml.owner_id
				WHERE ml.media_id=a.id AND ml.owner_type='post' AND ml.role IN(?,?) AND p.deleted_at IS NULL)
			OR EXISTS (SELECT 1 FROM media_links ml JOIN x_statuses xs ON xs.id=ml.owner_id
				WHERE ml.media_id=a.id AND ml.owner_type=? AND ml.role IN(?,?) AND xs.reposted_at IS NOT NULL)
		)`,
		mediaSourceXVideo, rolePostVideo, roleQuoteVideo, mediaOwnerXStatus, roleStatusVideo, roleStatusQuoteVideo).Scan(&count) != nil {
		return 0, ErrSourceWrite
	}
	return count, nil
}

// SaveVideoFile streams body, at most limit bytes of an MP4 file, into the
// cache at its content address and records the asset ready. A body that is
// too long, not an MP4 file or cut short reports ErrVideoFileTooLarge,
// ErrVideoFileInvalid or ErrVideoFileBody, and writes nothing; the caller records
// the failure with SaveMediaDownload.
func (s *Store) SaveVideoFile(ctx context.Context, asset PendingMedia, body io.Reader, limit int64, etag, lastModified string) error {
	if s == nil || !s.workflowWritable || !safeHash(asset.ID) || asset.Source != mediaSourceXVideo || limit < 1 || limit > maxCachedVideoBytes {
		return ErrSourceWrite
	}
	root, err := os.OpenRoot(s.dataRoot)
	if err != nil {
		return ErrSourceWrite
	}
	defer root.Close()
	dir := filepath.Join("x", "sha256")
	if root.MkdirAll(dir, 0755) != nil {
		return ErrSourceWrite
	}
	b := make([]byte, 16)
	if _, err = rand.Read(b); err != nil {
		return ErrSourceWrite
	}
	// Root operations confine every path, links included, to data/. The
	// temporary file is renamed into place once its bytes are known.
	temp := filepath.Join(dir, ".download-"+hex.EncodeToString(b))
	f, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return ErrSourceWrite
	}
	defer root.Remove(temp)
	hash, size, copyErr := copyVideo(f, body, limit)
	syncErr := f.Sync()
	if closeErr := f.Close(); copyErr == nil && (syncErr != nil || closeErr != nil) {
		copyErr = ErrSourceWrite
	}
	if copyErr != nil {
		return copyErr
	}
	relative := "x/sha256/" + hash[:2] + "/" + hash + ".mp4"
	target := filepath.FromSlash(relative)
	if root.MkdirAll(filepath.Dir(target), 0755) != nil {
		return ErrSourceWrite
	}
	// The content address is authoritative: a file of the same size and hash
	// there is reused, anything else is replaced by the verified bytes.
	if !sameVideoFile(root, target, size, hash) && root.Rename(temp, target) != nil {
		return ErrSourceWrite
	}
	s.rememberMediaFile(relative, hash)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ErrSourceWrite
	}
	defer tx.Rollback()
	if err = fenceSourceWrite(ctx, tx); err != nil {
		return err
	}
	now := workflowTime(time.Now())
	if _, err = tx.ExecContext(ctx, `UPDATE media_assets SET status='ready',cache_path=?,mime_type=?,extension='mp4',byte_size=?,sha256=?,width=0,height=0,etag=?,last_modified=?,last_error=NULL,retry_attempts=0,next_retry_at=NULL,fetched_at=?,last_checked_at=?,updated_at=? WHERE id=? AND source_url=? AND source=?`,
		relative, mediaVideoMIME, size, hash, nullable(etag), nullable(lastModified), now, now, now, asset.ID, asset.SourceURL, mediaSourceXVideo); err != nil {
		return ErrSourceWrite
	}
	if err = bumpRevision(ctx, tx, now); err != nil || tx.Commit() != nil {
		return ErrSourceWrite
	}
	return nil
}

// copyVideo copies at most limit bytes of body to w, checking that it
// starts with an MP4 file's ftyp box, and returns its SHA-256 and length.
func copyVideo(w io.Writer, body io.Reader, limit int64) (string, int64, error) {
	head := make([]byte, 12)
	n, err := io.ReadFull(body, head)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || (err == nil && !IsMP4(head[:n])) {
		return "", 0, ErrVideoFileInvalid
	}
	if err != nil {
		return "", 0, ErrVideoFileBody
	}
	hasher := sha256.New()
	out := io.MultiWriter(w, hasher)
	if _, err = out.Write(head); err != nil {
		return "", 0, ErrSourceWrite
	}
	copied, err := io.Copy(&reportingWriter{out}, io.LimitReader(body, limit-int64(len(head))+1))
	size := int64(len(head)) + copied
	if err != nil {
		var write *writeError
		if errors.As(err, &write) {
			return "", 0, ErrSourceWrite
		}
		return "", 0, ErrVideoFileBody
	}
	if size > limit {
		return "", 0, ErrVideoFileTooLarge
	}
	return hex.EncodeToString(hasher.Sum(nil)), size, nil
}

// reportingWriter marks its writer's failures as writeError, so a failed
// write to the cache is told apart from a failed read of the body.
type reportingWriter struct{ w io.Writer }

func (r *reportingWriter) Write(p []byte) (int, error) {
	n, err := r.w.Write(p)
	if err != nil {
		err = &writeError{err}
	}
	return n, err
}

type writeError struct{ err error }

func (e *writeError) Error() string { return e.err.Error() }

// IsMP4 reports whether head, a file's first bytes, opens with an ISO base
// media file's ftyp box, as an MP4 file does.
func IsMP4(head []byte) bool {
	if len(head) < 12 || string(head[4:8]) != "ftyp" {
		return false
	}
	size := int(head[0])<<24 | int(head[1])<<16 | int(head[2])<<8 | int(head[3])
	return size >= 16
}

// sameVideoFile reports whether the regular file at relative already holds
// size bytes whose SHA-256 is hash.
func sameVideoFile(root *os.Root, relative string, size int64, hash string) bool {
	existing, err := root.Open(relative)
	if err != nil {
		return false
	}
	defer existing.Close()
	info, err := existing.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != size {
		return false
	}
	hasher := sha256.New()
	if _, err = io.Copy(hasher, io.LimitReader(existing, size+1)); err != nil {
		return false
	}
	return hex.EncodeToString(hasher.Sum(nil)) == hash
}
