package sandbox

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

var ErrAgentProduction = errors.New("This machine runs a production app. Work in another sandbox, then deploy.")

type unlistedAgentWakeKey struct{}

// WithUnlistedAgentWake keeps the legacy trooper lookup for an unlisted
// sender. It cannot grant access if that lookup resolves a listed machine.
func WithUnlistedAgentWake(ctx context.Context) context.Context {
	return context.WithValue(ctx, unlistedAgentWakeKey{}, true)
}

// AgentTarget covers the different ways an agent can reach a machine:
// the current session, a linked session, or its persistent workspace.
type AgentTarget struct {
	SessionID, LinkedSessionID, AgentID, SandboxID string
}

// CheckAgentTarget is independent of the credentials that started the run.
// Check both the live handles and cold mappings before provisioning can
// recover or replace a workspace. Never retain an allow decision across tools.
func (m *SandboxManager) CheckAgentTarget(ctx context.Context, tenant string, target AgentTarget) error {
	if !m.ProductionEnabled(tenant) {
		return nil
	}
	var ids, sessions []string
	if target.SandboxID != "" {
		ids = append(ids, target.SandboxID)
	}
	if target.SessionID != "" {
		sessions = append(sessions, target.SessionID)
		ids = append(ids, "sbx_"+target.SessionID)
	}
	if target.LinkedSessionID != "" {
		sessions = append(sessions, target.LinkedSessionID)
	}
	if target.AgentID != "" {
		sessions = append(sessions, "trp-"+target.AgentID)
		ids = append(ids, "wks_"+target.AgentID, "sbx_trp-"+target.AgentID)
	}
	if len(sessions) != 0 {
		scope := TenantInstanceScope{TenantID: tenant}
		m.mu.RLock()
		live := []*Instance{m.troopers[target.AgentID]}
		for _, session := range sessions {
			live = append(live, m.instances[session])
		}
		for _, inst := range live {
			if inst == nil {
				continue
			}
			if !scope.MatchesInstance(inst) {
				m.mu.RUnlock()
				return ErrSessionOwnedElsewhere
			}
			ids = append(ids, inst.ID)
		}
		m.mu.RUnlock()
	}
	if len(sessions) == 0 && len(ids) == 0 {
		return nil
	}
	err := m.production.CheckWorkload(ctx, tenant, ids, sessions, "")
	if errors.Is(err, ErrProductionForbidden) {
		return ErrAgentProduction
	}
	if err != nil {
		return ErrProductionUnavailable
	}
	return nil
}

func (m *SandboxManager) checkLinkedTarget(ctx context.Context, tenant string, entry *RegistryEntry, owner string) error {
	if entry.TenantID != "" && entry.TenantID != tenant {
		return errors.New("linked sandbox belongs to a different tenant")
	}
	if m.production != nil && owner == "" {
		// Registry hits carry only the backend tenant. Resolve the exact
		// machine before probing the guest or populating the live cache.
		if m.db == nil {
			return ErrProductionUnavailable
		}
		lookup, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := m.db.GetContext(lookup, &owner, `SELECT COALESCE(NULLIF(instance_id,''),tenant_id)
            FROM sandbox_instances WHERE id=$1 AND tenant_id=$2`, entry.SandboxID, tenant)
		cancel()
		if errors.Is(err, sql.ErrNoRows) {
			return ErrSessionOwnedElsewhere
		}
		if err != nil {
			return ErrProductionUnavailable
		}
	}
	if m.productionOwnerMismatch(tenant, owner) {
		return ErrSessionOwnedElsewhere
	}
	return m.CheckAgentTarget(ctx, tenant, AgentTarget{SandboxID: entry.SandboxID})
}

// Use the actual resolved guest for agent adapters that work with a session
// handle. Controllers, stored automations and authorized human actions do
// not enter through the agent adapter.
func (m *SandboxManager) checkAgentInstance(ctx context.Context, inst *Instance) error {
	if m == nil || m.production == nil || !IsAgentSandbox(ctx) {
		return nil
	}
	if inst == nil || inst.ID == "" {
		return ErrProductionUnavailable
	}
	tenant := inst.EffectiveTenantID()
	if tenant == "" {
		return ErrProductionUnavailable
	}
	return m.CheckAgentTarget(ctx, tenant, AgentTarget{SandboxID: inst.ID})
}
