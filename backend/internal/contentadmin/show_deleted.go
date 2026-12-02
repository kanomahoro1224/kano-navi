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

// showDeletedSettings is the operator's setting of whether a public page
// shows what its platforms no longer have: the posts X no longer has
// (sqlite.PostsShowDeletedSetting), where an operator's show of a single post
// keeps it on the public pages either way, or the uploads whose every video
// is deleted (sqlite.WorksShowDeletedSetting).
type showDeletedSettings struct {
	ShowDeleted bool `json:"showDeleted"`
}

// readShowDeleted reads the setting stored under key; an unset one shows
// deleted items, as the public rules read it.
func readShowDeleted(ctx context.Context, q queryer, key string) (showDeletedSettings, error) {
	var value string
	err := q.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return showDeletedSettings{ShowDeleted: true}, nil
	}
	if err != nil {
		return showDeletedSettings{}, err
	}
	return showDeletedSettings{ShowDeleted: value != "0"}, nil
}

// showDeletedRoute answers the setting stored under key.
func (m *Module) showDeletedRoute(key string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		settings, err := readShowDeleted(r.Context(), m.db, key)
		if err != nil {
			writeFailure(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, settings)
	}
}

// updateShowDeletedRoute stores the required boolean `showDeleted` under key.
func (m *Module) updateShowDeletedRoute(key string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { m.updateShowDeleted(w, r, key) }
}

// updateShowDeleted stores the required boolean `showDeleted`. A change
// moves the dashboard revision, so every public read and the browsers' kept
// snapshots take the new rule.
func (m *Module) updateShowDeleted(w http.ResponseWriter, r *http.Request, key string) {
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
		current, err := readShowDeleted(ctx, tx, key)
		if err != nil || current.ShowDeleted == show {
			return err
		}
		value := map[bool]string{true: "1", false: "0"}[show]
		if _, err = tx.ExecContext(ctx, `INSERT INTO app_settings (key, value, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, key, value, now); err != nil {
			return err
		}
		return sqlite.BumpRevisionTx(ctx, tx, now)
	})
	if err != nil {
		writeFailure(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, showDeletedSettings{ShowDeleted: show})
}
