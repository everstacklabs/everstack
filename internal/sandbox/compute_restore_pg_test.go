package sandbox

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
)

func TestPGRestoredComputeKeepsOriginalCeilingAndQuote(t *testing.T) {
	db := migratedpg.New(t, "compute_restore")
	manager := func(rate float64) *SandboxManager {
		m := &SandboxManager{db: db, instances: map[string]*Instance{}, instancesBySandbox: map[string]*Instance{}, globalConfig: GlobalSandboxConfig{
			Pricing: SandboxPricingConfig{Enabled: true, Currency: "USD", CPUPerHourUSD: rate}}}
		m.SetManagedMachineProfilesRequired(true)
		return m
	}
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	at := start.Add(time.Hour)
	cfg := InstanceConfig{TenantID: "owner", SessionID: "run", Image: "image", CPULimit: 4, MemoryMB: 8192, DiskMB: 20480, Metered: &MeteredResources{CPULimit: 1}}
	original := &Instance{ID: "sandbox", Backend: "docker", Config: cfg, Status: StatusRunning, CreatedAt: start, BillingStartedAt: start}
	manager(1).persistInstance(original)
	restarted := manager(3)
	check := func(kind string, inst *Instance) {
		t.Helper()
		require.NotNil(t, inst)
		cost, seconds, err := restarted.AccruedCostForWindow(t.Context(), inst.Config.TenantID, inst.Config, inst.BillingStartedAt, at, inst.OpeningRates())
		require.NoError(t, err)
		if cost != 1 || seconds != 3600 {
			t.Errorf("%s shows %v over %d seconds, want one billable vCPU at the original $1 rate", kind, cost, seconds)
		}
	}
	loaded, err := restarted.LookupInstanceByIDFromDBScoped(t.Context(), original.ID, "owner")
	require.NoError(t, err)
	check("database lookup", loaded)
	require.True(t, restarted.warmInstanceCache())
	check("cold cache", restarted.instances["run"])

	// Backend labels carry a machine size but no platform billing ceiling.
	// SetDB hydrates this object and re-persists it before warming the cache.
	restored := *original
	restored.BillingStartedAt = time.Time{}
	restored.Config.Metered = nil
	restarted.instances["run"] = &restored
	restarted.instancesBySandbox[restored.ID] = &restored
	restarted.hydrateRestoredInstanceMetadataFromDB()
	restarted.persistInstance(&restored)
	require.True(t, restarted.warmInstanceCache())
	check("backend discovery", &restored)
	// A late refresh from another gateway has stale labels for the
	// same allocation. It cannot erase the original billing ceiling.
	stale := restored
	stale.Config.CPULimit = 8
	stale.Config.Metered = nil
	stale.openingQuote = nil
	restarted.persistInstance(&stale)
	fromSession, err := restarted.lookupInstanceBySessionFromDB(t.Context(), "run")
	require.NoError(t, err)
	check("stale refresh", fromSession)
	snap, err := restarted.InstanceComputeSnapshot(t.Context(), db, at)
	require.NoError(t, err)
	require.Equal(t, int64(1_000_000), snap.CPUMicros)
	require.True(t, restarted.recordUsageSnapshot(t.Context(), original.ID, start, at, EventSandboxError, "gone", 0, 0))
	closed, err := restarted.InstanceComputeSnapshot(t.Context(), db, at)
	require.NoError(t, err)
	require.Equal(t, snap.CPUMicros, closed.CPUMicros)
	// A new allocation under the same ID can have a different size.
	stale.BillingStartedAt = at.Add(time.Minute)
	stale.Config.CPULimit = 2
	restarted.persistInstance(&stale)
	next, err := restarted.InstanceComputeSnapshot(t.Context(), db, stale.BillingStartedAt.Add(time.Hour))
	require.NoError(t, err)
	require.Equal(t, int64(7_000_000), next.CPUMicros)
}
