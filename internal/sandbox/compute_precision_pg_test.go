package sandbox

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
)

func TestPGComputeRoundsOnceAcrossOpenAndClosed(t *testing.T) {
	db := migratedpg.New(t, "compute_rounding")
	test := func(tenant string, seconds int, windows int, rate float64, want int64) {
		t.Helper()
		m := &SandboxManager{db: db, globalConfig: GlobalSandboxConfig{Pricing: SandboxPricingConfig{
			Enabled: true, Currency: "USD", MemoryGBPerHourUSD: rate,
		}}}
		m.SetManagedMachineProfilesRequired(true)
		start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
		end := start.Add(time.Duration(seconds) * time.Second)
		ids := make([]string, windows)
		for i := range ids {
			ids[i] = fmt.Sprintf("%s-%d", tenant, i)
			m.persistInstance(&Instance{ID: ids[i], Config: InstanceConfig{TenantID: tenant, SessionID: ids[i], Image: "img", CPULimit: 1, MemoryMB: 1024}, Backend: "docker", Status: StatusRunning, BillingStartedAt: start, CreatedAt: start})
		}
		check := func(closed int) {
			t.Helper()
			snap, err := m.TenantComputeSnapshot(t.Context(), db, []string{tenant}, end)
			require.NoError(t, err)
			require.Equal(t, int64(windows*seconds), snap.Seconds)
			require.Equal(t, int64((windows-closed)*seconds), snap.ActiveSeconds)
			gross, memory := snap.TotalMicros, snap.MemoryMicros
			if gross != want || memory != want {
				t.Errorf("%s after %d closures: gross=%d memory=%d want both %d (%.18g USD)", tenant, closed, gross, memory, want, snap.MemoryUSD)
			}
		}
		check(0)
		for i, id := range ids {
			require.True(t, m.recordUsageSnapshot(t.Context(), id, start, end, EventSandboxError, "gone", 0, 0))
			check(i + 1)
		}
	}
	// The default memory price is 4.5 microdollars per GiB-second.
	test("five", 5, 1, .0162, 23)
	// Three recurring fractions together make exactly half a microdollar.
	test("thirds", 1, 3, .0006, 1)
	test("below", 1, 3, .0005999999999, 0)
	// Fractional prices must not get rounded per window.
	test("combined", 1, 2, .0162, 9)
}

func TestPGComputeRetainsLegacyAmountsAndIntegerPrecision(t *testing.T) {
	db := migratedpg.New(t, "compute_legacy_precision")
	_, err := db.Exec(`INSERT INTO sandbox_usage_records(sandbox_id, session_id, tenant_id, backend, lifecycle_event, period_start, period_end, duration_seconds,pricing,cost_total_usd)
	VALUES
	('old','s','mixed','docker','stop',now()-'1 second'::interval,now(),1,'{}',.125),
	('before','s','mixed','docker','stop',now()-'1 second'::interval,now(),1,'{"cost_breakdown":{"cpu_usd":0.25,"memory_usd":0.5}}',1.0),
	('exact','s','large','docker','stop',now()-'1 second'::interval,now(),1,
	  jsonb_build_object('hourly_usd_times_seconds',jsonb_build_object('cpu',9007199254740993::numeric*3600/1000000,'gross',9007199254740993::numeric*3600/1000000,'memory',0,'other',0)),
	  9007199254.740993)`)
	require.NoError(t, err)
	m := &SandboxManager{db: db}
	got, err := m.TenantComputeSnapshot(t.Context(), db, []string{"mixed"}, time.Now())
	require.NoError(t, err)
	require.Equal(t, int64(1_125_000), got.TotalMicros)
	require.Equal(t, int64(250_000), got.CPUMicros)
	require.Equal(t, int64(500_000), got.MemoryMicros)
	require.Equal(t, int64(375_000), got.OtherMicros)
	got, err = m.TenantComputeSnapshot(t.Context(), db, []string{"large"}, time.Now())
	require.NoError(t, err)
	require.Equal(t, int64(1<<53+1), got.TotalMicros)
	require.Equal(t, got.TotalMicros, got.CPUMicros)
}

func TestAccrualRoundsResourceMetersIndependently(t *testing.T) {
	p := DefaultGlobalSandboxConfig().Pricing
	p.PlatformFeePerHourUSD = .0018
	start := time.Now()
	a, seconds := accrueCompute(InstanceConfig{CPULimit: 1, MemoryMB: 1024, DiskMB: 70 * 1024}, start, start.Add(5*time.Second), p, .93)
	require.Equal(t, int64(5), seconds)
	// Five seconds of the discounted rate on 1 vCPU, 1 GiB and 55
	// weighted GiB beyond the included disk and marginal tier.
	require.Equal(t, map[string]string{"cpu": "0.23436", "memory": "0.07533", "other": "0.050989203", "gross": "0.360679203"}, a.stored())
}
