package sandbox

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type workloadPolicy struct {
	ProductionPolicy
	protected map[string]bool
	failure   error
}

func (workloadPolicy) EnabledFor(string) bool { return true }
func (p workloadPolicy) CheckWorkload(_ context.Context, _ string, ids, sessions []string, approved string) error {
	if p.failure != nil {
		return p.failure
	}
	for _, id := range append(ids, sessions...) {
		if id != approved && p.protected[id] {
			return ErrProductionForbidden
		}
	}
	return nil
}

func TestStoredJobChecksTheActualExecTarget(t *testing.T) {
	m := &SandboxManager{}
	policy := workloadPolicy{protected: map[string]bool{"original": true, "moved": true}}
	m.SetProductionPolicy(policy)
	seed := func(id string) {
		m.SeedSessionsForTest(map[string]*Instance{"session": {ID: id, Config: InstanceConfig{TenantID: "one", SessionID: "session"}}})
	}
	seed("original")
	ctx, err := m.storedJob(t.Context(), "one", "original", "session")
	require.NoError(t, err)
	seed("moved")
	for _, kind := range []string{"cron", "webhook"} {
		_, err = m.Exec(ctx, "session", automationRequest(ExecRequest{}, "one", kind, "sample"))
		require.ErrorIs(t, err, errJobMoved)
	}
	// A move to an ordinary machine still uses the existing tenant checks.
	seed("ordinary")
	_, err = m.storedJob(t.Context(), "one", "original", "session")
	require.NoError(t, err)
	m.SeedSessionsForTest(nil)
	policy.protected["session"] = true
	_, err = m.storedJob(t.Context(), "one", "original", "session")
	require.ErrorIs(t, err, errJobMoved)
	policy.failure = errors.New("private query error")
	m.SetProductionPolicy(policy)
	_, err = m.storedJob(t.Context(), "one", "original", "session")
	require.ErrorIs(t, err, ErrProductionUnavailable)
}
