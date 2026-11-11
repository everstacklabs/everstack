package agents

import (
	"strings"
	"testing"
)

func TestAgentRunErrorExplainsUnavailableModel(t *testing.T) {
	err := agentRunError("claude-sonnet-5", "failed to resolve model claude-sonnet-5: model not found: claude-sonnet-5 (no provider found for model (model may not be activated or configured))")
	for _, want := range []string{"agent error: failed to resolve model", "claude-sonnet-5 is not available", "agent.yaml", "evs deploy"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error missing %q:\n%s", want, err)
		}
	}
}

func TestAgentRunErrorPassesOtherErrorsThrough(t *testing.T) {
	err := agentRunError("claude-sonnet-5", "tool call limit reached")
	if got, want := err.Error(), "agent error: tool call limit reached"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
