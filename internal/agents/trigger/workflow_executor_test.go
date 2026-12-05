package trigger

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type workflowExecutionTestStore struct {
	Store
	recorded  []*Execution
	completed []Execution
}

func (s *workflowExecutionTestStore) RecordExecution(_ context.Context, execution *Execution) error {
	copy := *execution
	copy.ID = "trigger-execution-" + string(rune('0'+len(s.recorded)+1))
	execution.ID = copy.ID
	s.recorded = append(s.recorded, &copy)
	return nil
}

func (s *workflowExecutionTestStore) CompleteExecution(_ context.Context, id string, status ExecutionStatus, output, errorMessage string, durationMs int) error {
	s.completed = append(s.completed, Execution{ID: id, Status: status, OutputPreview: output, ErrorMessage: errorMessage, DurationMs: durationMs})
	return nil
}

type retryingWorkflowRunner struct {
	calls      int
	triggerIDs []string
}

func (r *retryingWorkflowRunner) RunWorkflow(ctx context.Context, _, _, _ string) (string, error) {
	r.calls++
	r.triggerIDs = append(r.triggerIDs, WorkflowTriggerIDFromContext(ctx))
	if r.calls == 1 {
		return "run-failed", errors.New("temporary failure")
	}
	return "run-success", nil
}

func TestWorkflowTriggersRetryAndRecordWorkflowExecutionID(t *testing.T) {
	store := &workflowExecutionTestStore{}
	runner := &retryingWorkflowRunner{}
	executor := NewExecutor(store, nil, nil, nil)
	executor.SetWorkflowRunner(runner)
	trigger := &Trigger{
		ID: "trigger-1", TenantID: "tenant-a", WorkflowID: "workflow-1", Name: "daily",
		MaxRetries: 1, RetryDelaySeconds: 1, TimeoutSeconds: 5,
	}
	executor.executeWorkflowWithRetries(context.Background(), trigger, "check", nil)

	if runner.calls != 2 || len(store.recorded) != 2 || len(store.completed) != 2 {
		t.Fatalf("calls=%d recorded=%d completed=%d", runner.calls, len(store.recorded), len(store.completed))
	}
	if runner.triggerIDs[0] != "trigger-1" || runner.triggerIDs[1] != "trigger-1" {
		t.Fatalf("trigger metadata ids = %v", runner.triggerIDs)
	}
	if store.completed[0].Status != StatusFailed || store.completed[1].Status != StatusCompleted {
		t.Fatalf("completion statuses = %v, %v", store.completed[0].Status, store.completed[1].Status)
	}
	if !strings.Contains(store.completed[1].OutputPreview, "run-success") {
		t.Fatalf("output preview = %q", store.completed[1].OutputPreview)
	}
}
