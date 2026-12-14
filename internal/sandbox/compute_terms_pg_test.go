package sandbox

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
)

func TestPGComputePriceChangesDoNotRewriteElapsedTime(t *testing.T) {
	db := migratedpg.New(t, "compute_terms")
	source := func(cpu float64, tier string) *SandboxManager {
		mgr := &SandboxManager{db: db, globalConfig: GlobalSandboxConfig{Pricing: SandboxPricingConfig{Currency: "USD", Enabled: true, CPUPerHourUSD: cpu, TierMultipliers: map[string]float64{"pro": 0.5}}}}
		mgr.SetManagedMachineProfilesRequired(true)
		mgr.SetTenantTierResolver(func(tenant string) string { require.Equal(t, "tenant", tenant); return tier })
		return mgr
	}
	original := source(1, "pro")
	revised := source(2, "free")
	start := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Second)
	inst := &Instance{ID: "sb", Config: InstanceConfig{TenantID: "tenant", SessionID: "session", Image: "img", CPULimit: 1}, Backend: "docker", Status: StatusRunning, BillingStartedAt: start, CreatedAt: start}
	original.persistInstance(inst)
	var captured bool
	require.NoError(t, db.Get(&captured, `SELECT billing_terms IS NOT NULL FROM sandbox_instances WHERE id='sb'`))
	require.True(t, captured)
	read := func(m *SandboxManager, when time.Time) ComputeSnapshot {
		t.Helper()
		result, err := m.TenantComputeSnapshot(t.Context(), db, []string{"tenant"}, when)
		require.NoError(t, err)
		return result
	}
	at := start.Add(time.Hour)
	first := read(original, at)
	require.Equal(t, 0.5, first.TotalUSD)
	// A different gateway with a new rate card and a different membership
	// tier observes the exact same interval after a restart.
	revised.persistInstance(inst)
	if got := read(revised, at); got != first {
		t.Errorf("unchanged window repriced: %+v -> %+v", first, got)
	}
	if live, seconds := revised.liveAccruedCostAt(t.Context(), "tenant", at); live.TotalUSD != 0.5 || seconds != 3600 {
		t.Errorf("live repriced: %v over %d", live, seconds)
	}
	report, err := revised.ComputeUsage(t.Context(), db, "tenant", UsageRange{Start: start, End: at, Limit: 10})
	require.NoError(t, err)
	require.Equal(t, first.TotalUSD, report.EstimatedUSD)
	require.True(t, revised.recordUsageSnapshot(t.Context(), "sb", start, at, EventSandboxError, "confirmed", 0, 0))
	after := read(revised, at)
	require.Equal(t, first.TotalUSD, after.TotalUSD)
	require.Equal(t, first.Seconds, after.Seconds)
	require.Zero(t, after.ActiveUSD)
	var stored struct {
		Rate       float64 `db:"rate"`
		Tier       string  `db:"tier"`
		Multiplier float64 `db:"mul"`
	}
	require.NoError(t, db.Get(&stored, `SELECT (pricing->>'cpu_per_hour_usd')::float8 AS rate,pricing->>'tier' AS tier,(pricing->>'tier_multiplier')::float8 AS mul FROM sandbox_usage_records WHERE sandbox_id='sb'`))
	require.Equal(t, 1.0, stored.Rate)
	require.Equal(t, "pro", stored.Tier)
	require.Equal(t, 0.5, stored.Multiplier)
	inst.BillingStartedAt = at.Add(time.Hour)
	revised.persistInstance(inst)
	next := read(revised, inst.BillingStartedAt.Add(time.Hour))
	require.Equal(t, 2.0, next.ActiveUSD)
	require.Equal(t, 2.5, next.TotalUSD)
}

func TestPGComputeFirstVerifiedPriceWinsAndFailedLookupCannotBillList(t *testing.T) {
	db := migratedpg.New(t, "compute_terms_retry")
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	_, err := db.Exec(`INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,status,config,billing_started_at)
 VALUES('legacy','session','org','docker','img','running','{"cpu_limit":1,"billing_terms":{"tier":"free"}}',$1)`, start)
	require.NoError(t, err)
	source := func(rate float64) *SandboxManager {
		m := &SandboxManager{db: db, globalConfig: GlobalSandboxConfig{Pricing: SandboxPricingConfig{CPUPerHourUSD: rate, TierMultipliers: map[string]float64{"pro": 0.5}}}}
		m.SetManagedMachineProfilesRequired(true)
		m.SetComputeTierResolver(func(context.Context, string) (string, error) { return "pro", nil })
		return m
	}
	unavailable := source(10)
	unavailable.SetComputeTierResolver(func(context.Context, string) (string, error) { return "", errors.New("pricing service unavailable") })
	end := start.Add(30 * time.Minute)
	_, err = unavailable.InstanceComputeSnapshot(t.Context(), db, end)
	require.ErrorContains(t, err, "pricing service unavailable")
	require.False(t, unavailable.recordUsageSnapshot(t.Context(), "legacy", start, end, EventSandboxError, "gone", 0, 0))
	var pinned bool
	require.NoError(t, db.Get(&pinned, `SELECT billing_ended_at=$1 AND billing_terms IS NULL AND NOT EXISTS(SELECT FROM sandbox_usage_records)
   FROM sandbox_instances WHERE id='legacy'`, end))
	require.True(t, pinned, "end must be durable even when the price is unavailable")

	type result struct {
		snapshot ComputeSnapshot
		err      error
	}
	gate := make(chan struct{})
	ch := make(chan result, 8)
	for i := range cap(ch) {
		m := source(float64(2 + 2*(i%2)))
		go func() {
			<-gate
			snap, err := m.InstanceComputeSnapshot(t.Context(), db, end.Add(time.Hour))
			ch <- result{snap, err}
		}()
	}
	close(gate)
	var winner float64
	for i := range cap(ch) {
		got := <-ch
		require.NoError(t, got.err)
		require.Equal(t, int64(1800), got.snapshot.Seconds)
		if i == 0 {
			winner = got.snapshot.TotalUSD
			require.Contains(t, []float64{0.5, 1}, winner)
		}
		require.Equal(t, winner, got.snapshot.TotalUSD)
	}
	// An older or buggy writer must not unpin the active quote. An outage
	// after pinning must not delay a close or change the price.
	_, err = db.Exec(`UPDATE sandbox_instances SET billing_terms=NULL WHERE id='legacy'`)
	require.NoError(t, err)
	require.True(t, unavailable.recordUsageSnapshot(t.Context(), "legacy", start, end.Add(time.Hour), EventSandboxError, "gone", 0, 0))
	var ok bool
	require.NoError(t, db.Get(&ok, `SELECT billing_terms IS NULL AND billing_started_at IS NULL AND billing_ended_at IS NULL AND
 (SELECT COUNT(*)=1 AND MAX(cost_total_usd)=$1 AND MAX(duration_seconds)=1800 FROM sandbox_usage_records)
 FROM sandbox_instances WHERE id='legacy'`, winner))
	require.True(t, ok)
}

func TestPGComputeUpgradeReadWithOneConnection(t *testing.T) {
	db := migratedpg.New(t, "usage_price_read")
	db.SetMaxOpenConns(1)
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	_, err := db.Exec(`INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,status,config,billing_started_at)
 VALUES('legacy','session','org','docker','img','running','{"cpu_limit":1}',$1)`, start)
	require.NoError(t, err)
	m := &SandboxManager{db: db, globalConfig: GlobalSandboxConfig{Pricing: SandboxPricingConfig{CPUPerHourUSD: 2, Enabled: true}}}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	report, err := m.ComputeUsage(ctx, db, "org", UsageRange{Start: start, End: start.Add(30 * time.Minute), Limit: 10})
	require.NoError(t, err)
	require.Equal(t, 1.0, report.EstimatedUSD)
}
