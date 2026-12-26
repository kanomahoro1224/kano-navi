package sqlite

import (
	"context"
	"database/sql"
)

// The archive sequence is global, but delivery and retries can be out of
// order. Only a newer event for the same object may replace its state.
// A failed write rolls the receipt back with the post or video.
func claimBambino(ctx context.Context, tx *sql.Tx, subject string, seq int64) (bool, error) {
	if seq == 0 { // Collector batches have no archive sequence.
		return true, nil
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO bambino_receipts(subject,seq) VALUES(?,?)
ON CONFLICT(seq) DO NOTHING
ON CONFLICT(subject) DO UPDATE SET seq=excluded.seq WHERE excluded.seq>bambino_receipts.seq`, subject, seq)
	if err != nil {
		return false, dbErr(err)
	}
	rows, err := result.RowsAffected()
	return rows == 1, dbErr(err)
}

func commitBambinoDuplicate(ctx context.Context, tx *sql.Tx) (BambinoIngestResult, error) {
	revision, err := revisionTx(ctx, tx)
	if err != nil {
		return BambinoIngestResult{}, err
	}
	return BambinoIngestResult{Duplicate: true, Revision: revision}, dbErr(tx.Commit())
}

// AcceptBambinoLive records the room's last change without creating an upload.
func (s *Store) AcceptBambinoLive(ctx context.Context, creator string, seq int64) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, dbErr(err)
	}
	defer tx.Rollback()
	fresh, err := claimBambino(ctx, tx, "bilibili:live:"+creator, seq)
	if err != nil || !fresh {
		return false, err
	}
	return true, dbErr(tx.Commit())
}
