package sandbox

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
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
	// Round each lifetime meter once, without a floating-point conversion.
	TotalMicros, CPUMicros, MemoryMicros, OtherMicros int64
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
		ID       string          `db:"sandbox_id"`
		Terms    []byte          `db:"billing_terms"`
		Tenant   string          `db:"tenant_id"`
		Config   []byte          `db:"config"`
		Start    sql.NullTime    `db:"started"`
		End      sql.NullTime    `db:"ended"`
		Duration int64           `db:"duration"`
		Total    decimal.Decimal `db:"gross_x3600"`
		CPU      decimal.Decimal `db:"cpu_x3600"`
		Memory   decimal.Decimal `db:"mem_x3600"`
		Other    decimal.Decimal `db:"other_x3600"`
	}
	err := db.SelectContext(ctx, &rows, `
  WITH closed AS (
    SELECT duration_seconds,cost_total_usd,pricing->'cost_breakdown' AS amounts,
           pricing->'hourly_usd_times_seconds' AS accrued
    FROM sandbox_usage_records
    WHERE ($1::text[] IS NULL OR tenant_id=ANY($1))
  )
  SELECT ''::text AS sandbox_id,NULL::jsonb AS billing_terms,''::text AS tenant_id,NULL::jsonb AS config,NULL::timestamptz AS started,NULL::timestamptz AS ended,
      COALESCE(SUM(duration_seconds),0)::bigint AS duration,
      COALESCE(SUM(COALESCE((accrued->>'gross')::numeric, cost_total_usd::numeric*3600)),0) AS gross_x3600,
      COALESCE(SUM(COALESCE((accrued->>'cpu')::numeric, (amounts->>'cpu_usd')::numeric*3600)),0) AS cpu_x3600,
      COALESCE(SUM(COALESCE((accrued->>'memory')::numeric, (amounts->>'memory_usd')::numeric*3600)),0) AS mem_x3600,
      COALESCE(SUM(COALESCE((accrued->>'other')::numeric, 3600*CASE WHEN amounts ? 'disk_usd' AND amounts ? 'platform_usd'
        THEN (amounts->>'disk_usd')::numeric+(amounts->>'platform_usd')::numeric
        ELSE cost_total_usd::numeric-COALESCE((amounts->>'cpu_usd')::numeric,0)
          -COALESCE((amounts->>'memory_usd')::numeric,0) END)),0) AS other_x3600
  FROM closed
  UNION ALL
  SELECT s.id,s.billing_terms,s.tenant_id,jsonb_build_object('cpu_limit',s.config->'cpu_limit','memory_mb',s.config->'memory_mb',
    'disk_mb',s.config->'disk_mb','metered',s.config->'metered'),s.billing_started_at,s.billing_ended_at,0,0,0,0,0
  FROM sandbox_instances s
  WHERE ($1::text[] IS NULL OR s.tenant_id=ANY($1))
    AND s.billing_started_at IS NOT NULL AND s.destroyed_at IS NULL
    AND NOT EXISTS (SELECT FROM sandbox_usage_records u
      WHERE u.tenant_id=s.tenant_id AND u.sandbox_id=s.id AND u.period_start=s.billing_started_at)`, pq.Array(tenants))
	if err != nil {
		return ComputeSnapshot{}, fmt.Errorf("read compute windows: %w", err)
	}
	var total ComputeSnapshot
	var active computeAccrual
	var gross, cpu, memory, other decimal.Decimal
	for _, r := range rows {
		if !r.Start.Valid {
			if r.Duration < 0 || r.Duration > math.MaxInt64-total.Seconds {
				return ComputeSnapshot{}, fmt.Errorf("invalid cumulative compute time")
			}
			total.Seconds += r.Duration
			gross, cpu, memory, other = r.Total, r.CPU, r.Memory, r.Other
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
		accrual, seconds := accrueCompute(cfg, r.Start.Time, end, terms.Pricing, terms.multiplier())
		if seconds > math.MaxInt64-total.Seconds {
			return ComputeSnapshot{}, fmt.Errorf("cumulative compute time overflow")
		}
		total.ActiveSeconds += seconds
		total.Seconds += seconds
		active.cpu = active.cpu.Add(accrual.cpu)
		active.memory = active.memory.Add(accrual.memory)
		active.disk = active.disk.Add(accrual.disk)
		active.platform = active.platform.Add(accrual.platform)
	}
	total.active = active.breakdown()
	total.ActiveUSD = total.active.TotalUSD
	for _, component := range []struct {
		accrued decimal.Decimal
		dollars *float64
		micros  *int64
	}{
		{gross.Add(active.total()), &total.TotalUSD, &total.TotalMicros},
		{cpu.Add(active.cpu), &total.CPUUSD, &total.CPUMicros},
		{memory.Add(active.memory), &total.MemoryUSD, &total.MemoryMicros},
		{other.Add(active.disk).Add(active.platform), &total.OtherUSD, &total.OtherMicros},
	} {
		*component.micros, err = computeMicros(component.accrued)
		if err != nil {
			return ComputeSnapshot{}, err
		}
		*component.dollars = displayUSD(component.accrued)
	}
	return total, ctx.Err()
}
