package agents

import (
	"strings"
	"testing"

	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

func TestSessionStatusTextCoversEveryEnumValue(t *testing.T) {
	expected := map[agentsv1.SessionStatus]string{
		agentsv1.SessionStatus_SESSION_STATUS_UNSPECIFIED:          "unknown",
		agentsv1.SessionStatus_SESSION_STATUS_CREATED:              "created",
		agentsv1.SessionStatus_SESSION_STATUS_RUNNING:              "running",
		agentsv1.SessionStatus_SESSION_STATUS_WAITING_FOR_INPUT:    "waiting_for_input",
		agentsv1.SessionStatus_SESSION_STATUS_WAITING_FOR_APPROVAL: "waiting_for_approval",
		agentsv1.SessionStatus_SESSION_STATUS_COMPLETED:            "completed",
		agentsv1.SessionStatus_SESSION_STATUS_FAILED:               "failed",
		agentsv1.SessionStatus_SESSION_STATUS_CANCELLED:            "cancelled",
		agentsv1.SessionStatus_SESSION_STATUS_HIBERNATED:           "hibernated",
	}
	if len(expected) != len(agentsv1.SessionStatus_name) {
		t.Fatalf("status mapping covers %d values, enum defines %d", len(expected), len(agentsv1.SessionStatus_name))
	}
	for number, enumName := range agentsv1.SessionStatus_name {
		status := agentsv1.SessionStatus(number)
		want, ok := expected[status]
		if !ok {
			t.Fatalf("missing mapping for %s", enumName)
		}
		if got := sessionStatusText(status); got != want {
			t.Fatalf("sessionStatusText(%s) = %q, want %q", enumName, got, want)
		}
	}
}

func TestModelRoutingHintNamesProviderAndModelCommands(t *testing.T) {
	got := withHint("model not found: missing-model")
	for _, want := range []string{"evs providers add <name>", "evs models list", "model"} {
		if !strings.Contains(got, want) {
			t.Fatalf("hint missing %q: %s", want, got)
		}
	}
}
