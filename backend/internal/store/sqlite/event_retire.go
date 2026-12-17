package sqlite

import (
	"context"
	"database/sql"
)

// RetireUnsupportedEvent retires an automatic, unlocked event that has no
// active announcing evidence left, as the extractor and a removed post do,
// and reports whether it retired the event. A paired Bilibili upload is not
// an announcement, so it keeps no entry alive. A manual or locked event keeps
// its row and state.
//
// As with a manual delete, the merges into a retired event are released in
// the same transaction, so no duplicate stays hidden behind a tombstone: a
// rule merge is cleared, and the reconciler decides it again if the event
// comes back; an operator's merge is undone as UnmergeEvent would
// (merge_reason unmerged_from:<id>), so the reconciler never merges that
// event again and a restored target does not take it back. Other owners'
// merges stay.
func RetireUnsupportedEvent(ctx context.Context, tx *sql.Tx, eventID, now string) (bool, error) {
	var remaining int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM event_sources WHERE event_id=? AND deleted_at IS NULL AND source<>'bilibili-video'`, eventID).Scan(&remaining); err != nil {
		return false, err
	}
	if remaining > 0 {
		return false, nil
	}
	retired, err := tx.ExecContext(ctx, `UPDATE events SET deleted_at=?,updated_at=?
		WHERE id=? AND deleted_at IS NULL AND provenance='automatic' AND manual_locked=0`, now, now, eventID)
	if err != nil {
		return false, err
	}
	if count, _ := retired.RowsAffected(); count == 0 {
		return false, nil
	}
	if _, err = tx.ExecContext(ctx, `UPDATE events SET merged_into=NULL,merge_source=NULL,merge_reason=NULL,merged_at=NULL
		WHERE merged_into=? AND merge_source=?`, eventID, MergeSourceRule); err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE events SET merged_into=NULL,merge_source=?,merge_reason=?,merged_at=?
		WHERE merged_into=? AND merge_source=?`, MergeSourceManual, "unmerged_from:"+eventID, now, eventID, MergeSourceManual); err != nil {
		return false, err
	}
	return true, nil
}
