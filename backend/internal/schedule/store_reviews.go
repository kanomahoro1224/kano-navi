package schedule

import (
	"context"
	"database/sql"
	"errors"

	"github.com/yexca/kano-navi/backend/internal/jsvalue"
	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
)

// ---- schedule image reviews ----

type assetReview struct {
	id                  string
	url                 string
	sourceURL           sql.NullString
	assetVersion        int64
	llmStatus           string
	llmConfidence       sql.NullFloat64
	llmText             string
	llmReason           string
	llmEvidence         string
	llmModel            string
	llmCheckedAt        string
	llmInputFingerprint string
	// llmImageSHA is the hash of the image the verdict judged, "" when
	// unknown (a verdict stored before it was recorded).
	llmImageSHA        string
	manualStatus       string
	reviewUpdatedAt    string
	sourceMatchesBoard bool
	// checkStatus and checkAt are the latest check that left the stored
	// verdict in place (running, failed or skipped), or "".
	checkStatus string
	checkAt     string
}

// The source post text is read from raw_json so a quoted post counts the same
// way it did when sync promoted the image. json_valid keeps one malformed row
// from failing the whole step; such a row falls back to its text column.
const assetReviewColumns = `a.id, a.url, a.source_url, a.asset_version,
	(SELECT COALESCE(CASE WHEN json_valid(p.raw_json) THEN json_extract(p.raw_json, '$.search_text') END, p.text)
		FROM posts p WHERE p.url = a.source_url
		ORDER BY p.published_at DESC LIMIT 1),
	r.llm_status, r.llm_confidence, r.llm_text, r.llm_reason, r.llm_evidence, r.llm_model,
	r.llm_checked_at, r.llm_input_fingerprint, r.llm_image_sha256,
	COALESCE(r.manual_status, 'unreviewed'), r.updated_at, r.check_status, r.check_at`

var (
	assetLLMStatuses = map[string]bool{
		"pending": true, "running": true, "schedule": true, "not_schedule": true,
		"uncertain": true, "failed": true, "skipped": true,
	}
	assetManualStatuses = map[string]bool{"unreviewed": true, "schedule": true, "not_schedule": true}
)

func normalizedAssetLLMStatus(value string) string {
	if value == "" {
		return "pending"
	}
	value = jsvalue.ToLower(jsvalue.Trim(value))
	if assetLLMStatuses[value] {
		return value
	}
	return "pending"
}

type rowScanner interface{ Scan(dest ...any) error }

func scanAssetReview(row rowScanner) (*assetReview, error) {
	var review assetReview
	var sourceText, llmStatus, llmText, reason, evidence, model, checkedAt, fingerprint, imageSHA, manual, updatedAt, checkStatus, checkAt sql.NullString
	err := row.Scan(&review.id, &review.url, &review.sourceURL, &review.assetVersion, &sourceText,
		&llmStatus, &review.llmConfidence, &llmText, &reason, &evidence, &model, &checkedAt, &fingerprint, &imageSHA,
		&manual, &updatedAt, &checkStatus, &checkAt)
	if err != nil {
		return nil, err
	}
	review.llmStatus = normalizedAssetLLMStatus(llmStatus.String)
	review.manualStatus = jsvalue.ToLower(jsvalue.Trim(manual.String))
	if !assetManualStatuses[review.manualStatus] {
		review.manualStatus = "unreviewed"
	}
	review.llmText, review.llmReason, review.llmEvidence, review.llmModel = llmText.String, reason.String, evidence.String, model.String
	review.llmCheckedAt, review.llmInputFingerprint, review.llmImageSHA = checkedAt.String, fingerprint.String, imageSHA.String
	review.reviewUpdatedAt = updatedAt.String
	review.checkStatus, review.checkAt = checkStatus.String, checkAt.String
	review.sourceMatchesBoard = !sourceText.Valid || isLikelyScheduleBoardText(sourceText.String)
	return &review, nil
}

func getAssetReview(ctx context.Context, q queryer, assetID string) (*assetReview, error) {
	review, err := scanAssetReview(q.QueryRowContext(ctx, `SELECT `+assetReviewColumns+`
		FROM assets a LEFT JOIN schedule_asset_reviews r ON r.asset_id = a.id
		WHERE a.id = ? AND a.kind = 'schedule' AND `+sqlite.LiveScheduleAssetSQL("a"), assetID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return review, err
}

func listAssetReviews(ctx context.Context, q queryer) ([]*assetReview, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+assetReviewColumns+`
		FROM assets a LEFT JOIN schedule_asset_reviews r ON r.asset_id = a.id
		WHERE a.kind = 'schedule' AND `+sqlite.LiveScheduleAssetSQL("a")+`
		ORDER BY COALESCE(a.week_start, a.updated_at) DESC, a.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*assetReview{}
	for rows.Next() {
		review, err := scanAssetReview(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, review)
	}
	return out, rows.Err()
}

type reviewUpdate struct {
	assetID       string
	expectURL     string
	expectVersion int64
	// expectSHA is checked only when the caller already resolved the image.
	expectSHA           string
	llmStatus           string
	llmConfidence       *float64
	llmText             string
	llmReason           string
	llmEvidence         string
	llmModel            string
	llmCheckedAt        string
	llmInputFingerprint string
	// llmImageSHA is the hash of the image a verdict judged.
	llmImageSHA string
}

// keepsVerdict reports whether a write leaves the stored model verdict in
// place: a check that is running, failed or skipped (save for an asset
// without an image) of the very image the verdict judged (shownSHA is the
// image the asset shows now) records only the check (check_*), so the
// verdict and the image's public visibility stand until a check returns a
// new one. A verdict on another image, or one that did not record its
// image, never stands for the image shown now: the write replaces it.
func keepsVerdict(current *assetReview, update reviewUpdate, shownSHA string) bool {
	return !classifications[update.llmStatus] && classifications[current.llmStatus] &&
		!(update.llmStatus == "skipped" && update.llmReason == "no_image") &&
		current.llmImageSHA != "" && current.llmImageSHA == shownSHA
}

// settleCachedVerdict records, on a cache hit, that the stored verdict
// judged the image shown now (sha), and forgets a check that left the
// verdict in place.
func (e *Extractor) settleCachedVerdict(ctx context.Context, review *assetReview, sha string) error {
	if review.checkStatus == "" && review.llmImageSHA == sha {
		return nil
	}
	_, err := e.db.ExecContext(ctx, `UPDATE schedule_asset_reviews SET check_status=NULL, check_reason=NULL, check_at=NULL, llm_image_sha256=?
		WHERE asset_id=? AND llm_input_fingerprint=?`, sha, review.id, review.llmInputFingerprint)
	return err
}

// upsertAssetReview writes a model verdict only while the asset still shows
// the image that was sent. It never touches the manual review columns of an
// existing row, and reports applied=false for a replaced or removed asset. A
// verdict clears the recorded check; see keepsVerdict for a check that
// leaves the verdict in place. A lost workflow lease writes nothing.
func (e *Extractor) upsertAssetReview(ctx context.Context, update reviewUpdate) (bool, error) {
	tx, err := e.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if err = sqlite.FenceSourceWrite(ctx, tx); err != nil {
		return false, err
	}
	assetID := jsvalue.Trim(update.assetID)
	if assetID == "" {
		return false, nil
	}
	current, err := getAssetReview(ctx, tx, assetID)
	if err != nil || current == nil {
		return false, err
	}
	if current.url != update.expectURL || current.assetVersion != update.expectVersion {
		return false, nil
	}
	// shownSHA is the image the asset shows now: the one the caller resolved,
	// or else the cache's current hash, which a download in progress keeps
	// until it replaces the file.
	shownSHA := update.expectSHA
	if update.expectSHA != "" || classifications[current.llmStatus] {
		media, err := getMediaAsset(ctx, tx, mediaIDForSourceURL(current.url))
		if err != nil {
			return false, err
		}
		if update.expectSHA != "" && (media == nil || media.sha256 != update.expectSHA) {
			return false, nil
		}
		if shownSHA == "" && media != nil {
			shownSHA = media.sha256
		}
	}
	if keepsVerdict(current, update, shownSHA) {
		checkAt := update.llmCheckedAt
		if checkAt == "" {
			checkAt = e.nowISO()
		}
		if _, err = tx.ExecContext(ctx, `UPDATE schedule_asset_reviews SET check_status=?, check_reason=?, check_at=?, updated_at=?
			WHERE asset_id=?`, update.llmStatus, nullable(update.llmReason), checkAt, e.nowISO(), assetID); err != nil {
			return false, err
		}
		return true, tx.Commit()
	}
	var confidence any
	if update.llmConfidence != nil && jsvalue.Finite(*update.llmConfidence) {
		confidence = min(1, max(0, *update.llmConfidence))
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO schedule_asset_reviews (
			asset_id, llm_status, llm_confidence, llm_text, llm_reason, llm_evidence,
			llm_model, llm_checked_at, llm_input_fingerprint, llm_image_sha256, manual_status, manual_reason,
			manual_checked_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'unreviewed', NULL, NULL, ?)
		ON CONFLICT(asset_id) DO UPDATE SET
			llm_status=excluded.llm_status,
			llm_confidence=excluded.llm_confidence,
			llm_text=excluded.llm_text,
			llm_reason=excluded.llm_reason,
			llm_evidence=excluded.llm_evidence,
			llm_model=excluded.llm_model,
			llm_checked_at=excluded.llm_checked_at,
			llm_input_fingerprint=excluded.llm_input_fingerprint,
			llm_image_sha256=excluded.llm_image_sha256,
			check_status=NULL, check_reason=NULL, check_at=NULL,
			updated_at=excluded.updated_at`,
		assetID, normalizedAssetLLMStatus(update.llmStatus), confidence, nullable(update.llmText), nullable(update.llmReason),
		nullable(update.llmEvidence), nullable(update.llmModel), nullable(update.llmCheckedAt),
		nullable(update.llmInputFingerprint), nullable(update.llmImageSHA), e.nowISO())
	if err != nil {
		return false, err
	}
	// The board shows a schedule image the model approved.
	if (current.llmStatus == "schedule") != (normalizedAssetLLMStatus(update.llmStatus) == "schedule") {
		if err = sqlite.BumpRevisionTx(ctx, tx, e.nowISO()); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}
