package sqlite

import (
	"context"
	"strings"
	"time"
)

// PushDevice is one installation. Android polling also works without a vendor token.
type PushDevice struct {
	Token      string
	FCMToken   string
	DeviceID   string
	Platform   string
	Locale     string
	AppVersion string
	// Enabled is the master switch. The three category flags narrow what this
	// device accepts; all of them default to true.
	Enabled     bool
	NotifyLive  bool
	NotifyVideo bool
	NotifyPost  bool
}

// RegisterPushDevice keeps the two independently rotating tokens on one row.
// An omitted token preserves the other transport while its SDK is unavailable.
func (s *Store) RegisterPushDevice(ctx context.Context, device PushDevice) error {
	if s == nil || s.db == nil || !s.writable {
		return ErrUnavailable
	}
	device.Token = strings.TrimSpace(device.Token)
	device.FCMToken = strings.TrimSpace(device.FCMToken)
	device.DeviceID = strings.TrimSpace(device.DeviceID)
	platform := strings.ToLower(strings.TrimSpace(device.Platform))
	if (device.Token == "" && platform != "android") || device.DeviceID == "" {
		return ErrUnavailable
	}
	if platform == "" {
		platform = "harmonyos"
	}
	if platform != "android" {
		device.FCMToken = ""
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return dbErr(err)
	}
	defer tx.Rollback()

	// SQLite permits multiple NULLs in this TEXT primary key. Never use a
	// synthetic Huawei token for an FCM-only or polling-only installation.
	if device.Token != "" {
		if _, err = tx.ExecContext(ctx, `UPDATE push_devices SET token=NULL WHERE token=? AND platform='android' AND device_id<>?`, device.Token, device.DeviceID); err != nil {
			return dbErr(err)
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM push_devices WHERE token=? AND platform<>'android' AND device_id<>?`, device.Token, device.DeviceID); err != nil {
			return dbErr(err)
		}
	}
	if device.FCMToken != "" {
		if _, err = tx.ExecContext(ctx, `UPDATE push_devices SET fcm_token=NULL WHERE fcm_token=? AND device_id<>?`, device.FCMToken, device.DeviceID); err != nil {
			return dbErr(err)
		}
	}
	now := ISOTime(time.Now())
	// Keep the subscription boundary across refreshes. Enabling a device
	// starts at the current head, without replaying its time switched off.
	if _, err = tx.ExecContext(ctx, `INSERT INTO push_devices(device_id,platform,created_at,updated_at,last_seen_at,enabled)
SELECT ?,?,?,?,?,0 WHERE NOT EXISTS (SELECT 1 FROM push_devices WHERE device_id=?)`,
		device.DeviceID, platform, now, now, now, device.DeviceID); err != nil {
		return dbErr(err)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE push_devices SET
platform=?1, token=COALESCE(?2,CASE WHEN platform=?1 THEN token END),
fcm_token=CASE WHEN ?1='android' THEN COALESCE(?3,fcm_token) END,
push_since=CASE WHEN enabled=0 OR platform<>?1 THEN (SELECT COALESCE(MAX(seq),0) FROM push_events) ELSE push_since END,
locale=?4,app_version=?5,enabled=?6,notify_live=?7,notify_video=?8,notify_post=?9,updated_at=?10,last_seen_at=?10
WHERE device_id=?11`, platform, nullable(device.Token), nullable(device.FCMToken), nullable(device.Locale), nullable(device.AppVersion),
		pushFlag(device.Enabled), pushFlag(device.NotifyLive), pushFlag(device.NotifyVideo), pushFlag(device.NotifyPost), now, device.DeviceID); err != nil {
		return dbErr(err)
	}
	return tx.Commit()
}

// PushDevices returns every device that accepts at least one category. The
// per-category decision stays with the caller: a device row is read once per
// send instead of once per category.
func (s *Store) PushDevices(ctx context.Context) ([]PushDevice, error) {
	if s == nil || s.db == nil {
		return nil, ErrUnavailable
	}
	rows, err := s.db.QueryContext(ctx, `SELECT COALESCE(token,''),COALESCE(fcm_token,''),device_id,platform,COALESCE(locale,''),COALESCE(app_version,''),enabled,notify_live,notify_video,notify_post
FROM push_devices WHERE enabled=1 ORDER BY updated_at DESC`)
	if err != nil {
		return nil, dbErr(err)
	}
	defer rows.Close()
	devices := []PushDevice{}
	for rows.Next() {
		var device PushDevice
		if err = rows.Scan(&device.Token, &device.FCMToken, &device.DeviceID, &device.Platform, &device.Locale, &device.AppVersion,
			&device.Enabled, &device.NotifyLive, &device.NotifyVideo, &device.NotifyPost); err != nil {
			return nil, dbErr(err)
		}
		devices = append(devices, device)
	}
	return devices, dbErr(rows.Err())
}

// DeletePushDevices removes tokens Huawei rejected as invalid or unregistered.
// It is the only cleanup path: a stale token otherwise costs one failed send
// per update forever.
func (s *Store) DeletePushDevices(ctx context.Context, tokens []string) error {
	if s == nil || s.db == nil || !s.writable || len(tokens) == 0 {
		return nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(tokens)), ",")
	args := make([]any, 0, len(tokens))
	for _, token := range tokens {
		args = append(args, token)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE push_devices SET token=NULL WHERE platform='android' AND token IN (`+placeholders+`)`, args...); err != nil {
		return dbErr(err)
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM push_devices WHERE platform<>'android' AND token IN (`+placeholders+`)`, args...)
	return dbErr(err)
}

// ClearFCMToken matches the rejected value so a late response cannot undo rotation.
func (s *Store) ClearFCMToken(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE push_devices SET fcm_token=NULL WHERE fcm_token=?`, token)
	return dbErr(err)
}

// AdminPushDevice is one registered device as the console lists it. The token
// stays on the server; the console only needs enough of it to tell devices
// apart, so the API masks it.
type AdminPushDevice struct {
	Token       string
	DeviceID    string
	Platform    string
	Locale      string
	AppVersion  string
	Enabled     bool
	NotifyLive  bool
	NotifyVideo bool
	NotifyPost  bool
	CreatedAt   string
	UpdatedAt   string
	LastSeenAt  string
}

// AdminPushDevices lists every registered device, disabled ones included: the
// console shows what devices reported, not just who would receive a push.
func (s *Store) AdminPushDevices(ctx context.Context) ([]AdminPushDevice, error) {
	if s == nil || s.db == nil {
		return nil, ErrUnavailable
	}
	rows, err := s.db.QueryContext(ctx, `SELECT COALESCE(token,''),device_id,platform,COALESCE(locale,''),COALESCE(app_version,''),
enabled,notify_live,notify_video,notify_post,created_at,updated_at,last_seen_at
FROM push_devices ORDER BY last_seen_at DESC`)
	if err != nil {
		return nil, dbErr(err)
	}
	defer rows.Close()
	devices := []AdminPushDevice{}
	for rows.Next() {
		var device AdminPushDevice
		if err = rows.Scan(&device.Token, &device.DeviceID, &device.Platform, &device.Locale, &device.AppVersion,
			&device.Enabled, &device.NotifyLive, &device.NotifyVideo, &device.NotifyPost,
			&device.CreatedAt, &device.UpdatedAt, &device.LastSeenAt); err != nil {
			return nil, dbErr(err)
		}
		devices = append(devices, device)
	}
	return devices, dbErr(rows.Err())
}

// PushDeviceTokens returns the live tokens of one device. A device keeps a
// single token, but the query stays plural because rows are keyed by token.
func (s *Store) PushDeviceTokens(ctx context.Context, deviceID string) ([]string, error) {
	if s == nil || s.db == nil {
		return nil, ErrUnavailable
	}
	rows, err := s.db.QueryContext(ctx, `SELECT token FROM push_devices WHERE device_id=? AND token IS NOT NULL ORDER BY updated_at DESC`, deviceID)
	if err != nil {
		return nil, dbErr(err)
	}
	defer rows.Close()
	tokens := []string{}
	for rows.Next() {
		var token string
		if err = rows.Scan(&token); err != nil {
			return nil, dbErr(err)
		}
		tokens = append(tokens, token)
	}
	return tokens, dbErr(rows.Err())
}

// DeletePushDevice removes one device by id, which is how an operator retires
// a phone they no longer use.
func (s *Store) DeletePushDevice(ctx context.Context, deviceID string) error {
	if s == nil || s.db == nil || !s.writable {
		return ErrUnavailable
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM push_devices WHERE device_id=?`, deviceID)
	return dbErr(err)
}

// pushFlag stores a boolean as the integer SQLite keeps for the column.
func pushFlag(value bool) int {
	if value {
		return 1
	}
	return 0
}
