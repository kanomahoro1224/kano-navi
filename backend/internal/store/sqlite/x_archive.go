package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	xsource "github.com/yexca/kano-navi/backend/internal/source/x"
)

// An earlier third-party import (raw_json.import) filed posts under the own
// accounts that an account export did not list: replies, other authors'
// statuses written as the account's own, and deleted posts. Such a post
// carries upstream_kind unlisted, which keeps it off the public pages, and
// raw_json.import.reconcile records why. A review reads each from X and
// records what it is (ApplyXReconcile). Neither ever writes the operator's
// hidden_at or shown_at.

// Decisions in raw_json.import.reconcile.
const (
	XReconcileHidden = "hidden"
	XReconcileShown  = "shown"
)

// XReconcile is the record of an earlier import's post an export did not
// list: the decision, why (at_reply for wording that opens with another
// account's handle, else unlisted) and when.
type XReconcile struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
	At       string `json:"at"`
	// Outcome is what a review of the status found; empty until reviewed.
	Outcome   string `json:"outcome,omitempty"`
	CheckedAt string `json:"checkedAt,omitempty"`
}

func addXArchiveAccount(ctx context.Context, tx *sql.Tx, account, now string) (bool, error) {
	var value string
	err := tx.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key=?`, XArchiveAccountsSetting).Scan(&value)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, ErrSourceWrite
	}
	accounts := parseAccountList(value)
	for _, known := range accounts {
		if strings.EqualFold(known, account) {
			return false, nil
		}
	}
	encoded, _ := json.Marshal(append(accounts, account))
	if _, err = tx.ExecContext(ctx, `INSERT INTO app_settings(key,value,updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, XArchiveAccountsSetting, string(encoded), now); err != nil {
		return false, ErrSourceWrite
	}
	return true, nil
}

// XReconcileCandidate is an unlisted post waiting for its review.
type XReconcileCandidate struct{ ID, Account string }

// XReconcileCandidates lists the own posts whose upstream kind is still
// unlisted, whatever the import's reason, newest first. A post X no longer
// has (upstream_deleted_at) needs no review.
func (s *Store) XReconcileCandidates(ctx context.Context) ([]XReconcileCandidate, error) {
	if s == nil || s.db == nil {
		return nil, ErrUnavailable
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, account_handle FROM posts
		WHERE source='x' AND upstream_kind=? AND upstream_deleted_at IS NULL AND deleted_at IS NULL AND promoted_at IS NULL
		AND account_handle IS NOT NULL
		ORDER BY julianday(published_at) DESC, id`, XKindUnlisted)
	if err != nil {
		return nil, dbErr(err)
	}
	defer rows.Close()
	out := []XReconcileCandidate{}
	for rows.Next() {
		var c XReconcileCandidate
		if err = rows.Scan(&c.ID, &c.Account); err != nil {
			return nil, dbErr(err)
		}
		out = append(out, c)
	}
	return out, dbErr(rows.Err())
}

// XReconcileOutcome is a review's finding for one post (an xsource Status
// outcome) and when the status was read.
type XReconcileOutcome struct {
	ID        string `json:"id"`
	Account   string `json:"account"`
	Outcome   string `json:"outcome"`
	CheckedAt string `json:"checkedAt"`
}

// XReconcileApplied counts what applying reviews did, or would do.
type XReconcileApplied struct {
	// Shown posts are the account's own top-level posts or thread replies,
	// which the rules show; Kept ones are replies, other authors' statuses,
	// reposts and gone statuses, which they keep off the public pages;
	// Unknown ones carry no unlisted mark or import record to settle.
	Shown, Kept, Unknown int
}

// reviewShows are the outcomes the rules show.
var reviewShows = map[string]bool{xsource.StatusTopLevel: true, xsource.StatusSelfReply: true}

var reviewOutcomes = map[string]bool{
	xsource.StatusTopLevel: true, xsource.StatusSelfReply: true, xsource.StatusReply: true,
	xsource.StatusForeign: true, xsource.StatusRepost: true, xsource.StatusGone: true,
}

// ApplyXReconcile records each review's outcome on an own post that is
// unlisted or carries the import's record: the outcome becomes the post's
// upstream_kind, except that gone sets upstream_deleted_at (at the review's
// checkedAt) and keeps the kind; any other outcome carried the status, so it
// clears an upstream_deleted_at set before the review read the post (a mark
// set after it is newer than the review and stays). The import's record in
// raw_json.import.reconcile takes the outcome. It never writes the
// operator's hidden_at or shown_at.
func (s *Store) ApplyXReconcile(ctx context.Context, outcomes []XReconcileOutcome, dryRun bool) (XReconcileApplied, error) {
	var out XReconcileApplied
	if s == nil || s.db == nil || !s.workflowWritable {
		return out, ErrSourceWrite
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, ErrSourceWrite
	}
	defer tx.Rollback()
	now := workflowTime(time.Now())
	for _, review := range outcomes {
		if !reviewOutcomes[review.Outcome] {
			out.Unknown++
			continue
		}
		var account sql.NullString
		var reconcile string
		var unlisted bool
		err = tx.QueryRowContext(ctx, `SELECT account_handle, upstream_kind IS ?,
			CASE WHEN json_valid(raw_json) THEN COALESCE(json_extract(raw_json,'$.import.reconcile'),'') ELSE '' END
			FROM posts WHERE id=? AND source='x' AND deleted_at IS NULL AND promoted_at IS NULL`, XKindUnlisted, review.ID).Scan(&account, &unlisted, &reconcile)
		if errors.Is(err, sql.ErrNoRows) {
			out.Unknown++
			continue
		}
		if err != nil {
			return XReconcileApplied{}, ErrSourceWrite
		}
		var record XReconcile
		recorded := reconcile != "" && json.Unmarshal([]byte(reconcile), &record) == nil && record.Decision == XReconcileHidden
		if (!recorded && !unlisted) || (review.Account != "" && !strings.EqualFold(review.Account, account.String)) {
			out.Unknown++
			continue
		}
		checkedAt := review.CheckedAt
		if _, parseErr := time.Parse(time.RFC3339Nano, checkedAt); parseErr != nil {
			checkedAt = now
		}
		gone := review.Outcome == xsource.StatusGone
		kind := any(review.Outcome)
		if gone {
			kind = nil
		}
		if reviewShows[review.Outcome] {
			out.Shown++
		} else {
			out.Kept++
		}
		if _, err = tx.ExecContext(ctx, `UPDATE posts SET upstream_kind=COALESCE(?,upstream_kind),
			upstream_deleted_at=CASE WHEN ? THEN COALESCE(upstream_deleted_at,?)
				WHEN julianday(upstream_deleted_at) > julianday(?) THEN upstream_deleted_at END WHERE id=?`, kind, gone, checkedAt, checkedAt, review.ID); err != nil {
			return XReconcileApplied{}, ErrSourceWrite
		}
		if !recorded {
			continue
		}
		record.Outcome, record.CheckedAt = review.Outcome, review.CheckedAt
		if reviewShows[review.Outcome] {
			record.Decision = XReconcileShown
		}
		encoded, _ := json.Marshal(record)
		if _, err = tx.ExecContext(ctx, `UPDATE posts SET raw_json=json_set(raw_json,'$.import.reconcile',json(?)) WHERE id=?`, string(encoded), review.ID); err != nil {
			return XReconcileApplied{}, ErrSourceWrite
		}
	}
	if err = bumpRevision(ctx, tx, now); err != nil {
		return XReconcileApplied{}, ErrSourceWrite
	}
	if dryRun {
		return out, nil
	}
	if tx.Commit() != nil {
		return XReconcileApplied{}, ErrSourceWrite
	}
	return out, nil
}

// XArchiveControl names a shown post an export listed, the newest: a status
// known to exist, which tells a failing detail source from gone statuses.
// It is empty when there is none.
func (s *Store) XArchiveControl(ctx context.Context) (XReconcileCandidate, error) {
	var c XReconcileCandidate
	if s == nil || s.db == nil {
		return c, ErrUnavailable
	}
	err := s.db.QueryRowContext(ctx, `SELECT id, account_handle FROM posts
		WHERE source='x' AND `+publicPostSQL+` AND account_handle IS NOT NULL
		AND json_valid(raw_json) AND json_extract(raw_json,'$.archive.origin')=?
		ORDER BY julianday(published_at) DESC, id LIMIT 1`, xsource.ArchiveOrigin).Scan(&c.ID, &c.Account)
	if errors.Is(err, sql.ErrNoRows) {
		return XReconcileCandidate{}, nil
	}
	return c, dbErr(err)
}
