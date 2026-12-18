package v1

import (
	"context"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	sandboxlc "github.com/everstacklabs/everstack/internal/orchestrator/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/lib/pq"
)

func (s *Server) enrichSandboxInstances(ctx context.Context, tenantID string, instances []*agentspb.SandboxInstance) {
	s.applyAgentSandboxState(ctx, tenantID, instances)
	s.applyLastComputeCost(ctx, tenantID, instances)
}

// Closing a run clears the live billing timestamps in the same transaction
// that records its cost. Read the last settled window for this page in one
// query. Never reprice it from the machine's current size or today's rates.
func (s *Server) applyLastComputeCost(ctx context.Context, tenantID string, instances []*agentspb.SandboxInstance) {
	if s.db == nil || tenantID == "" {
		return
	}
	candidates := make(map[string]*agentspb.SandboxInstance)
	ids := make([]string, 0, len(instances))
	for _, inst := range instances {
		if inst.GetTenantId() != tenantID || inst.Id == "" || inst.BillingStartedAt != nil ||
			inst.RuntimeState == sandbox.PublicLifecycleRunning || inst.RuntimeState == sandbox.PublicRuntimeIdle {
			continue
		}
		candidates[inst.Id] = inst
		ids = append(ids, inst.Id)
	}
	if len(ids) == 0 {
		return
	}

	ctx, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
	defer cancel()
	var charges []struct {
		ID   string  `db:"sandbox_id"`
		Cost float64 `db:"cost_total_usd"`
	}
	if err := s.db.SelectContext(ctx, &charges, `
		SELECT DISTINCT ON (sandbox_id) sandbox_id, cost_total_usd
		FROM sandbox_usage_records
		WHERE tenant_id = $1 AND sandbox_id = ANY($2)
		ORDER BY sandbox_id, period_start DESC, period_end DESC, id DESC`,
		tenantID, pq.Array(ids)); err != nil {
		// History is optional. Keep the inventory available and the cost
		// absent on a failed read, distinct from an actual zero-cost run.
		if ctx.Err() != context.Canceled {
			logger.WithFields("error", err.Error()).Warn("sandbox: could not load last compute costs")
		}
		return
	}
	for i := range charges {
		if inst := candidates[charges[i].ID]; inst != nil {
			inst.LastComputeCostUsd = &charges[i].Cost
		}
	}
}

// applyAgentSandboxState refines running workspaces with the agent turn
// signal. The legacy manager also records sleeping on the agent when it
// preserves a stopped workspace. Require both sides of the binding and the
// tenant to agree, and never override a transition or change the machine.
func (s *Server) applyAgentSandboxState(ctx context.Context, tenantID string, instances []*agentspb.SandboxInstance) {
	if s.db == nil || tenantID == "" {
		return
	}
	candidates := make(map[string]*agentspb.SandboxInstance)
	var ids []string
	for _, inst := range instances {
		if inst.GetTenantId() == tenantID && inst.Id != "" && inst.AgentId != "" &&
			(inst.RuntimeState == sandbox.PublicLifecycleRunning || inst.RuntimeState == sandbox.PublicLifecycleStopped) {
			candidates[inst.Id] = inst
			ids = append(ids, inst.Id)
		}
	}
	if len(ids) == 0 {
		return
	}

	// Batch by the text sandbox IDs. A legacy, non-UUID agent_id in the
	// inventory would make PostgreSQL reject an entire UUID array lookup.
	// Verify the reverse agent binding for every match below.
	ctx, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
	defer cancel()
	var agents []struct {
		ID        string `db:"id"`
		SandboxID string `db:"sandbox_id"`
		State     string `db:"lifecycle_status"`
	}
	err := s.db.SelectContext(ctx, &agents, `
		SELECT id, sandbox_id, lifecycle_status FROM agent_definitions
		WHERE tenant_id = $1 AND sandbox_id = ANY($2)
		  AND lifecycle_status IN ($3, $4) AND deleted_at IS NULL`,
		tenantID, pq.Array(ids), sandboxlc.AgentStateIdle, sandboxlc.AgentStateSleeping)
	if err != nil {
		return
	}
	for _, agent := range agents {
		inst := candidates[agent.SandboxID]
		if inst == nil || inst.AgentId != agent.ID {
			continue
		}
		switch {
		case inst.RuntimeState == sandbox.PublicLifecycleRunning && agent.State == sandboxlc.AgentStateIdle:
			inst.RuntimeState = sandbox.PublicRuntimeIdle
		case inst.RuntimeState == sandbox.PublicLifecycleStopped && agent.State == sandboxlc.AgentStateSleeping:
			inst.RuntimeState = sandbox.PublicRuntimeSleeping
		}
	}
}
