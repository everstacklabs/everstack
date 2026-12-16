package sandbox

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// External actors that reach the manager without the Agents ownership
// middleware (SSH, CLI and job execution) share this policy. Controllers use
// the manager's normal lifecycle methods, never an "anonymous is trusted" rule.
type ProductionPolicy interface {
	EnabledFor(instance string) bool
	CheckMachines(context.Context, string, []string, bool) error
	CheckVolumeMounts(context.Context, *sql.Tx, string, string, []string) error
	CheckSession(context.Context, string, string, []string, bool) error
	CheckWorkload(context.Context, string, []string, []string, string) error
}

var (
	ErrProductionForbidden   = errors.New("production changes require an owner or admin with sandbox access")
	ErrProductionUnavailable = errors.New("production access check unavailable")
)

// SetProductionPolicy is called at startup, before accepting external work.
func (m *SandboxManager) SetProductionPolicy(policy ProductionPolicy) {
	m.production = policy
}

// HasProductionPolicy is for lookups that must resolve the actual owner
// before they can select the tenant policy.
func (m *SandboxManager) HasProductionPolicy() bool { return m != nil && m.production != nil }

func (m *SandboxManager) ProductionEnabled(tenant string) bool {
	return m.HasProductionPolicy() && m.production.EnabledFor(tenant)
}

// Backend discovery and revival return a backend tenant, without the
// platform instance ID. Restore it before caching or persisting the guest.
func (m *SandboxManager) restoreProductionOwner(inst *Instance, owner string) {
	if m.productionOwnerMismatch(inst.Config.TenantID, owner) {
		inst.InstanceID = owner
	}
}

func (m *SandboxManager) productionOwnerMismatch(tenant, owner string) bool {
	return owner != "" && owner != tenant && (m.ProductionEnabled(owner) || m.ProductionEnabled(tenant))
}

// CheckMachineWrite accepts an already resolved machine or an automation's
// stored machine and session. Never expose database errors to a caller.
func (m *SandboxManager) CheckMachineWrite(ctx context.Context, tenant, id, session string) error {
	if !m.ProductionEnabled(tenant) {
		return nil
	}
	var err error
	if session != "" {
		ids := []string{id}
		if inst, ok := m.GetInstance(session); ok && inst != nil {
			if !(TenantInstanceScope{TenantID: tenant}).MatchesInstance(inst) {
				return ErrProductionForbidden
			}
			ids = append(ids, inst.ID)
		}
		err = m.production.CheckSession(ctx, tenant, session, ids, false)
	} else {
		err = m.production.CheckMachines(ctx, tenant, []string{id}, false)
	}
	if err != nil && !errors.Is(err, ErrProductionForbidden) {
		return ErrProductionUnavailable
	}
	return err
}

const ProductionRecheckInterval = 20 * time.Second

// ConnectionReview belongs to one already authenticated connection. Never
// use the transient failure allowance for initial admission or a new channel.
type ConnectionReview struct{ failures int }

func (r *ConnectionReview) Keep(err, unavailable error) bool {
	if err == nil {
		r.failures = 0
		return true
	}
	if !errors.Is(err, unavailable) {
		return false
	}
	r.failures++
	return r.failures < 3
}

// LiveControlPort checks a newer sidecar config than the persisted snapshot.
// A placement may already hold database locks needed by a manager writer.
func (m *SandboxManager) LiveControlPort(tenant, id string, port int) (bool, error) {
	if m == nil {
		return false, nil
	}
	if !m.mu.TryRLock() {
		return false, ErrProductionUnavailable
	}
	defer m.mu.RUnlock()
	inst := m.instancesBySandbox[id]
	if inst == nil || !(TenantInstanceScope{TenantID: tenant}).MatchesInstance(inst) {
		return false, nil
	}
	b := inst.Config.BrowserSidecar
	return b != nil && (port == b.CDPPort || port == b.StreamPort), nil
}
