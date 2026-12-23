package workflow

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
	"github.com/yexca/kano-navi/backend/internal/testutil"
)

// flakyRenewStore fails the first renewal the way a busy database does and
// reports each later successful one.
type flakyRenewStore struct {
	*sqlite.Store
	calls   atomic.Int32
	renewed chan struct{}
}

func (s *flakyRenewStore) RenewWorkflowLease(ctx context.Context, l sqlite.WorkflowLease, now time.Time, ttl time.Duration) error {
	if s.calls.Add(1) == 1 {
		return sqlite.ErrWorkflowStorage
	}
	err := s.Store.RenewWorkflowLease(ctx, l, now, ttl)
	if err == nil {
		select {
		case s.renewed <- struct{}{}:
		default:
		}
	}
	return err
}

func TestATransientRenewalFailureKeepsTheRunGoing(t *testing.T) {
	s, err := sqlite.OpenWorkflowCore(testutil.NewSnapshot(t), true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	store := &flakyRenewStore{Store: s, renewed: make(chan struct{}, 1)}
	step := &blockingStep{entered: make(chan StepInput, 1), release: make(chan struct{})}
	// The lease is claimed, renewed and fenced at one frozen instant, so a slow
	// runner that delays a heartbeat past the short TTL cannot expire it; only
	// the failed renewal can stop the run.
	frozen := time.Now()
	clock := func() time.Time { return frozen }
	q := &Queue{Store: s, Executor: &Executor{Store: store, Steps: step, LeaseTTL: 300 * time.Millisecond, Clock: clock, SyntheticSteps: map[string]bool{"x": true}}}
	defer q.Close()
	r, err := q.SubmitDefinition(context.Background(), xRecent, TriggerOperator, nil)
	if err != nil {
		t.Fatal(err)
	}
	<-step.entered
	select {
	case <-store.renewed:
	case <-time.After(5 * time.Second):
		t.Fatal("no renewal after the failed one")
	}
	close(step.release)
	if got := waitRun(t, s, r.ID, "succeeded", "failed", "cancelled"); got.Status != "succeeded" {
		t.Fatalf("one failed renewal stopped the run: %s", got.Status)
	}
}

// rateLimitedStep always meets a rate limit.
type rateLimitedStep struct{ calls atomic.Int32 }

func (s *rateLimitedStep) Execute(context.Context, StepInput) (AttemptResult, error) {
	s.calls.Add(1)
	return AttemptResult{}, NewStepError("rate_limited", ErrRateLimited)
}

// stopInRetryWait runs stop once a retryable failure has put the step back to
// pending, so the run stops during the wait before the next attempt.
type stopInRetryWait struct {
	*sqlite.Store
	stop func()
}

func (s *stopInRetryWait) FinishWorkflowStep(ctx context.Context, l sqlite.WorkflowLease, step int64, attempt int, out sqlite.WorkflowOutcome, retry bool, now time.Time) error {
	err := s.Store.FinishWorkflowStep(ctx, l, step, attempt, out, retry, now)
	if err == nil && retry {
		s.stop()
	}
	return err
}

func TestAStopDuringTheRetryWaitSettlesTheWaitingStep(t *testing.T) {
	for _, tc := range []struct {
		name string
		// stop ends the run context; the store is the one the run writes to.
		stop                        func(*testing.T, *sqlite.Store, context.CancelCauseFunc)
		runStatus, stepStatus, code string
		retryable, operatorCanRetry bool
		dependentStatus             string
	}{
		{
			name:      "time limit",
			stop:      func(_ *testing.T, _ *sqlite.Store, cancel context.CancelCauseFunc) { cancel(context.DeadlineExceeded) },
			runStatus: "failed", stepStatus: "failed", code: "timeout", retryable: true, operatorCanRetry: true,
			dependentStatus: "blocked",
		},
		{
			name:      "operator cancellation",
			stop:      func(_ *testing.T, _ *sqlite.Store, cancel context.CancelCauseFunc) { cancel(nil) },
			runStatus: "cancelled", stepStatus: "cancelled", code: "cancelled",
			dependentStatus: "cancelled",
		},
		{
			// Recovery takes the expired run back first, so the lease is gone
			// and the stopped owner must not settle anything.
			name: "lost lease",
			stop: func(t *testing.T, s *sqlite.Store, cancel context.CancelCauseFunc) {
				if _, err := s.RecoverWorkflowRuns(context.Background(), time.Now().Add(time.Hour)); err != nil {
					t.Error(err)
				}
				cancel(errLeaseLost)
			},
			runStatus: "queued", stepStatus: "pending", code: "rate_limited", retryable: true,
			dependentStatus: "pending",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := sqlite.OpenWorkflowCore(testutil.NewSnapshot(t), true)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			step := &rateLimitedStep{}
			store := &stopInRetryWait{Store: s, stop: func() { tc.stop(t, s, cancel) }}
			// The wait outlasts any test, so only the stop can end it.
			e := &Executor{Store: store, Steps: step, MaxAttempts: 3, RetryDelay: time.Hour, SyntheticSteps: map[string]bool{"x": true, "schedule": true}}
			def := sqlite.WorkflowDefinition{ID: sqlite.AdhocFetchWorkflow, Steps: []string{"x", "schedule"}}
			run, err := e.PrepareDefinition(context.Background(), def, TriggerOperator, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = e.ExecuteRun(ctx, run)
			if n := step.calls.Load(); n != 1 {
				t.Fatalf("attempts=%d", n)
			}
			got, err := s.GetWorkflowRun(context.Background(), run.ID)
			if err != nil {
				t.Fatal(err)
			}
			waiting, dependent := got.Steps[0], got.Steps[1]
			// A cancelled run is never retried, so its steps' retryable flags
			// are not part of the cancellation.
			if got.Status != tc.runStatus || waiting.Status != tc.stepStatus || waiting.Status != "cancelled" && waiting.Retryable != tc.retryable || waiting.ErrorCode == nil || *waiting.ErrorCode != tc.code || dependent.Status != tc.dependentStatus {
				t.Fatalf("run=%s step=%s retryable=%v code=%v dependent=%s", got.Status, waiting.Status, waiting.Retryable, waiting.ErrorCode, dependent.Status)
			}
			// The attempt keeps the failure that started the wait.
			if a := waiting.Attempts; len(a) != 1 || a[0].ErrorCode == nil || *a[0].ErrorCode != "rate_limited" {
				t.Fatalf("attempts=%#v", a)
			}
			if !tc.operatorCanRetry {
				return
			}
			if err = s.RetryWorkflowRun(context.Background(), run.ID, time.Now()); err != nil {
				t.Fatalf("a run stopped in its retry wait cannot be retried: %v", err)
			}
		})
	}
}

// stopBeforeAStep runs stop once, right after the claim or right after the
// first step succeeds, so the run stops before its next step starts.
type stopBeforeAStep struct {
	*sqlite.Store
	afterClaim bool
	stop       func()
	stopped    atomic.Bool
}

func (s *stopBeforeAStep) ClaimWorkflowRun(ctx context.Context, id, owner string, now time.Time, ttl time.Duration) (sqlite.WorkflowLease, error) {
	lease, err := s.Store.ClaimWorkflowRun(ctx, id, owner, now, ttl)
	if err == nil && s.afterClaim && s.stopped.CompareAndSwap(false, true) {
		s.stop()
	}
	return lease, err
}

func (s *stopBeforeAStep) FinishWorkflowStep(ctx context.Context, l sqlite.WorkflowLease, step int64, attempt int, out sqlite.WorkflowOutcome, retry bool, now time.Time) error {
	err := s.Store.FinishWorkflowStep(ctx, l, step, attempt, out, retry, now)
	if err == nil && !s.afterClaim && out.Status == "succeeded" && s.stopped.CompareAndSwap(false, true) {
		s.stop()
	}
	return err
}

func TestAStopBeforeTheNextStepSettlesThatStep(t *testing.T) {
	for _, point := range []struct {
		name       string
		afterClaim bool
		// next is the step the stop kept from starting.
		next int
	}{
		{name: "between steps", next: 1},
		{name: "before the first step", afterClaim: true, next: 0},
	} {
		for _, tc := range []struct {
			name                        string
			stop                        func(*testing.T, *sqlite.Store, context.CancelCauseFunc)
			runStatus, stepStatus, code string
			retryable, operatorCanRetry bool
			dependentStatus             string
		}{
			{
				name:      "time limit",
				stop:      func(_ *testing.T, _ *sqlite.Store, cancel context.CancelCauseFunc) { cancel(context.DeadlineExceeded) },
				runStatus: "failed", stepStatus: "failed", code: "timeout", retryable: true, operatorCanRetry: true,
				dependentStatus: "blocked",
			},
			{
				name:      "operator cancellation",
				stop:      func(_ *testing.T, _ *sqlite.Store, cancel context.CancelCauseFunc) { cancel(nil) },
				runStatus: "cancelled", stepStatus: "cancelled", code: "cancelled",
				dependentStatus: "cancelled",
			},
			{
				name: "lost lease",
				stop: func(t *testing.T, s *sqlite.Store, cancel context.CancelCauseFunc) {
					if _, err := s.RecoverWorkflowRuns(context.Background(), time.Now().Add(time.Hour)); err != nil {
						t.Error(err)
					}
					cancel(errLeaseLost)
				},
				runStatus: "queued", stepStatus: "pending",
				dependentStatus: "pending",
			},
		} {
			t.Run(point.name+"/"+tc.name, func(t *testing.T) {
				s, err := sqlite.OpenWorkflowCore(testutil.NewSnapshot(t), true)
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				ctx, cancel := context.WithCancelCause(context.Background())
				defer cancel(nil)
				store := &stopBeforeAStep{Store: s, afterClaim: point.afterClaim, stop: func() { tc.stop(t, s, cancel) }}
				e := &Executor{Store: store, SyntheticSteps: map[string]bool{"x": true, "media": true, "schedule": true}}
				def := sqlite.WorkflowDefinition{ID: sqlite.AdhocFetchWorkflow, Steps: []string{"x", "media", "schedule"}}
				run, err := e.PrepareDefinition(context.Background(), def, TriggerOperator, "", nil)
				if err != nil {
					t.Fatal(err)
				}
				_, _ = e.ExecuteRun(ctx, run)
				if !store.stopped.Load() {
					t.Fatal("the run never stopped")
				}
				got, err := s.GetWorkflowRun(context.Background(), run.ID)
				if err != nil {
					t.Fatal(err)
				}
				for _, done := range got.Steps[:point.next] {
					if done.Status != "succeeded" {
						t.Fatalf("finished step %s=%s", done.StepID, done.Status)
					}
				}
				stopped, dependent := got.Steps[point.next], got.Steps[point.next+1]
				code := ""
				if stopped.ErrorCode != nil {
					code = *stopped.ErrorCode
				}
				// A cancelled run is never retried, so its steps' retryable flags
				// are not part of the cancellation.
				if got.Status != tc.runStatus || stopped.Status != tc.stepStatus || stopped.Status != "cancelled" && stopped.Retryable != tc.retryable || code != tc.code || dependent.Status != tc.dependentStatus {
					t.Fatalf("run=%s step=%s retryable=%v code=%q dependent=%s", got.Status, stopped.Status, stopped.Retryable, code, dependent.Status)
				}
				// The stopped step never started an attempt.
				if len(stopped.Attempts) != 0 {
					t.Fatalf("attempts=%#v", stopped.Attempts)
				}
				if !tc.operatorCanRetry {
					return
				}
				if err = s.RetryWorkflowRun(context.Background(), run.ID, time.Now()); err != nil {
					t.Fatalf("a run stopped before its next step cannot be retried: %v", err)
				}
				retried, err := (&Executor{Store: s, SyntheticSteps: e.SyntheticSteps}).ExecuteRun(context.Background(), mustRun(t, s, run.ID))
				if err != nil || retried == nil || retried.Status != "succeeded" {
					t.Fatalf("retry=%v err=%v", retried, err)
				}
			})
		}
	}
}

func mustRun(t *testing.T, s *sqlite.Store, id string) *Run {
	t.Helper()
	run, err := s.GetWorkflowRun(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func TestARunPastItsTimeLimitFailsAndCanBeRetried(t *testing.T) {
	s, err := sqlite.OpenWorkflowCore(testutil.NewSnapshot(t), true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	step := &blockingStep{entered: make(chan StepInput, 1), release: make(chan struct{})}
	e := &Executor{Store: s, Steps: step, SyntheticSteps: map[string]bool{"x": true}}
	run, err := e.PrepareDefinition(context.Background(), xRecent, TriggerOperator, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	// The time limit is reached once the step runs: a wall-clock deadline could
	// pass during the claim on a slow runner, before any step failed.
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	go func() {
		<-step.entered
		cancel(context.DeadlineExceeded)
	}()
	_, _ = e.ExecuteRun(ctx, run)
	got, err := s.GetWorkflowRun(context.Background(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "failed" || got.ErrorCode == nil || *got.ErrorCode != "timeout" {
		t.Fatalf("status=%s code=%v", got.Status, got.ErrorCode)
	}
	if err = s.RetryWorkflowRun(context.Background(), run.ID, time.Now()); err != nil {
		t.Fatalf("a timed-out run cannot be retried: %v", err)
	}
}
