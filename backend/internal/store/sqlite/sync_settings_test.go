package sqlite

import (
	"context"
	"errors"
	"testing"

	"github.com/yexca/kano-navi/backend/internal/testutil"
)

func openSyncSettingsStore(t *testing.T) (*Store, string) {
	t.Helper()
	path := testutil.NewSnapshot(t)
	s, err := OpenAdminWrites(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

// The first start imports usable environment values once; later starts and
// later environment changes leave stored settings alone.
func TestImportSyncSettingsStoresEnvironmentValuesOnce(t *testing.T) {
	s, _ := openSyncSettingsStore(t)
	ctx := context.Background()
	env := map[string]string{
		"X_MAX_STATUS_REQUESTS":     "20",
		"X_BOOTSTRAP_DAYS":          "90", // out of range and not clamped: skipped
		"SOURCE_HISTORY_MAX_PAGES":  "99", // clamped to 20, as the variable was read
		"TRANSLATION_LOOKBACK_DAYS": "not a number",
	}
	if err := s.ImportSyncSettings(ctx, func(k string) string { return env[k] }); err != nil {
		t.Fatal(err)
	}
	got, err := s.SyncSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := DefaultSyncSettings()
	want.XMaxStatusRequests, want.FetchMaxPages = 20, 20
	if got != want {
		t.Fatalf("imported=%+v want %+v", got, want)
	}

	env["X_MAX_STATUS_REQUESTS"], env["X_REFRESH_KNOWN"] = "3", "4"
	if err = s.ImportSyncSettings(ctx, func(k string) string { return env[k] }); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.SyncSettings(ctx); got.XMaxStatusRequests != 20 || got.XRefreshKnown != 4 {
		t.Fatalf("a stored value was replaced or a new one skipped: %+v", got)
	}
}

func TestSaveSyncSettingsChecksEveryBound(t *testing.T) {
	s, path := openSyncSettingsStore(t)
	ctx := context.Background()
	settings := DefaultSyncSettings()
	settings.FetchTimeoutMS = 999
	if err := s.SaveSyncSettings(ctx, settings); !errors.Is(err, ErrWorkflowValidation) {
		t.Fatalf("err=%v", err)
	}
	settings.FetchTimeoutMS, settings.TranslationScanLimit = 15000, 50
	if err := s.SaveSyncSettings(ctx, settings); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.SyncSettings(ctx); got != settings {
		t.Fatalf("stored=%+v", got)
	}
	// An out-of-range stored value reads as its default.
	testutil.Exec(t, path, `UPDATE app_settings SET value='0' WHERE key='sync_translation_scan_limit'`)
	if got, _ := s.SyncSettings(ctx); got.TranslationScanLimit != 20 {
		t.Fatalf("scan limit=%d", got.TranslationScanLimit)
	}
}

// The extraction lookback is 30 days by default; 0 is a stored value (no
// limit) rather than an out-of-range one, and it has no environment variable.
func TestExtractionLookbackAcceptsZeroAsNoLimit(t *testing.T) {
	s, path := openSyncSettingsStore(t)
	ctx := context.Background()
	if got := DefaultSyncSettings().ExtractionLookbackDays; got != 30 {
		t.Fatalf("default=%d", got)
	}
	settings := DefaultSyncSettings()
	for _, invalid := range []int{-1, 3651} {
		settings.ExtractionLookbackDays = invalid
		if err := s.SaveSyncSettings(ctx, settings); !errors.Is(err, ErrWorkflowValidation) {
			t.Fatalf("%d: err=%v", invalid, err)
		}
	}
	settings.ExtractionLookbackDays = 0
	if err := s.SaveSyncSettings(ctx, settings); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.SyncSettings(ctx); got.ExtractionLookbackDays != 0 {
		t.Fatalf("stored=%d", got.ExtractionLookbackDays)
	}
	testutil.Exec(t, path, `UPDATE app_settings SET value='-5' WHERE key='sync_extraction_lookback_days'`)
	if got, _ := s.SyncSettings(ctx); got.ExtractionLookbackDays != 30 {
		t.Fatalf("an out-of-range stored value read as %d", got.ExtractionLookbackDays)
	}
	if err := settings.Set(map[string]int{"extractionLookbackDays": 7}); err != nil || settings.ExtractionLookbackDays != 7 {
		t.Fatalf("set=%d err=%v", settings.ExtractionLookbackDays, err)
	}
}

// The media download size limit is 10 MiB by default within 1 to 50, and
// raising it queues the images that failed as too large again; lowering it
// or saving it unchanged leaves them failed.
func TestRaisingTheMediaLimitRequeuesOversizedImages(t *testing.T) {
	s, path := openSyncSettingsStore(t)
	ctx := context.Background()
	if got, _ := s.SyncSettings(ctx); got.MediaMaxMegabytes != 10 || got.MediaMaxBytes() != 10<<20 {
		t.Fatalf("default=%d", got.MediaMaxMegabytes)
	}
	const at = "2026-11-20T00:00:00.000Z"
	for _, row := range []struct{ id, status, code string }{
		{"oversized", "failed", "media_response_oversized"},
		{"invalid", "failed", "media_invalid_image"},
		{"ready", "ready", "media_response_oversized"},
	} {
		testutil.Exec(t, path, `INSERT INTO media_assets(id,source,source_url,status,last_error,last_checked_at,retry_attempts,created_at,updated_at) VALUES(?,'bilibili',?,?,?,?,1,?,?)`,
			row.id, "https://i0.hdslb.com/bfs/album/"+row.id+".png", row.status, row.code, at, at, at)
	}
	state := func() string {
		var got string
		if err := s.db.QueryRow(`SELECT group_concat(id||'='||status||'/'||COALESCE(last_error,'-')||'/'||COALESCE(last_checked_at,'-'),',') FROM (SELECT * FROM media_assets ORDER BY id)`).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	const before = "invalid=failed/media_invalid_image/" + at + ",oversized=failed/media_response_oversized/" + at + ",ready=ready/media_response_oversized/" + at
	settings := DefaultSyncSettings()
	for _, limit := range []int{0, 51} {
		settings.MediaMaxMegabytes = limit
		if err := s.SaveSyncSettings(ctx, settings); !errors.Is(err, ErrWorkflowValidation) {
			t.Fatalf("limit %d: err=%v", limit, err)
		}
	}
	for _, limit := range []int{10, 5} {
		settings.MediaMaxMegabytes = limit
		if err := s.SaveSyncSettings(ctx, settings); err != nil {
			t.Fatal(err)
		}
		if got := state(); got != before {
			t.Fatalf("limit %d changed the queue: %s", limit, got)
		}
	}
	settings.MediaMaxMegabytes = 25
	if err := s.SaveSyncSettings(ctx, settings); err != nil {
		t.Fatal(err)
	}
	if got := state(); got != "invalid=failed/media_invalid_image/"+at+",oversized=pending/-/-,ready=ready/media_response_oversized/"+at {
		t.Fatalf("raised: %s", got)
	}
	if got, _ := s.SyncSettings(ctx); got.MediaMaxBytes() != 25<<20 {
		t.Fatalf("stored=%d", got.MediaMaxMegabytes)
	}
}
