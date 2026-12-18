package tools

import (
	"context"
	"slices"
	"testing"

	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/stretchr/testify/require"
)

type protectedToolTarget struct {
	sandbox.ProductionPolicy
	id string
}

func (*protectedToolTarget) EnabledFor(string) bool { return true }
func (p *protectedToolTarget) CheckWorkload(_ context.Context, _ string, ids, sessions []string, approved string) error {
	if approved != "" {
		return sandbox.ErrProductionUnavailable
	}
	if slices.Contains(ids, p.id) || slices.Contains(sessions, p.id) {
		return sandbox.ErrProductionForbidden
	}
	return nil
}

func TestProductionToolIntegration(t *testing.T) {
	m := &sandbox.SandboxManager{}
	policy := &protectedToolTarget{id: "other"}
	m.SetProductionPolicy(policy)
	session := &SandboxSessionContext{Manager: m, TenantID: "tenant", SessionID: "turn"}
	ti := NewToolInterceptor(nil)
	for _, h := range NewSandboxHandlers(session) {
		ti.RegisterHandler(h)
	}
	session.AddPortURL("https://app.example.test")
	t.Run("port URLs", func(t *testing.T) { require.Equal(t, []string{"https://app.example.test"}, ti.CollectExposedURLs()) })
	t.Run("channel cron binding", func(t *testing.T) {
		h, ok := ti.Handlers["schedule_cron"].(*SandboxCronHandler)
		require.True(t, ok)
		require.Same(t, session, h.Ctx)
	})
	policy.id = "turn"
	for name := range ti.Handlers {
		_, err := ti.ExecuteSyntheticTool(t.Context(), name, "{}")
		require.ErrorIs(t, err, sandbox.ErrAgentProduction, name)
		require.EqualError(t, err, "This machine runs a production app. Work in another sandbox, then deploy.")
	}
}

func TestProductionSkillRefusal(t *testing.T) {
	manager := &sandbox.SandboxManager{}
	manager.SetProductionPolicy(&protectedToolTarget{id: "turn"})
	h := &UseSkillHandler{
		SandboxCtx:      &SandboxSessionContext{Manager: manager, TenantID: "tenant", SessionID: "turn"},
		AvailableSkills: []agentrt.SkillEntry{{Name: "demo", Content: "in memory"}},
	}
	result, err := h.Execute(t.Context(), map[string]any{"skill_name": "demo"})
	require.ErrorIs(t, err, sandbox.ErrAgentProduction)
	require.Empty(t, result)
}

func TestProductionBrowserChecksCachedSidecar(t *testing.T) {
	manager := &sandbox.SandboxManager{}
	policy := &protectedToolTarget{id: "other"}
	manager.SetProductionPolicy(policy)
	b := &BrowserSessionContext{SandboxCtx: &SandboxSessionContext{Manager: manager, TenantID: "tenant", SessionID: "current"}, sandboxID: "previous"}
	h := &tracedBrowserHandler{bctx: b, SyntheticToolHandler: &testSyntheticHandler{name: "browser_observe"}}
	result, err := h.Execute(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, "ok", result)
	policy.id = "previous"
	_, err = h.Execute(t.Context(), nil)
	require.ErrorIs(t, err, sandbox.ErrAgentProduction)
	b.resetBrowser()
	_, err = h.Execute(t.Context(), nil)
	require.NoError(t, err)
}
