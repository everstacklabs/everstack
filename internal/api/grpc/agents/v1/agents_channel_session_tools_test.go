package v1

import (
	"testing"

	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	agenttools "github.com/everstacklabs/everstack/internal/agents/runtime/tools"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/memory"
	agentsquery "github.com/everstacklabs/everstack/internal/query/handlers/agents"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// offeredChannelTools builds a channel session for the agent and returns the
// tool names the model would be sent, plus the interceptor that serves them.
func offeredChannelTools(t *testing.T, agent *agentsquery.AgentDefinitionReadModel, setup ...func(*Server)) (map[string]bool, *agenttools.ToolInterceptor) {
	t.Helper()
	s := CreateServer()
	for _, fn := range setup {
		fn(s)
	}
	s.SetSandboxManager(&sandbox.SandboxManager{})
	s.sessionMgr = &agentrt.SessionManager{}
	registry := gw.NewRegistry()
	s.engine = agentrt.NewEngine(registry, gw.NewRouter(registry, nil), nil)

	swt := &agentsquery.SessionWithTurns{Session: agentsquery.AgentSessionReadModel{ID: "chat", TenantID: agent.TenantID}}
	result, err := s.buildChannelSessionLoop(t.Context(), "chat", agent.TenantID, "hi", agent, swt, false)
	require.NoError(t, err)

	interceptor, ok := result.loopInput.Interceptor.(*agenttools.ToolInterceptor)
	require.True(t, ok)
	defs, err := interceptor.BuildToolDefinitions(t.Context(), agent.TenantID, result.loopInput.Tools)
	require.NoError(t, err)
	offered := make(map[string]bool, len(defs))
	for _, def := range defs {
		offered[def.Function.Name] = true
	}
	return offered, interceptor
}

// The console saves an agent's tools list without runtime tool names, so a
// chat session must offer the sandbox tools on its own. With an empty list it
// used to offer none of them, and the bot could not reach its sandbox.
func TestChannelSessionOffersSandboxTools(t *testing.T) {
	agent := &agentsquery.AgentDefinitionReadModel{
		ID: uuid.NewString(), TenantID: uuid.NewString(), Model: "test",
		LifecycleMode: "persistent",
	}
	offered, _ := offeredChannelTools(t, agent)
	for _, name := range []string{
		"sandbox_shell", "sandbox_write_file", "sandbox_read_file",
		"sandbox_list_ports", "sandbox_expose_port", "schedule_cron", "web_fetch",
	} {
		require.True(t, offered[name], "%s should be offered in a chat session", name)
	}
}

func TestChannelSessionHonorsDisabledRuntimeTools(t *testing.T) {
	agent := &agentsquery.AgentDefinitionReadModel{
		ID: uuid.NewString(), TenantID: uuid.NewString(), Model: "test",
		LifecycleMode: "persistent",
		Config:        []byte(`{"disabled_runtime_tools":["sandbox_expose_port"]}`),
	}
	offered, interceptor := offeredChannelTools(t, agent)
	require.True(t, offered["sandbox_shell"])
	require.False(t, offered["sandbox_expose_port"], "a disabled tool must not be offered")
	require.False(t, interceptor.IsSyntheticTool("sandbox_expose_port"), "a disabled tool must not be callable")
}

func TestChannelSessionWithoutSandboxOffersNoSandboxTools(t *testing.T) {
	agent := &agentsquery.AgentDefinitionReadModel{ID: uuid.NewString(), TenantID: uuid.NewString(), Model: "test"}
	offered, _ := offeredChannelTools(t, agent)
	require.True(t, offered["web_fetch"])
	require.False(t, offered["sandbox_shell"])
}

// Memory tools are offered whenever the instance has a memory backend, as in
// console chat. Building the session only reads their definitions, so the
// backends here are placeholders that are never called.
func TestChannelSessionOffersMemoryTools(t *testing.T) {
	withMemory := func(s *Server) {
		s.memoryStore = struct{ memory.VectorStore }{}
		s.memoryEmbedder = struct{ memory.EmbedderInterface }{}
	}
	agent := &agentsquery.AgentDefinitionReadModel{ID: uuid.NewString(), TenantID: uuid.NewString(), Model: "test"}
	offered, _ := offeredChannelTools(t, agent, withMemory)
	require.True(t, offered["memory_store"])
	require.True(t, offered["memory_query"])

	agent.Config = []byte(`{"disabled_runtime_tools":["memory_store"]}`)
	offered, interceptor := offeredChannelTools(t, agent, withMemory)
	require.True(t, offered["memory_query"])
	require.False(t, offered["memory_store"])
	require.False(t, interceptor.IsSyntheticTool("memory_store"))
}
