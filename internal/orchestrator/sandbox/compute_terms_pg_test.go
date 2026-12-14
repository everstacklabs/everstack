package lifecycle

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

type priceCaptureBackend struct{ sandbox.Backend }

func (priceCaptureBackend) Name() string                                      { return "docker" }
func (priceCaptureBackend) List(context.Context) ([]*sandbox.Instance, error) { return nil, nil }
func (priceCaptureBackend) Create(_ context.Context, id string, c sandbox.InstanceConfig) (*sandbox.Instance, error) {
	return &sandbox.Instance{ID: id, Config: c, CreatedAt: time.Now(), Status: sandbox.StatusRunning}, nil
}

func TestPGReconcilerCapturesPriceOfDurableOwner(t *testing.T) {
	db := pgscratch.New(t, "opening_price")
	pgscratch.MustExec(t, db, sandboxInstancesDDL, `CREATE TABLE runtime_config(section text,tenant_id text,config jsonb)`)
	repo := NewRepository(db)
	seedSandbox(t, repo, "box", sbxOrgA, StateCreating)
	pgscratch.MustExec(t, db, `UPDATE sandbox_instances SET desired_state='running',config='{"session_id":"old","tenant_id":"old","cpu_limit":1,"billing_terms":{"tier":"free"}}'`)
	m := sandbox.NewManager(priceCaptureBackend{}, sandbox.GlobalSandboxConfig{Pricing: sandbox.SandboxPricingConfig{Enabled: true, CPUPerHourUSD: 4, TierMultipliers: map[string]float64{"pro": .5}}})
	t.Cleanup(func() { m.SeedSessionsForTest(nil); _ = m.DestroyAll(context.Background()) })
	m.SetComputeTierResolver(func(_ context.Context, id string) (string, error) {
		if id == sbxOrgA {
			return "pro", nil
		}
		return "free", nil
	})
	row, err := repo.GetByID(t.Context(), "box")
	require.NoError(t, err)
	loader := &sandbox.SandboxManager{}
	loader.SetDBForTest(db)
	cfg, session, err := loader.GetInstanceConfig(t.Context(), "box")
	require.NoError(t, err)
	if cfg.TenantID != sbxOrgA || session != row.SessionID {
		t.Errorf("restored an obsolete price identity: %s/%s", cfg.TenantID, session)
	}
	next, err := Step(t.Context(), m, row)
	require.NoError(t, err)
	require.True(t, next.BillingStartedAt.Valid)
	require.NotEmpty(t, next.BillingTerms)
	require.NoError(t, repo.ApplyTransition(t.Context(), "", next))
	stored, err := repo.GetByID(t.Context(), "box")
	require.NoError(t, err)
	require.True(t, stored.BillingStartedAt.Valid)
	m.SetComputeTierResolver(func(context.Context, string) (string, error) { return "free", nil })
	cost, seconds, err := m.AccruedCostForWindow(t.Context(), sbxOrgA, sandbox.InstanceConfig{CPULimit: 1}, stored.BillingStartedAt.Time, stored.BillingStartedAt.Time.Add(time.Hour), stored.BillingTerms)
	require.NoError(t, err)
	require.Equal(t, int64(3600), seconds)
	require.Equal(t, 2.0, cost)
}
