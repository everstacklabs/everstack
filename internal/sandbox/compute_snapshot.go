package sandbox

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// ComputeSnapshot combines priced closed windows and current allocations
// from one MVCC snapshot. Do not derive a billable residual from separately
// rounded gross, CPU and memory counters.
type ComputeSnapshot struct {
	active                                sandboxUsageCostBreakdown
	ActiveSeconds                         int64
	ActiveUSD                             float64
	Seconds                               int64
	TotalUSD, CPUUSD, MemoryUSD, OtherUSD float64
}

// InstanceComputeSnapshot is for the installed gateway's own database only.
func (m *SandboxManager) InstanceComputeSnapshot(ctx context.Context, db *sqlx.DB, at time.Time) (ComputeSnapshot, error) {
	return m.computeSnapshot(ctx, db, nil, at)
}

// TenantComputeSnapshot requires explicit tenant ids on a managed gateway.
func (m *SandboxManager) TenantComputeSnapshot(ctx context.Context, db *sqlx.DB, tenants []string, at time.Time) (ComputeSnapshot, error) {
	if len(tenants) == 0 {
		return ComputeSnapshot{}, fmt.Errorf("compute snapshot requires a tenant")
	}
	for _, id := range tenants {
		if id == "" {
			return ComputeSnapshot{}, fmt.Errorf("empty compute snapshot tenant")
		}
	}
	return m.computeSnapshot(ctx, db, tenants, at)
}

func (m *SandboxManager) computeSnapshot(ctx context.Context, db *sqlx.DB, tenants []string, at time.Time) (ComputeSnapshot, error) {
	if db == nil || at.IsZero() {
		return ComputeSnapshot{}, fmt.Errorf("compute source not configured")
	}
	// Closing a run atomically writes the ledger and clears the start.
	// Querying both sides in a single statement prevents a missing window
	// during close. A routing cache fallback can include already closed runs.
	var rows []struct {
		ID       string       `db:"sandbox_id"`
		Terms    []byte       `db:"billing_terms"`
		Tenant   string       `db:"tenant_id"`
		Config   []byte       `db:"config"`
		Start    sql.NullTime `db:"started"`
		End      sql.NullTime `db:"ended"`
		Duration int64        `db:"duration"`
	}
	if err != nil {
		return ComputeSnapshot{}, fmt.Errorf("read compute windows: %w", err)
	}
	var total ComputeSnapshot
	for _, r := range rows {
		if !r.Start.Valid {
			total.Seconds += r.Duration
			continue
		}
		if m == nil {
			return ComputeSnapshot{}, fmt.Errorf("cannot price allocations before sandbox startup")
		}
		cfg, err := parseInstanceConfig(r.Config)
		if err != nil {
			return ComputeSnapshot{}, fmt.Errorf("decode compute window: %w", err)
		}
		terms, err := m.termsForMeter(ctx, db, r.ID, r.Tenant, r.Start.Time, r.Terms)
		if err != nil {
			return ComputeSnapshot{}, fmt.Errorf("read compute terms: %w", err)
		}
		end := at
		if r.End.Valid && r.End.Time.Before(end) {
			end = r.End.Time
		}
		total.ActiveSeconds += seconds
		total.ActiveUSD = total.active.TotalUSD
		total.Seconds += seconds
	}
	return total, ctx.Err()
}
