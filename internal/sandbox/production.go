package sandbox

import (
	"context"
	"database/sql"
	"errors"
)

// External actors that reach the manager without the Agents ownership
// middleware (SSH, CLI and job execution) share this policy. Controllers use
// the manager's normal lifecycle methods, never an "anonymous is trusted" rule.
type ProductionPolicy interface {
	CheckMachines(context.Context, string, []string, bool) error
	CheckVolumeMounts(context.Context, *sql.Tx, string, []string) error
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

func (m *SandboxManager) ProductionEnabled() bool {
	return m != nil && m.production != nil
}

// CheckMachineWrite accepts an already resolved machine or an automation's
// stored machine and session. Never expose database errors to a caller.
func (m *SandboxManager) CheckMachineWrite(ctx context.Context, tenant, id, session string) error {
	if !m.ProductionEnabled() {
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
