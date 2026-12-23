package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/yexca/kano-navi/backend/internal/fault"
	xsource "github.com/yexca/kano-navi/backend/internal/source/x"
)

// backfillEventCodes replaces generated Chinese status and detail text on
// events with the stored codes and neutral wording.
// Only rows synchronization still owns change; manual locks and tombstones
// keep their text, which the frontend translates for display.
func backfillEventCodes(ctx context.Context, tx *sql.Tx) error {
	const owned = ` AND provenance='automatic' AND manual_locked=0 AND deleted_at IS NULL`
	changed := int64(0)
	for _, statement := range []string{
		`UPDATE events SET status=CASE status WHEN '已完成' THEN 'ended' WHEN '直播中' THEN 'live' ELSE 'scheduled' END WHERE source='youtube' AND status IN ('已完成','直播中','已预约','会员限定')` + owned,
		`UPDATE events SET detail=CASE detail WHEN 'YouTube Premiere / 预约' THEN 'YouTube Premiere' ELSE 'YouTube Live' END WHERE source='youtube' AND detail IN ('YouTube Live / 预约','YouTube Premiere / 预约','メンバーシップ限定 / YouTube')` + owned,
		`UPDATE events SET status='pending' WHERE status='待确认'` + owned,
	} {
		result, err := tx.ExecContext(ctx, statement)
		if err != nil {
			return fault.Wrap(ErrSchema, "upgrade backfill failed", err)
		}
		count, _ := result.RowsAffected()
		changed += count
	}
	if changed > 0 {
		if err := bumpRevision(ctx, tx, workflowTime(time.Now())); err != nil {
			return fault.Wrap(ErrSchema, "upgrade backfill failed", err)
		}
	}
	return nil
}

// backfillPostLabels replaces the bilingual post labels synchronization used
// to store with their English base text (see xsource.LabelDaily). No operator
// edits a post label, and the label is not part of the extraction input
// stamp, so the rewrite never sends a post to a model again.
func backfillPostLabels(ctx context.Context, tx *sql.Tx) error {
	result, err := tx.ExecContext(ctx, `UPDATE posts SET label=CASE label WHEN 'DAILY / 近况' THEN ? ELSE ? END
WHERE label IN ('DAILY / 近况','SCHEDULE / 日程')`, xsource.LabelDaily, xsource.LabelSchedule)
	if err != nil {
		return fault.Wrap(ErrSchema, "upgrade backfill failed", err)
	}
	changed, _ := result.RowsAffected()
	if changed == 0 {
		return nil
	}
	if err = bumpRevision(ctx, tx, workflowTime(time.Now())); err != nil {
		return fault.Wrap(ErrSchema, "upgrade backfill failed", err)
	}
	return nil
}

// backfillYoutubeEventTimePrecision repairs automatic YouTube rows that keep
// unknown precision although they carry a timestamp.
// A timestamp supplied by the YouTube reservation path is exact; manual rows,
// tombstones and other sources keep their operator-owned precision.
func backfillYoutubeEventTimePrecision(ctx context.Context, tx *sql.Tx) error {
	result, err := tx.ExecContext(ctx, `UPDATE events SET time_precision='exact'
WHERE source='youtube' AND starts_at IS NOT NULL AND TRIM(starts_at)<>''
  AND time_precision='unknown' AND provenance='automatic' AND manual_locked=0 AND deleted_at IS NULL`)
	if err != nil {
		return fault.Wrap(ErrSchema, "upgrade backfill failed", err)
	}
	changed, _ := result.RowsAffected()
	if changed == 0 {
		return nil
	}
	if err = bumpRevision(ctx, tx, workflowTime(time.Now())); err != nil {
		return fault.Wrap(ErrSchema, "upgrade backfill failed", err)
	}
	return nil
}

// backfillVideoForms moves rows that still carry a title-derived kind to the
// form and content layers. An operator's content kind becomes the
// video's manual tag and clears the form correction; a stored kind is derived
// again from the stored facts. Before the form layer, a detail check gave a
// title kind to a scheduled video only when it was a premiere, so a start
// without a premiere verdict reads the old kind; a row without a start is an
// upload once a check read it. Rows already in the new shape are untouched.
func backfillVideoForms(ctx context.Context, tx *sql.Tx) error {
	changed := int64(0)
	for _, statement := range []string{
		`UPDATE videos SET manual_tag=CASE upper(trim(manual_kind)) WHEN 'GAMEPLAY' THEN 'game' WHEN 'TALK' THEN 'talk' ELSE 'song' END
WHERE manual_tag IS NULL AND upper(trim(manual_kind)) IN ('GAMEPLAY','TALK','MUSIC')`,
		`UPDATE videos SET manual_kind=CASE upper(trim(manual_kind)) WHEN 'LIVE ARCHIVE' THEN 'stream' WHEN 'UPCOMING LIVE' THEN 'stream' WHEN 'VIDEO' THEN 'upload' END
WHERE manual_kind IS NOT NULL AND manual_kind NOT IN ('stream','premiere','upload')`,
		`UPDATE videos SET kind=CASE
  WHEN source<>'youtube' THEN 'upload'
  WHEN scheduled_at IS NOT NULL AND is_premiere IS NOT NULL THEN CASE is_premiere WHEN 1 THEN 'premiere' ELSE 'stream' END
  WHEN scheduled_at IS NOT NULL THEN CASE WHEN upper(trim(COALESCE(kind,''))) IN ('MUSIC','VIDEO') THEN 'premiere' ELSE 'stream' END
  WHEN live_checked_at IS NOT NULL THEN 'upload'
  ELSE 'unknown' END
WHERE kind IS NULL OR kind NOT IN ('stream','premiere','upload','unknown')`,
	} {
		result, err := tx.ExecContext(ctx, statement)
		if err != nil {
			return fault.Wrap(ErrSchema, "upgrade backfill failed", err)
		}
		count, _ := result.RowsAffected()
		changed += count
	}
	if changed == 0 {
		return nil
	}
	if err := bumpRevision(ctx, tx, workflowTime(time.Now())); err != nil {
		return fault.Wrap(ErrSchema, "upgrade backfill failed", err)
	}
	return nil
}

// backfillExistingBilibiliWorks runs once. A database that already listed
// Bilibili uploads has no kind_source, and public reads now require one, so
// those uploads would disappear until a later form check. Rows that already
// carry a concrete form stay public; later unsettled reads are left alone.
func backfillExistingBilibiliWorks(ctx context.Context, tx *sql.Tx) error {
	var seeded int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM app_settings WHERE key='bilibili_public_form_backfill'`).Scan(&seeded); err != nil {
		return ErrSchema
	}
	if seeded > 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE videos SET kind_source='sync' WHERE source='bilibili' AND kind_source IS NULL AND manual_kind IS NULL AND kind IN ('upload','stream','premiere')`); err != nil {
		return fmt.Errorf("%w: upgrade backfill failed", ErrSchema)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO app_settings(key,value,updated_at) VALUES('bilibili_public_form_backfill','1',?)`, workflowTime(time.Now())); err != nil {
		return fmt.Errorf("%w: upgrade backfill failed", ErrSchema)
	}
	return nil
}

// retireDefaultModel runs once: queue targets that followed the provider
// default name that model explicitly, and when that pair is queued twice the
// earlier position stays. A target whose provider never had a default is
// dropped because it could not be called. llm_providers.model is kept as it
