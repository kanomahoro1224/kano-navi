package alerts

import (
	"context"
	"testing"
	"time"

	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
	"github.com/yexca/kano-navi/backend/internal/workflow"
)

// sourceDown fails every read of one source; the processing steps after it
// succeed with nothing to do.
type sourceDown string

func (s sourceDown) Execute(_ context.Context, in workflow.StepInput) (workflow.AttemptResult, error) {
	if in.StepID == string(s) {
		return workflow.AttemptResult{}, workflow.NewStepError(string(s)+"_source_failed", workflow.ErrDependency)
	}
	return workflow.AttemptResult{Status: "succeeded"}, nil
}

// A source whose every scheduled read fails opens run_failed_streak, though
// each of its runs completed the processing and reconcile steps after the
// failed read.
func TestFailingSourceReadsOpenTheStreak(t *testing.T) {
	store := openStore(t)
	service, now := newTestService(t, store, true, Signals{})
	configure(t, service)
	enableSchedule(t, store, "x", now.at.Add(-4*time.Hour))
	at := now.at.Add(-3 * time.Hour)
	executor := &workflow.Executor{
		Store: store, Steps: sourceDown("x"), MaxAttempts: 1,
		Clock:           func() time.Time { at = at.Add(time.Second); return at },
		SyntheticSteps:  map[string]bool{"x": true, "media": true, "schedule": true, "translate": true, "reconcile": true},
		TolerateFailure: map[string]bool{"x": true, "translate": true},
	}
	for range 3 {
		run, err := executor.Run(context.Background(), sqlite.WorkflowDefinition{ID: sqlite.SourceScheduleWorkflow("x"), Steps: workflow.SourceChains["x"]}, workflow.TriggerScheduler, "")
		if err != nil {
			t.Fatal(err)
		}
		if last := run.Steps[len(run.Steps)-1]; last.StepID != "reconcile" || last.Status != "succeeded" {
			t.Fatalf("reconcile=%+v", last)
		}
		at = at.Add(30 * time.Minute)
	}
	service.Tick(context.Background())
	found := incidents(t, store)
	if len(found) != 1 || found[0].Rule != RuleRunFailedStreak || found[0].Subject != "x" || detailInt(found[0].Detail, "runs") != 3 || found[0].Detail["error"] != "dependency_unavailable" {
		t.Fatalf("incidents=%+v", found)
	}
}

func relatedAccounts(t *testing.T, store *sqlite.Store, handles ...string) {
	value := "["
	for index, handle := range handles {
		if index > 0 {
			value += ","
		}
		value += `{"handle":"` + handle + `","keywords":["synthetic"]}`
	}
	exec(t, store, `INSERT INTO app_settings(key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, sqlite.XRelatedSetting, value+"]", "2026-11-01T00:00:00.000Z")
}

// The related accounts' timer is checked for staleness only while it has an
// account to read; its freshness is the latest successful account read.
func TestRelatedAccountsGoStaleOnlyWithAnAccount(t *testing.T) {
	store := openStore(t)
	service, now := newTestService(t, store, false, Signals{})
	configure(t, service)
	enableSchedule(t, store, sqlite.XRelatedStep, now.at.Add(-30*time.Hour))
	service.Tick(context.Background())
	if found := incidents(t, store); len(found) != 0 {
		t.Fatalf("no related account opened %+v", found)
	}
	relatedAccounts(t, store, "synthetic_related")
	exec(t, store, `INSERT INTO sync_state(source,account_id,last_success_at) VALUES(?,?,?)`, sqlite.XRelatedSource, "synthetic_related", sqlite.ISOTime(now.at.Add(-26*time.Hour)))
	service.Tick(context.Background())
	found := incidents(t, store)
	if len(found) != 1 || found[0].Rule != RuleSourceStale || found[0].Subject != sqlite.XRelatedStep || detailInt(found[0].Detail, "hours") != 26 || found[0].Detail["lastReadAt"] == nil {
		t.Fatalf("incidents=%+v", found)
	}
	exec(t, store, `UPDATE sync_state SET last_success_at=? WHERE source=?`, sqlite.ISOTime(now.at.Add(-time.Hour)), sqlite.XRelatedSource)
	service.Tick(context.Background())
	if found = incidents(t, store); found[0].Status != "resolved" {
		t.Fatalf("incident=%+v", found[0])
	}
}

// The dynamics listing needs the Bilibili login: it is checked for staleness
// only while the login can read, and never when SKIP_* turns it off.
func TestBilibiliDynamicsGoStaleOnlyWhileTheLoginReads(t *testing.T) {
	read := sqlite.ISOTime(time.Date(2026, 11, 20, 1, 0, 0, 0, time.UTC))
	cases := []struct {
		name    string
		signals Signals
		stale   bool
	}{
		{"no Bilibili account", Signals{}, false},
		{"no usable login", Signals{BilibiliDynamics: func(context.Context) (*string, bool, error) { return nil, false, nil }}, false},
		{"turned off", Signals{SkipSources: map[string]bool{sqlite.BilibiliDynamicsSource: true}, BilibiliDynamics: func(context.Context) (*string, bool, error) { return &read, true, nil }}, false},
		{"login reads", Signals{BilibiliDynamics: func(context.Context) (*string, bool, error) { return &read, true, nil }}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := openStore(t)
			service, now := newTestService(t, store, false, tc.signals)
			configure(t, service)
			enableSchedule(t, store, sqlite.BilibiliDynamicsSource, now.at.Add(-30*time.Hour))
			service.Tick(context.Background())
			found := incidents(t, store)
			if !tc.stale {
				if len(found) != 0 {
					t.Fatalf("incidents=%+v", found)
				}
				return
			}
			if len(found) != 1 || found[0].Rule != RuleSourceStale || found[0].Subject != sqlite.BilibiliDynamicsSource || detailInt(found[0].Detail, "hours") != 26 || found[0].Detail["lastReadAt"] != read {
				t.Fatalf("incidents=%+v", found)
			}
		})
	}
}
