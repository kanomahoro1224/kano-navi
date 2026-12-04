package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"time"

	xsource "github.com/yexca/kano-navi/backend/internal/source/x"
)

// The maintainer's kano_official collection keeps the reference X archive
// (posts/posts.sqlite). Its reposts table records each own account's repost
// by the repost itself: the account, the reposted status, the repost's own
// status ID and time, and whether the account reposted its own post (a self
// repost). Timelines stop listing old reposts, so the archive is the only
// source of most self reposts; `kano-go x-archive reposts` imports them.

// ArchiveRepost is one repost the archive records.
type ArchiveRepost struct {
	// Account is the reposting own account, as the archive spells it.
	Account string
	// StatusID is the reposted status; Author is its author.
	StatusID string
	Author   string
	// RetweetID is the repost's own status ID, empty when unknown.
	RetweetID string
	// RepostedAt is the archive's repost time, used only without RetweetID.
	RepostedAt string
	// Self marks a repost of the account's own post.
	Self bool
}

// ArchiveRepostsResult counts what an import did, or would do. Skipped
// counts the reposts left out by reason: "invalid" (an ID or account the
// board cannot use), "undated", "external" (another author's status, which
// needs the status pool), "status_missing" (no stored own post under the
// status ID) and "other_account" (the stored post is another account's).
type ArchiveRepostsResult struct {
	Added        int
	Updated      int
	Known        int
	PostsRetired int
	Skipped      map[string]int
}

// ErrArchiveReposts reports an archive whose reposts cannot be read.
var ErrArchiveReposts = errors.New("archive reposts unreadable")

// ReadArchiveReposts reads every X repost of the archive at path, opened read
// only, oldest record first.
func ReadArchiveReposts(ctx context.Context, path string) ([]ArchiveRepost, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, ErrArchiveReposts
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(abs)+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, ErrArchiveReposts
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT account_handle, status_id, COALESCE(author_handle,''), COALESCE(retweet_id,''),
		COALESCE(reposted_at,''), is_self FROM reposts WHERE source='x' ORDER BY id`)
	if err != nil {
		return nil, ErrArchiveReposts
	}
	defer rows.Close()
	out := []ArchiveRepost{}
	for rows.Next() {
		var r ArchiveRepost
		var self int
		if err = rows.Scan(&r.Account, &r.StatusID, &r.Author, &r.RetweetID, &r.RepostedAt, &self); err != nil {
			return nil, ErrArchiveReposts
		}
		r.Self = self != 0
		out = append(out, r)
	}
	if rows.Err() != nil {
		return nil, ErrArchiveReposts
	}
	return out, nil
}

// ImportArchiveReposts records the archive's self reposts in one transaction:
// each becomes an x_reposts row of its account, dated by the repost's own
// status ID, and that ID joins x_repost_ids, so synchronization never stores
// it as a post; a post already stored under it is soft-deleted as a repost
// sighting would (see removeRepostPost). The reposted status is the
// account's stored post, which the archive's repost items show (see
// loadOwnStatuses). A known repost only gains the identity and time it
// lacked. dryRun counts what the import would do and writes nothing.
func (s *Store) ImportArchiveReposts(ctx context.Context, reposts []ArchiveRepost, dryRun bool) (ArchiveRepostsResult, error) {
	out := ArchiveRepostsResult{Skipped: map[string]int{}}
	if s == nil || s.db == nil || !s.workflowWritable {
		return out, ErrSourceWrite
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, ErrSourceWrite
	}
	defer tx.Rollback()
	now := workflowTime(time.Now())
	for _, r := range reposts {
		account := strings.ToLower(r.Account)
		if !accountPattern.MatchString(account) || !quoteIDPattern.MatchString(r.StatusID) {
			out.Skipped["invalid"]++
			continue
		}
		retweet := ""
		if quoteIDPattern.MatchString(r.RetweetID) && r.RetweetID != r.StatusID {
			retweet = r.RetweetID
		}
		repostedAt := ""
		if retweet != "" {
			repostedAt = xsource.SnowflakeTime(retweet)
		} else if at, parseErr := time.Parse(time.RFC3339Nano, r.RepostedAt); parseErr == nil {
			repostedAt = workflowTime(at)
		}
		if repostedAt == "" {
			out.Skipped["undated"]++
			continue
		}
		if !r.Self {
			out.Skipped["external"]++
			continue
		}
		var owner string
		err = tx.QueryRowContext(ctx, `SELECT account_handle FROM posts WHERE id=? AND source='x' AND promoted_at IS NULL AND deleted_at IS NULL`, r.StatusID).Scan(&owner)
		if errors.Is(err, sql.ErrNoRows) {
			out.Skipped["status_missing"]++
			continue
		}
		if err != nil {
			return out, ErrSourceWrite
		}
		if !strings.EqualFold(owner, account) {
			out.Skipped["other_account"]++
			continue
		}
		known, err := rowExists(ctx, tx, `SELECT 1 FROM x_reposts WHERE status_id=? AND account_handle=?`, r.StatusID, account)
		if err != nil {
			return out, ErrSourceWrite
		}
		if !known {
			if _, err = tx.ExecContext(ctx, `INSERT INTO x_reposts(status_id,account_handle,author_handle,retweet_id,first_seen_at,reposted_at) VALUES(?,?,?,?,?,?)`,
				r.StatusID, account, owner, nullable(retweet), now, repostedAt); err != nil {
				return out, ErrSourceWrite
			}
			out.Added++
		} else {
			// A sighting's own identity and time stay; the archive fills in
			// only what is missing, and its repost ID dates a row that had none.
			res, err := tx.ExecContext(ctx, `UPDATE x_reposts SET author_handle=COALESCE(author_handle,?),
					reposted_at=CASE WHEN retweet_id IS NULL AND ? IS NOT NULL THEN ? ELSE COALESCE(reposted_at,?) END,
					retweet_id=COALESCE(retweet_id,?)
				WHERE status_id=? AND account_handle=? AND (author_handle IS NULL OR reposted_at IS NULL OR (retweet_id IS NULL AND ? IS NOT NULL))`,
				owner, nullable(retweet), repostedAt, repostedAt, nullable(retweet), r.StatusID, account, nullable(retweet))
			if err != nil {
				return out, ErrSourceWrite
			}
			if n, _ := res.RowsAffected(); n > 0 {
				out.Updated++
			} else {
				out.Known++
			}
		}
		if retweet == "" {
			continue
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO x_repost_ids(retweet_id,status_id,account_handle,first_seen_at) VALUES(?,?,?,?)
			ON CONFLICT(retweet_id) DO NOTHING`, retweet, r.StatusID, account, now); err != nil {
			return out, ErrSourceWrite
		}
		retired, err := removeRepostPost(ctx, tx, retweet, account, now)
		if err != nil {
			return out, ErrSourceWrite
		}
		if retired {
			out.PostsRetired++
		}
	}
	if out.Added+out.Updated+out.PostsRetired > 0 {
		if err = bumpRevision(ctx, tx, now); err != nil {
			return out, ErrSourceWrite
		}
	}
	if dryRun {
		return out, nil
	}
	if tx.Commit() != nil {
		return out, ErrSourceWrite
	}
	return out, nil
}
