package sandbox

import (
	"context"
	"errors"
)

var errJobMoved = errors.New("job skipped: the session now points to a different machine running a production app")

type storedJobKey struct{}

// The scheduler, authenticated webhook handler and boot-time warmup bind
// to the saved machine ID. Manual execution still checks the caller.
func (m *SandboxManager) storedJob(ctx context.Context, tenant, id, session string) (context.Context, error) {
	if !m.ProductionEnabled(tenant) {
		return ctx, nil
	}
	ctx = context.WithValue(ctx, storedJobKey{}, id)
	if live, ok := m.GetInstance(session); ok && live != nil {
		return ctx, m.checkJobMachine(ctx, tenant, live)
	}
	// Without a live handle, check the durable session and the ID that
	// auto-recreate would adopt before it can change a machine.
	err := m.production.CheckWorkload(ctx, tenant, []string{"sbx_" + session}, []string{session}, id)
	return ctx, jobPolicyError(err)
}

func (m *SandboxManager) checkJobMachine(ctx context.Context, tenant string, inst *Instance) error {
	if !m.ProductionEnabled(tenant) && !m.ProductionEnabled(inst.EffectiveTenantID()) {
		return nil
	}
	if !(TenantInstanceScope{TenantID: tenant}).MatchesInstance(inst) {
		return ErrSessionOwnedElsewhere
	}
	if approved, _ := ctx.Value(storedJobKey{}).(string); approved != "" && inst.ID == approved {
		return nil
	}
	return jobPolicyError(m.production.CheckWorkload(ctx, tenant, []string{inst.ID}, nil, ""))
}

func jobPolicyError(err error) error {
	if errors.Is(err, ErrProductionForbidden) {
		return errJobMoved
	}
	if err != nil {
		return ErrProductionUnavailable
	}
	return nil
}
