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
	check := func(cutoff time.Time, want bool) {
		t.Helper()
		tx, err := db.BeginTxx(t.Context(), &sql.TxOptions{ReadOnly: true})
		require.NoError(t, err)
		defer tx.Rollback()
		var clean bool
		require.NoError(t, tx.Get(&clean, strings.ReplaceAll(string(query), ":'snapshot_utc'", "$1"), cutoff))
		require.Equal(t, want, clean)
	}
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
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
