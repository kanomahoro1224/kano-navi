package sqlite

import (
	"strconv"
	"testing"

	"github.com/yexca/kano-navi/backend/internal/testutil"
)

func TestPushUpgradeKeepsExistingHarmonySubscriptions(t *testing.T) {
	ctx := t.Context()
	path := testutil.NewSnapshot(t)
	store, err := OpenAdminWrites(path)
	if err != nil {
		t.Fatal(err)
	}
	before := PushDevice{DeviceID: "phone", Token: "example-huawei", Platform: "harmonyos", Locale: "ja", Enabled: true, NotifyLive: true}
	if err = store.RegisterPushDevice(ctx, before); err != nil {
		t.Fatal(err)
	}
	for _, ddl := range []string{
		"DROP TABLE push_events", "DROP INDEX push_devices_fcm_idx",
		"ALTER TABLE push_devices DROP COLUMN fcm_token", "ALTER TABLE push_devices DROP COLUMN push_since",
	} {
		if _, err = store.DB().ExecContext(ctx, ddl); err != nil {
			t.Fatal(err)
		}
	}
	store.Close()

	store, err = OpenStandalone(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if devices, err := store.PushDevices(ctx); err != nil || len(devices) != 1 || devices[0] != before {
		t.Fatalf("upgraded devices=%+v err=%v", devices, err)
	}
	if err = store.AppendPushEvents(ctx, []PushEvent{{ID: "first", Payload: []byte("{}")}}); err != nil {
		t.Fatal(err)
	}
	// Switching platforms cannot reuse a Harmony token for an Android v2 send.
	if err = store.RegisterPushDevice(ctx, PushDevice{DeviceID: "phone", Platform: "android", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if devices, err := store.PushDevices(ctx); err != nil || len(devices) != 1 || devices[0].Token != "" {
		t.Fatalf("token inherited: %+v err=%v", devices, err)
	}
	if page, err := store.ReadPushEvents(ctx, "phone", 0); err != nil || page.Seq != 1 || len(page.Events) != 0 {
		t.Fatalf("page=%+v err=%v", page, err)
	}
}

func TestPushFirstDeliveryAfterQueueRestore(t *testing.T) {
	for _, reset := range []bool{false, true} {
		t.Run("reset_sequence="+strconv.FormatBool(reset), func(t *testing.T) {
			store, err := OpenAdminWrites(testutil.NewSnapshot(t))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			ctx := t.Context()
			appendEvents := func(ids ...string) {
				t.Helper()
				var batch []PushEvent
				for _, id := range ids {
					batch = append(batch, PushEvent{ID: id, Payload: []byte("{}")})
				}
				if err := store.AppendPushEvents(ctx, batch); err != nil {
					t.Fatal(err)
				}
			}
			register := func(id string) {
				t.Helper()
				if err := store.RegisterPushDevice(ctx, PushDevice{DeviceID: id, Platform: "android", Enabled: true}); err != nil {
					t.Fatal(err)
				}
			}
			appendEvents("old")
			register("existing")
			if _, err := store.DB().ExecContext(ctx, "DELETE FROM push_events"); err != nil {
				t.Fatal(err)
			}
			if reset {
				if _, err := store.DB().ExecContext(ctx, "DELETE FROM sqlite_sequence WHERE name='push_events'"); err != nil {
					t.Fatal(err)
				}
			}
			page, err := store.ReadPushEvents(ctx, "existing", 1)
			if err != nil {
				t.Fatal(err)
			}
			register("new")
			appendEvents("first", "second")
			register("late")
			appendEvents("third")
			for id, since := range map[string]int64{"existing": page.Seq, "new": 0} {
				next, err := store.ReadPushEvents(ctx, id, since)
				if err != nil || next.Resync || len(next.Events) != 3 || next.Events[0].ID != "first" || next.Events[2].ID != "third" {
					t.Errorf("device=%s since=%d next=%+v err=%v", id, since, next, err)
				}
			}
			if late, err := store.ReadPushEvents(ctx, "late", 0); err != nil || late.Resync || len(late.Events) != 1 || late.Events[0].ID != "third" {
				t.Errorf("late registration=%+v err=%v", late, err)
			}
		})
	}
}

func TestPushRetentionAndAndroidRegistration(t *testing.T) {
	store, err := OpenAdminWrites(testutil.NewSnapshot(t))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := t.Context()
	register := func(id, hw, fcm string, on bool) {
		t.Helper()
		if err := store.RegisterPushDevice(ctx, PushDevice{DeviceID: id, Platform: "android", Enabled: on, Token: hw, FCMToken: fcm}); err != nil {
			t.Fatal(err)
		}
	}
	register("a", "", "", true)
	register("b", "", "", true)
	register("a", "h1", "", true)
	register("a", "", "f1", true)
	register("a", "h2", "f2", true)
	check := func(hw, fcm string) {
		t.Helper()
		devices, err := store.PushDevices(ctx)
		if err != nil || len(devices) != 2 {
			t.Fatalf("devices=%+v err=%v", devices, err)
		}
		for _, d := range devices {
			if d.DeviceID == "a" && (d.Token != hw || d.FCMToken != fcm) {
				t.Fatalf("a=%+v", d)
			}
		}
	}
	if err := store.ClearFCMToken(ctx, "f1"); err != nil {
		t.Fatal(err)
	}
	check("h2", "f2")
	if err := store.DeletePushDevices(ctx, []string{"h2"}); err != nil {
		t.Fatal(err)
	}
	check("", "f2")
	register("a", "h3", "", true)
	if err := store.ClearFCMToken(ctx, "f2"); err != nil {
		t.Fatal(err)
	}
	check("h3", "")
	rows := make([]PushEvent, PushRetention+1)
	for i := range rows {
		rows[i] = PushEvent{ID: strconv.Itoa(i), Payload: []byte("{}")}
	}
	register("b", "", "", false)
	if err := store.AppendPushEvents(ctx, rows); err != nil {
		t.Fatal(err)
	}
	page, err := store.ReadPushEvents(ctx, "a", 0)
	if err != nil || !page.Resync || page.Seq != PushRetention+1 || len(page.Events) != 0 {
		t.Fatalf("resync=%+v err=%v", page, err)
	}
	page, err = store.ReadPushEvents(ctx, "a", 1)
	if err != nil || page.Resync || len(page.Events) != pushPageSize || page.Seq != 1+pushPageSize || page.Events[0].Seq != 2 {
		t.Fatalf("oldest retained page=%+v err=%v", page, err)
	}
	register("b", "", "", true)
	page, err = store.ReadPushEvents(ctx, "b", 0)
	if err != nil || page.Resync || len(page.Events) != 0 || page.Seq != PushRetention+1 {
		t.Fatalf("re-enabled page=%+v err=%v", page, err)
	}
	// Restoring devices with an empty event table must not put clients in a
	// tight loop returning resync=true for the cursor they just received.
	if _, err = store.DB().ExecContext(ctx, "DELETE FROM push_events"); err != nil {
		t.Fatal(err)
	}
	page, err = store.ReadPushEvents(ctx, "b", page.Seq)
	if err != nil || !page.Resync || page.Seq != 0 {
		t.Fatalf("rewind=%+v err=%v", page, err)
	}
	page, err = store.ReadPushEvents(ctx, "b", page.Seq)
	if err != nil || page.Resync || page.Seq != 0 {
		t.Fatalf("repeated resync=%+v err=%v", page, err)
	}
}
