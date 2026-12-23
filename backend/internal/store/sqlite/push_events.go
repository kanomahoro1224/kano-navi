package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// A page has a bounded cost even after a long disconnection. Its cursor
// covers exactly the records examined, including filtered records.
const (
	PushRetention = 1024
	pushPageSize  = 32
)

var ErrPushDevice = errors.New("push device not registered")

type PushEvent struct {
	Seq     int64
	ID      string
	Payload []byte
}

// AppendPushEvents assigns sequence numbers only to newly published events.
// A retained event ID leaves Seq zero without consuming an AUTOINCREMENT value.
func (s *Store) AppendPushEvents(ctx context.Context, events []PushEvent) error {
	if len(events) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return dbErr(err)
	}
	defer tx.Rollback()

	now := ISOTime(time.Now())
	for i := range events {
		event := &events[i]
		err = tx.QueryRowContext(ctx, `INSERT INTO push_events(event_id,payload,created_at)
SELECT ?1,?2,?3 WHERE NOT EXISTS (SELECT 1 FROM push_events WHERE event_id=?1)
RETURNING seq`, event.ID, string(event.Payload), now).Scan(&event.Seq)
		if errors.Is(err, sql.ErrNoRows) {
			event.Seq = 0
			continue
		}
		if err != nil {
			return dbErr(err)
		}
	}
	// After restoring an empty queue, AUTOINCREMENT may continue at the
	// old sequence or restart at one. Existing subscriptions predate the
	// whole first batch. Rebase them before exposing any of its rows.
	var first int64
	if err = tx.QueryRowContext(ctx, "SELECT MIN(seq) FROM push_events").Scan(&first); err != nil {
		return dbErr(err)
	}
	if first == events[0].Seq {
		if _, err = tx.ExecContext(ctx, `UPDATE push_devices SET push_since=?1 WHERE platform='android' AND enabled=1 AND push_since<>?1`, first-1); err != nil {
			return dbErr(err)
		}
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM push_events WHERE seq <= (SELECT seq FROM push_events ORDER BY seq DESC LIMIT 1 OFFSET ?)`, PushRetention); err != nil {
		return dbErr(err)
	}
	return tx.Commit()
}

type PushPage struct {
	Device PushDevice
	Seq    int64
	Resync bool
	Events []PushEvent
}

// ReadPushEvents reads preferences, queue bounds and one page from the same
// snapshot. No SQLite connection is held while a long poll sleeps.
func (s *Store) ReadPushEvents(ctx context.Context, id string, since int64) (PushPage, error) {
	var page PushPage
	tx, err := s.publicReader().db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return page, dbErr(err)
	}
	defer tx.Rollback()

	var start, oldest, head int64
	d := &page.Device
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(locale,''),enabled,notify_live,notify_video,notify_post,push_since,
(SELECT COALESCE(MIN(seq),0) FROM push_events),(SELECT COALESCE(MAX(seq),0) FROM push_events)
FROM push_devices WHERE device_id=? AND platform='android' AND enabled=1`, id).
		Scan(&d.Locale, &d.Enabled, &d.NotifyLive, &d.NotifyVideo, &d.NotifyPost, &start, &oldest, &head)
	if errors.Is(err, sql.ErrNoRows) {
		return page, ErrPushDevice
	}
	if err != nil {
		return page, dbErr(err)
	}
	// A restored queue may be older than the saved subscription boundary.
	// Only the client cursor can require a rewind in this case.
	if start > head {
		start = 0
	}
	page.Seq = max(since, start)
	if page.Seq < oldest-1 || page.Seq > head {
		page.Seq, page.Resync = head, true
		return page, nil
	}
	if page.Seq == head {
		return page, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT seq,event_id,payload FROM push_events WHERE seq>? ORDER BY seq LIMIT ?`, page.Seq, pushPageSize)
	if err != nil {
		return page, dbErr(err)
	}
	defer rows.Close()
	for rows.Next() {
		var event PushEvent
		if err = rows.Scan(&event.Seq, &event.ID, &event.Payload); err != nil {
			return page, dbErr(err)
		}
		page.Seq = event.Seq
		page.Events = append(page.Events, event)
	}
	return page, dbErr(rows.Err())
}
