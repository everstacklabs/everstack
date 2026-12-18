package browserpool

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// PostgresUsageMeter owns the durable hosted-browser billing windows. A row is
// open only while a session owns a pool lease; tenant idle pods do not appear.
type PostgresUsageMeter struct {
	db      *sqlx.DB
	pricing UsagePricing
}

type UsageTotals struct {
	RuntimeSeconds int64 `db:"runtime_seconds"`
	CostMicros     int64 `db:"cost_micros"`
	// CeilingUnits is the fraction already included by rounding up, in
	// 1/3600 of a microdollar. Keep it when combining tenant aliases.
	CeilingUnits int64 `db:"ceiling_units" json:"-"`
}

// Add combines independently queried windows without rounding each one.
func (t *UsageTotals) Add(other UsageTotals) error {
	if other.RuntimeSeconds < 0 || other.CostMicros < 0 || other.CeilingUnits < 0 || other.CeilingUnits >= 3600 ||
		(other.CostMicros == 0 && other.CeilingUnits != 0) {
		return fmt.Errorf("invalid browser usage total")
	}
	spare := t.CeilingUnits + other.CeilingUnits
	delta := other.CostMicros - spare/3600
	if t.RuntimeSeconds > math.MaxInt64-other.RuntimeSeconds || t.CostMicros > math.MaxInt64-delta {
		return fmt.Errorf("browser usage total overflow")
	}
	t.RuntimeSeconds += other.RuntimeSeconds
	t.CostMicros += delta
	t.CeilingUnits = spare % 3600
	return nil
}

func NewPostgresUsageMeter(db *sqlx.DB, pricing UsagePricing) (*PostgresUsageMeter, error) {
	if db == nil {
		return nil, fmt.Errorf("browser usage database is required")
	}
	if err := pricing.Validate(); err != nil {
		return nil, err
	}
	return &PostgresUsageMeter{db: db, pricing: pricing}, nil
}

func (m *PostgresUsageMeter) Start(ctx context.Context, lease *Lease, startedAt time.Time) error {
	if m == nil || m.db == nil {
		return fmt.Errorf("browser usage meter is not configured")
	}
	if lease == nil || lease.SessionID == "" || lease.TenantID == "" {
		return fmt.Errorf("browser usage lease identity is required")
	}
	if startedAt.IsZero() {
		startedAt = time.Now()
	}

	var tenantID string
	err := m.db.GetContext(ctx, &tenantID, `
		INSERT INTO browser_usage_windows (
			id, tenant_id, session_id, pod_name,
			started_at, last_heartbeat_at, created_at,
			cost_micros_per_hour, increment_seconds, minimum_seconds
		) VALUES ($1, $2, $3, $4, $5, $5, NOW(), $6, $7, $8)
		ON CONFLICT (session_id) WHERE ended_at IS NULL
		DO UPDATE SET
			last_heartbeat_at = GREATEST(browser_usage_windows.last_heartbeat_at, EXCLUDED.last_heartbeat_at),
			pod_name = EXCLUDED.pod_name
		WHERE browser_usage_windows.tenant_id = EXCLUDED.tenant_id
		RETURNING tenant_id`,
		uuid.New(), lease.TenantID, lease.SessionID, lease.PodName, startedAt,
		m.pricing.CostMicrosPerHour, m.pricing.BillingIncrementSeconds, m.pricing.MinimumSessionSeconds)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("browser session %s is already metered by another tenant", lease.SessionID)
	}
	if err != nil {
		return fmt.Errorf("start browser usage window: %w", err)
	}
	if tenantID != lease.TenantID {
		return fmt.Errorf("browser usage tenant mismatch")
	}
	return nil
}

func (m *PostgresUsageMeter) Heartbeat(ctx context.Context, sessionID string, at time.Time) error {
	if m == nil || m.db == nil || sessionID == "" {
		return nil
	}
	if at.IsZero() {
		at = time.Now()
	}
	_, err := m.db.ExecContext(ctx, `
		UPDATE browser_usage_windows
		SET last_heartbeat_at = GREATEST(last_heartbeat_at, $2)
		WHERE session_id = $1 AND ended_at IS NULL`,
		sessionID, at)
	if err != nil {
		return fmt.Errorf("heartbeat browser usage window: %w", err)
	}
	return nil
}

func (m *PostgresUsageMeter) Finish(ctx context.Context, sessionID string, endedAt time.Time, reason string) error {
	if m == nil || m.db == nil || sessionID == "" {
		return nil
	}
	if endedAt.IsZero() {
		endedAt = time.Now()
	}
	return m.finish(ctx, sessionID, endedAt, reason, nil)
}

func (m *PostgresUsageMeter) finish(
	ctx context.Context,
	sessionID string,
	endedAt time.Time,
	reason string,
	staleBefore *time.Time,
) error {
	tx, err := m.db.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin browser usage finish: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var window struct {
		UsagePricing
		StartedAt       time.Time `db:"started_at"`
		LastHeartbeatAt time.Time `db:"last_heartbeat_at"`
	}
	err = tx.GetContext(ctx, &window, `
		SELECT started_at, last_heartbeat_at,
			COALESCE(cost_micros_per_hour, $2) AS cost_micros_per_hour,
			COALESCE(increment_seconds, $3) AS increment_seconds,
			COALESCE(minimum_seconds, $4) AS minimum_seconds
		FROM browser_usage_windows
		WHERE session_id = $1 AND ended_at IS NULL
		FOR UPDATE`, sessionID, m.pricing.CostMicrosPerHour, m.pricing.BillingIncrementSeconds, m.pricing.MinimumSessionSeconds)
	if errors.Is(err, sql.ErrNoRows) {
		return tx.Commit()
	}
	if err != nil {
		return fmt.Errorf("lock browser usage window: %w", err)
	}
	if staleBefore != nil && !window.LastHeartbeatAt.Before(*staleBefore) {
		return tx.Commit()
	}
	// A heartbeat can arrive between the stale scan and the row lock. Use
	// the locked reading and never retract time already sent to billing.
	if endedAt.Before(window.LastHeartbeatAt) {
		endedAt = window.LastHeartbeatAt
	}
	endedAt = boundLeaseEnd(window.StartedAt, endedAt)

	durationSeconds, billableSeconds, costMicros := window.UsagePricing.PriceWindow(window.StartedAt, endedAt)
	if costMicros <= 0 {
		return fmt.Errorf("invalid browser usage price")
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE browser_usage_windows
		SET ended_at = $2,
			duration_seconds = $3,
			billable_seconds = $4,
			cost_micros = $5,
			end_reason = $6,
			cost_micros_per_hour = $7,
			increment_seconds = $8,
			minimum_seconds = $9,
			updated_at = NOW()
		WHERE session_id = $1 AND ended_at IS NULL`,
		sessionID, endedAt, durationSeconds, billableSeconds, costMicros, reason,
		window.CostMicrosPerHour, window.BillingIncrementSeconds, window.MinimumSessionSeconds)
	if err != nil {
		return fmt.Errorf("finish browser usage window: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit browser usage finish: %w", err)
	}
	return nil
}

// RecoverStale closes windows whose owning pool replica stopped heartbeating.
// The Kubernetes lease TTL is used only to prove that the owner is gone. Cost
// stops at the last durable heartbeat: an orphaned pod is not reachable
// through the dead gateway and must never become customer-billed idle time.
func (m *PostgresUsageMeter) RecoverStale(ctx context.Context, now time.Time, leaseTTL time.Duration) error {
	if m == nil || m.db == nil {
		return nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	if leaseTTL <= 0 {
		return fmt.Errorf("browser lease TTL must be positive")
	}
	staleBefore := now.Add(-leaseTTL)

	var windows []struct {
		SessionID       string    `db:"session_id"`
		LastHeartbeatAt time.Time `db:"last_heartbeat_at"`
	}
	if err := m.db.SelectContext(ctx, &windows, `
		SELECT session_id, last_heartbeat_at
		FROM browser_usage_windows
		WHERE ended_at IS NULL AND last_heartbeat_at < $1`,
		staleBefore); err != nil {
		return fmt.Errorf("list stale browser usage windows: %w", err)
	}

	var joined error
	for _, window := range windows {
		if err := m.finish(ctx, window.SessionID, window.LastHeartbeatAt, "lease_expired", &staleBefore); err != nil {
			joined = errors.Join(joined, err)
		}
	}
	return joined
}

// Totals returns a lifetime-monotonic source meter. Central billing assigns
// positive deltas to billing periods using its durable watermark.
func (m *PostgresUsageMeter) Totals(ctx context.Context, now time.Time) (UsageTotals, error) {
	return m.totals(ctx, "", now)
}

// TotalsForTenant is used by the shared cloud reporter so each organization
// advances only its own central-billing watermark.
func (m *PostgresUsageMeter) TotalsForTenant(ctx context.Context, tenantID string, now time.Time) (UsageTotals, error) {
	if tenantID == "" {
		return UsageTotals{}, fmt.Errorf("browser usage tenant ID is required")
	}
	return m.totals(ctx, tenantID, now)
}

func (m *PostgresUsageMeter) totals(ctx context.Context, tenantID string, now time.Time) (UsageTotals, error) {
	if m == nil || m.db == nil {
		return UsageTotals{}, nil
	}
	if now.IsZero() {
		now = time.Now()
	}

	// The aggregate and the live windows need a single database snapshot:
	// Finish may move a window from one set to the other during the read.
	var rows []struct {
		UsageTotals
		UsagePricing
		StartedAt sql.NullTime `db:"started_at"`
		Heartbeat sql.NullTime `db:"last_heartbeat_at"`
	}
	if err := m.db.SelectContext(ctx, &rows, `
		WITH closed AS (
			SELECT
				COALESCE(SUM(duration_seconds), 0) AS runtime_seconds,
				COALESCE(SUM(COALESCE(billable_seconds::numeric * cost_micros_per_hour,
					cost_micros::numeric * 3600)), 0) AS units
			FROM browser_usage_windows
			WHERE ended_at IS NOT NULL AND ($1 = '' OR tenant_id = $1)
		)
		SELECT runtime_seconds::bigint, DIV(units + 3599, 3600)::bigint AS cost_micros,
			MOD(3600 - MOD(units, 3600), 3600)::bigint AS ceiling_units,
			NULL::timestamptz AS started_at, NULL::timestamptz AS last_heartbeat_at,
			0::bigint AS cost_micros_per_hour, 0::bigint AS increment_seconds, 0::bigint AS minimum_seconds
		FROM closed
		UNION ALL
		SELECT 0, 0, 0, started_at, last_heartbeat_at,
			COALESCE(cost_micros_per_hour, $2), COALESCE(increment_seconds, $3),
			COALESCE(minimum_seconds, $4)
		FROM browser_usage_windows
		WHERE ended_at IS NULL AND ($1 = '' OR tenant_id = $1)`, tenantID,
		m.pricing.CostMicrosPerHour, m.pricing.BillingIncrementSeconds, m.pricing.MinimumSessionSeconds); err != nil {
		return UsageTotals{}, fmt.Errorf("read browser usage: %w", err)
	}
	var totals UsageTotals
	for _, row := range rows {
		if !row.StartedAt.Valid {
			if err := totals.Add(row.UsageTotals); err != nil {
				return UsageTotals{}, err
			}
			continue
		}
		// Recovery can prove only the last heartbeat. Billing a projected
		// end at now would leave an irreversible debit after lease loss.
		end := row.Heartbeat.Time
		if now.Before(end) {
			end = now
		}
		if now.Before(row.StartedAt.Time) {
			continue
		}
		duration, seconds, cost := row.UsagePricing.PriceWindow(row.StartedAt.Time, boundLeaseEnd(row.StartedAt.Time, end))
		if cost <= 0 {
			return UsageTotals{}, fmt.Errorf("invalid open browser usage price")
		}
		spare := (3600 - (seconds%3600)*(row.CostMicrosPerHour%3600)%3600) % 3600
		if err := totals.Add(UsageTotals{RuntimeSeconds: duration, CostMicros: cost, CeilingUnits: spare}); err != nil {
			return UsageTotals{}, err
		}
	}
	return totals, nil
}

// A bound lease enters the session minimum immediately. PostgreSQL stores
// microsecond timestamps, including when a lease ends before its first beat.
func boundLeaseEnd(start, end time.Time) time.Time {
	if !end.After(start) {
		return start.Add(time.Microsecond)
	}
	return end
}
