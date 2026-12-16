package serve

import (
	"context"
	"testing"

	"github.com/everstacklabs/everstack/internal/adk"
	"github.com/everstacklabs/everstack/internal/agents/openaiapi/executor"
	"github.com/everstacklabs/everstack/internal/sandbox"
	eval "github.com/everstacklabs/everstack/internal/services/eval_runner"
	"github.com/everstacklabs/everstack/internal/trooper"
	"github.com/stretchr/testify/require"
)

func TestProductionAgentAdapters(t *testing.T) {
	h := hostingFixture(t)
	h.productionPool(t)
	guest := &jobGuest{ran: make(chan string, 12)}
	mgr := sandbox.NewManager(guest, sandbox.GlobalSandboxConfig{})
	t.Cleanup(func() { mgr.SeedSessionsForTest(nil); _ = mgr.DestroyAll(context.Background()) })
	mgr.SetProductionPolicy(h.store)
	mgr.SetDBForTest(h.store.DB)
	adkSandbox := adk.NewSandboxManagerAdapter(mgr, adk.AdapterConfig{})
	openAI := executor.NewManagerBackend(mgr)
	scorer := eval.NewSandboxScorer(mgr)
	persistent := trooper.NewManager(mgr, h.store.DB)
	ctx := hostingCallers[0].context(t.Context(), "one")
	for _, id := range []string{"one-main", "one-peer"} {
		inst, ok := h.manager.GetBySandboxID(id)
		require.True(t, ok)
		sid := inst.Config.SessionID
		mgr.SeedLiveInstancesForTest(map[string]*sandbox.Instance{id: inst})
		_, _, _, err := adkSandbox.Exec(ctx, sid, []string{"true"})
		require.ErrorIs(t, err, sandbox.ErrAgentProduction)
		require.ErrorIs(t, adkSandbox.WriteFile(ctx, sid, "tmp", "test"), sandbox.ErrAgentProduction)
		require.ErrorIs(t, adkSandbox.Destroy(ctx, sid), sandbox.ErrAgentProduction)
		owner := executor.Ownership{InstanceID: "one"}
		_, err = openAI.Exec(ctx, owner, id, executor.Command{Argv: []string{"true"}})
		require.ErrorIs(t, err, sandbox.ErrAgentProduction)
		require.ErrorIs(t, openAI.WriteFile(ctx, owner, id, "/workspace/one", nil), sandbox.ErrAgentProduction)
		require.ErrorIs(t, openAI.Destroy(ctx, owner, id, sid), sandbox.ErrAgentProduction)
		require.ErrorIs(t, persistent.SyncIdentityFiles(ctx, sid, trooper.IdentityFiles{}), sandbox.ErrAgentProduction)
		require.ErrorIs(t, persistent.InitDatabases(ctx, sid, trooper.DatabaseConfig{SqlitePath: "/workspace/db/file"}), sandbox.ErrAgentProduction)
		// A cached job and prefix cleanup use the session map independently of
		// the agent runtime and of the API transports.
		mgr.SeedSessionsForTest(map[string]*sandbox.Instance{"eval-run-check": inst})
		_, err = scorer.ScoreInSandbox(ctx, "run", "one", eval.ScoreConfig{ID: "check", ScorerLanguage: "python"}, eval.CodeScorerInput{})
		require.ErrorIs(t, err, sandbox.ErrAgentProduction)
		scorer.DestroyRunSandboxes(ctx, "run")
		got, exists := mgr.GetInstance("eval-run-check")
		require.True(t, exists)
		require.Same(t, inst, got)
		require.Empty(t, guest.ran)
	}
	ordinary, ok := h.manager.GetBySandboxID("one-spare")
	require.True(t, ok)
	mgr.SeedLiveInstancesForTest(map[string]*sandbox.Instance{ordinary.ID: ordinary})
	_, _, _, err := adkSandbox.Exec(ctx, ordinary.Config.SessionID, []string{"true"})
	require.NoError(t, err)
	require.Len(t, guest.ran, 1)
	require.Equal(t, "one-spare", <-guest.ran)
}
