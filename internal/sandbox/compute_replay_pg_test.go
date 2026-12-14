package sandbox

import (
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
)

func TestPGSandboxReplayRequiresKnownClosedWindows(t *testing.T) {
	db := migratedpg.New(t, "compute_replay")
	query, err := os.ReadFile("scripts/qualification/sandbox-allowance-windows.sql")
	require.NoError(t, err)
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	from := start.Add(-time.Hour)
	check := func(cutoff time.Time, want bool) {
		t.Helper()
		tx, err := db.BeginTxx(t.Context(), &sql.TxOptions{ReadOnly: true})
		require.NoError(t, err)
		defer tx.Rollback()
		var clean bool
		require.NoError(t, tx.Get(&clean, strings.NewReplacer(":'snapshot_utc'", "$1", ":'history_from_utc'", "$2").Replace(string(query)), cutoff, from))
		require.Equal(t, want, clean)
	}
	end := start.Add(3 * time.Minute)
	cutoff := end.Add(time.Hour)
	check(cutoff, false)
	m := &SandboxManager{db: db, globalConfig: GlobalSandboxConfig{Pricing: SandboxPricingConfig{
		Enabled: true, Currency: "USD", CPUPerHourUSD: .0504, MemoryGBPerHourUSD: .0162,
	}}}
	for _, id := range []string{"one", "two"} {
		m.persistInstance(&Instance{ID: id, Config: InstanceConfig{TenantID: "tenant", SessionID: id, Image: "img", CPULimit: 1, MemoryMB: 1024}, Backend: "docker", Status: StatusRunning, BillingStartedAt: start, CreatedAt: start})
		check(cutoff, false)
		require.True(t, m.recordUsageSnapshot(t.Context(), id, start, end, EventSandboxError, "gone", 0, 0))
		check(cutoff, true)
	}
	check(start, false)
	// Exercise the JSON layout written before the precision upgrade.
	exec := func(query string) { t.Helper(); _, err := db.Exec(query); require.NoError(t, err) }
	// Unsupported old activity cannot change a settled allowance delta
	// if it both closed and was recorded before the first possible term.
	makeOld := func(created time.Time) {
		t.Helper()
		_, err := db.Exec(`INSERT INTO sandbox_usage_records
			(sandbox_id,session_id,tenant_id,backend,lifecycle_event,period_start,period_end,duration_seconds,created_at)
			VALUES ('prior','old','tenant','docker','stop',$1,$2,3600,$3)`,
			from.Add(-2*time.Hour), from.Add(-time.Hour), created)
		require.NoError(t, err)
	}
	makeOld(from.Add(-time.Minute))
	check(cutoff, true)
	makeOld(from)
	check(cutoff, false)
	exec(`DELETE FROM sandbox_usage_records WHERE sandbox_id='prior'`)
	exec(`UPDATE sandbox_usage_records SET pricing=pricing-'hourly_usd_times_seconds'`)
	check(cutoff, true)
	exec(`UPDATE sandbox_usage_records SET pricing=jsonb_set(pricing,'{cost_breakdown,disk_usd}','0.000001')`)
	check(cutoff, false)
	exec(`UPDATE sandbox_usage_records SET pricing=pricing #- '{cost_breakdown,disk_usd}'`)
	check(cutoff, false)
	exec(`UPDATE sandbox_usage_records SET pricing=jsonb_set(pricing,'{cost_breakdown,disk_usd}','0')`)
	check(cutoff, true)
	exec(`UPDATE sandbox_usage_records SET sandbox_id='one',period_start=period_start+interval '10 seconds',period_end=period_end+interval '10 seconds' WHERE sandbox_id='two'`)
	check(cutoff, false)
}
