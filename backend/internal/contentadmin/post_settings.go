package contentadmin

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"net/http"

	"github.com/yexca/kano-navi/backend/internal/httpx"
	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
)

// postSettings are the operator's settings of which posts the public pages
// show, beside the decisions on single posts.
type postSettings struct {
	// ShowDeleted shows the posts X no longer has (see
	// sqlite.PostsShowDeletedSetting). An operator's show of a single post
	// keeps it on the public pages either way.
	ShowDeleted bool `json:"showDeleted"`
}

// readPostSettings reads the stored settings; an unset one shows deleted
// posts, as the public rule reads it.
func readPostSettings(ctx context.Context, q queryer) (postSettings, error) {
	var value string
	err := q.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key = ?`, sqlite.PostsShowDeletedSetting).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return postSettings{ShowDeleted: true}, nil
	}
	if err != nil {
		return postSettings{}, err
	}
	return postSettings{ShowDeleted: value != "0"}, nil
}

func (m *Module) postSettingsRoute(w http.ResponseWriter, r *http.Request) {
	settings, err := readPostSettings(r.Context(), m.db)
	if err != nil {
		writeFailure(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, settings)
}

// updatePostSettingsRoute stores the required boolean `showDeleted`. A
// change moves the dashboard revision, so every public read and the
// browsers' kept snapshots take the new rule.
func (m *Module) updatePostSettingsRoute(w http.ResponseWriter, r *http.Request) {
	body, err := httpx.Body(w, r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var show bool
	switch raw := string(bytes.TrimSpace(body["showDeleted"])); raw {
	case "true", "false":
		show = raw == "true"
	default:
		httpx.WriteError(w, httpx.Invalid("showDeleted must be true or false"))
		return
	}
	ctx := r.Context()
	now := m.timestamp()
	err = m.inTx(ctx, func(tx *sql.Tx) error {
		current, err := readPostSettings(ctx, tx)
		if err != nil || current.ShowDeleted == show {
			return err
		}
		value := map[bool]string{true: "1", false: "0"}[show]
		if _, err = tx.ExecContext(ctx, `INSERT INTO app_settings (key, value, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, sqlite.PostsShowDeletedSetting, value, now); err != nil {
			return err
		}
		return sqlite.BumpRevisionTx(ctx, tx, now)
	})
	if err != nil {
		writeFailure(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, postSettings{ShowDeleted: show})
}
