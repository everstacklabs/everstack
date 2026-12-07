package trigger

import (
	"context"
	"errors"
	"testing"

	"github.com/everstacklabs/everstack/internal/onboarding/onboardingtest"
)

type onboardingTriggerStore struct{ workflowExecutionTestStore }

func (*onboardingTriggerStore) CountRunningExecutions(context.Context, string) (int, error) {
	return 0, nil
}
func (*onboardingTriggerStore) IncrementFailures(context.Context, string) (int, error) { return 1, nil }
func (*onboardingTriggerStore) OpenCircuit(context.Context, string) error              { return nil }

type onboardingWorkflowRunner struct{ fail bool }

func (r onboardingWorkflowRunner) RunWorkflow(context.Context, string, string, string) (string, error) {
	if r.fail {
		return "", errors.New("failed")
	}
	return "execution", nil
}

func TestOnboardingWebhookSuccessOnly(t *testing.T) {
	for _, tc := range []struct {
		name               string
		kind               TriggerType
		fail, skip, marked bool
	}{
		{"webhook", TriggerWebhook, false, false, true}, {"cron", TriggerCron, false, false, false}, {"event", TriggerEvent, false, false, false}, {"failed", TriggerWebhook, true, false, false}, {"skipped", TriggerWebhook, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := onboardingtest.Install(t)
			executor := NewExecutor(&onboardingTriggerStore{}, nil, nil, nil)
			executor.SetWorkflowRunner(onboardingWorkflowRunner{fail: tc.fail})
			trigger := &Trigger{ID: "trigger", TenantID: "tenant", WorkflowID: "workflow", Type: tc.kind, MaxConcurrent: 1}
			if tc.skip {
				trigger.CircuitState = CircuitOpen
			}
			if err := executor.Execute(context.Background(), trigger, nil); err != nil {
				t.Fatal(err)
			}
			if tc.marked {
				r.Want(t, "tenant", "a3")
				if err := executor.Execute(context.Background(), trigger, nil); err != nil {
					t.Fatal(err)
				}
			}
			r.None(t)
		})
	}
}
