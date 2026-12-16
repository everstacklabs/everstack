package executors

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	agenttools "github.com/everstacklabs/everstack/internal/agents/runtime/tools"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

func TestAttachSyntheticToolsKeepsReservedStoredAgentSandboxName(t *testing.T) {
	loopInput := &agentrt.LoopInput{}
	agent := &agentConfig{
		ID: "agent-1",
		RuntimeConfig: map[string]interface{}{
			"sandbox": map[string]interface{}{
				"enabled": true,
				"name":    "sbx_stored",
			},
		},
	}
	executor := &AgentExecutor{SandboxManager: &sandbox.SandboxManager{}}
	executor.attachSyntheticTools(context.Background(), agent, loopInput, "session-1", "tenant-a", nil, time.Now())
	if loopInput.Interceptor == nil {
		t.Fatal("sandbox tools were not attached")
	}
	found := false
	for _, tool := range loopInput.Tools {
		if tool == "sandbox_shell" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("tools = %#v, want sandbox_shell", loopInput.Tools)
	}
}

type protectedWorkflowMachine struct{ sandbox.ProductionPolicy }

func (protectedWorkflowMachine) EnabledFor(string) bool { return true }
func (protectedWorkflowMachine) CheckWorkload(_ context.Context, tenant string, _ []string, sessions []string, approved string) error {
	if tenant == "tenant" && approved == "" && slices.Contains(sessions, "production") {
		return sandbox.ErrProductionForbidden
	}
	return sandbox.ErrProductionUnavailable
}

func TestWorkflowAgentCannotUseProductionLink(t *testing.T) {
	manager := &sandbox.SandboxManager{}
	manager.SetProductionPolicy(protectedWorkflowMachine{})
	executor := &AgentExecutor{SandboxManager: manager}
	loop := &agentrt.LoopInput{}
	agent := &agentConfig{ID: "agent", RuntimeConfig: map[string]any{"sandbox": map[string]any{
		"enabled": true, "linked_session_id": "production",
	}}}
	executor.attachSyntheticTools(t.Context(), agent, loop, "workflow", "tenant", nil, time.Now())
	ti, ok := loop.Interceptor.(*agenttools.ToolInterceptor)
	if !ok || !ti.IsSyntheticTool("sandbox_shell") {
		t.Fatal("missing workflow sandbox tool")
	}
	_, err := ti.ExecuteSyntheticTool(t.Context(), "sandbox_shell", `{"command":"true"}`)
	if !errors.Is(err, sandbox.ErrAgentProduction) {
		t.Fatalf("workflow got %v, want production refusal", err)
	}
}
