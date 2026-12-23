package workflow

import (
	"context"
	"testing"

	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
	"github.com/yexca/kano-navi/backend/internal/testutil"
)

// failingSteps fails the steps it names with their code and lets every other
// step succeed.
type failingSteps map[string]string

func (f failingSteps) Execute(_ context.Context, in StepInput) (AttemptResult, error) {
	if code, failing := f[in.StepID]; failing {
		return AttemptResult{}, NewStepError(code, ErrPermanent)
	}
	return AttemptResult{Status: "succeeded"}, nil
}

// A run whose every source read failed is failed, even though the processing
// steps after it completed, so its schedule's failures reach the streak alert;
// a run with one source read that served stays partial.
func TestRunFailsWhenEverySourceReadFailed(t *testing.T) {
	s, err := sqlite.OpenWorkflowCore(testutil.NewSnapshot(t), true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	tolerate := map[string]bool{"x": true, "youtube": true, "translate": true}
	declared := map[string]bool{"x": true, "youtube": true, "media": true, "schedule": true, "translate": true, "reconcile": true}
	cases := []struct {
		name     string
		workflow string
		steps    []string
		failing  failingSteps
		status   string
		code     string
	}{
		{"source schedule whose read failed", sqlite.SourceScheduleWorkflow("x"), SourceChains["x"], failingSteps{"x": "x_source_failed"}, "failed", "permanent"},
		{"every source failed", sqlite.AdhocFetchWorkflow, []string{"x", "youtube", "media", "translate"}, failingSteps{"x": "x_source_failed", "youtube": "youtube_source_failed"}, "failed", "permanent"},
		{"one source served", sqlite.AdhocFetchWorkflow, []string{"x", "youtube", "media", "translate"}, failingSteps{"x": "x_source_failed"}, "partial", ""},
		{"processing failure without a source", sqlite.AdhocFetchWorkflow, []string{"media", "translate"}, failingSteps{"translate": "translate_failed"}, "partial", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			executor := &Executor{Store: s, Steps: tc.failing, MaxAttempts: 1, SyntheticSteps: declared, TolerateFailure: tolerate}
			run, err := executor.Run(context.Background(), sqlite.WorkflowDefinition{ID: tc.workflow, Steps: tc.steps}, TriggerScheduler, "")
			if err != nil {
				t.Fatal(err)
			}
			code := ""
			if run.ErrorCode != nil {
				code = *run.ErrorCode
			}
			if run.Status != tc.status || code != tc.code {
				t.Fatalf("status=%s code=%q, want %s %q", run.Status, code, tc.status, tc.code)
			}
			// Every step after a tolerated failure still ran.
			for _, step := range run.Steps {
				if _, failing := tc.failing[step.StepID]; !failing && step.Status != "succeeded" {
					t.Fatalf("step %s=%s", step.StepID, step.Status)
				}
			}
			if last := run.Steps[len(run.Steps)-1].StepID; tc.workflow != sqlite.AdhocFetchWorkflow && last != "reconcile" {
				t.Fatalf("last step=%s", last)
			}
		})
	}
}
