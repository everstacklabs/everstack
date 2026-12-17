package sandbox

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	usagecmd "github.com/everstacklabs/everstack/internal/commands/handlers/usage"
	"github.com/everstacklabs/everstack/internal/cqrs"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/usage"
)

type sandboxUsageCostBreakdown struct {
	CPUUSD      float64 `json:"cpu_usd"`
	MemoryUSD   float64 `json:"memory_usd"`
	DiskUSD     float64 `json:"disk_usd"`
	PlatformUSD float64 `json:"platform_usd"`
	TotalUSD    float64 `json:"total_usd"`
}

// computeSandboxCost projects the same accrual used by the closed ledger
// and the live meter into the existing dollar-valued display fields.
func computeSandboxCost(cfg InstanceConfig, start, end time.Time, pricing SandboxPricingConfig, multiplier float64) (sandboxUsageCostBreakdown, int64) {
	a, seconds := accrueCompute(cfg, start, end, pricing, multiplier)
	return a.breakdown(), seconds
}

// EffectiveDiskRateUSD returns the per-GiB-hour storage rate for a tenant,
// including any tier multiplier, resolved from the same runtime-config pricing
// source the sandbox meter uses. Returns 0 when pricing is disabled or the
// manager/db is unavailable. Used by the volume metering sweep so volume
// storage estimates use the disk rate. Volume measurements are separate
// from the root-disk allowance and never enter this compute counter.
func (m *SandboxManager) EffectiveDiskRateUSD(ctx context.Context, tenantID string) float64 {
	if m == nil {
		return 0
	}
	pricing := m.resolvePricingFromRuntimeConfig(ctx, m.globalConfig.Pricing)
	if !pricing.Enabled {
		return 0
	}
	rate := pricing.DiskGBPerHourUSD
	if tenantID != "" {
		tier := rateTier(pricing, m.resolveTenantTier(tenantID))
		if mul, ok := pricing.TierMultipliers[tier]; ok && mul > 0 {
			rate *= mul
		}
	}
	return rate
}

// LiveAccruedCost returns the open part of the tenant's compute snapshot.
// Callers that need a billable lifetime meter must read TenantComputeSnapshot
// directly so that missing data and a measured zero remain distinguishable.
func (m *SandboxManager) LiveAccruedCost(ctx context.Context, tenantID string) (costUSD float64, computeSeconds int64) {
	cost, seconds := m.liveAccruedCostAt(ctx, tenantID, time.Now())
	return cost.TotalUSD, seconds
}

// LiveAccruedCostParts is LiveAccruedCost with its CPU and memory parts,
// from one read: the same breakdown every closed usage row stores in
// pricing.cost_breakdown. Billing counts the parts against the plan's
// vCPU-hour and GiB-hour allowances.
func (m *SandboxManager) LiveAccruedCostParts(ctx context.Context, tenantID string) (totalUSD, cpuUSD, memoryUSD float64, computeSeconds int64) {
	cost, seconds := m.liveAccruedCostAt(ctx, tenantID, time.Now())
	return cost.TotalUSD, cost.CPUUSD, cost.MemoryUSD, seconds
}

func (c *sandboxUsageCostBreakdown) add(o sandboxUsageCostBreakdown) {
	c.CPUUSD += o.CPUUSD
	c.MemoryUSD += o.MemoryUSD
	c.DiskUSD += o.DiskUSD
	c.PlatformUSD += o.PlatformUSD
	c.TotalUSD += o.TotalUSD
}

// LiveAccruedCostAll is the installed gateway's compatibility view of
// all open allocations. It cannot be used as a tenant-facing endpoint.
func (m *SandboxManager) LiveAccruedCostAll(ctx context.Context) (float64, int64) {
	if m == nil {
		return 0, 0
	}
	if m.db != nil {
		usage, err := m.InstanceComputeSnapshot(ctx, m.db, time.Now())
		if err != nil {
			logger.WithError(err).Warn("sandbox: live cost unavailable")
			return 0, 0
		}
		return usage.ActiveUSD, usage.ActiveSeconds
	}
	cost, seconds := m.localComputeAt(ctx, "", time.Now())
	return cost.TotalUSD, seconds
}

func (m *SandboxManager) liveAccruedCostAt(ctx context.Context, tenant string, at time.Time) (sandboxUsageCostBreakdown, int64) {
	if tenant == "" || m == nil {
		return sandboxUsageCostBreakdown{}, 0
	}
	if m.db != nil {
		usage, err := m.TenantComputeSnapshot(ctx, m.db, []string{tenant}, at)
		if err != nil {
			logger.WithError(err).Warn("sandbox: tenant live cost unavailable")
			return sandboxUsageCostBreakdown{}, 0
		}
		return usage.active, usage.ActiveSeconds
	}
	return m.localComputeAt(ctx, tenant, at)
}

// In-memory installations without a database can still show estimates.
// Never use the routing cache as a fallback after a failed durable read.
func (m *SandboxManager) localComputeAt(ctx context.Context, tenant string, at time.Time) (total sandboxUsageCostBreakdown, seconds int64) {
	for _, inst := range m.ListInstances() {
		if !hasAllocatedCompute(inst) || (tenant != "" && inst.Config.TenantID != tenant) {
			continue
		}
		end := at
		if !inst.BillingEndedAt.IsZero() && inst.BillingEndedAt.Before(end) {
			end = inst.BillingEndedAt
		}
		terms, err := m.estimateTerms(ctx, inst.Config.TenantID, inst.OpeningRates())
		if err != nil {
			continue
		}
		cost, duration := computeSandboxCost(inst.Config, inst.BillingStartedAt, end, terms.Pricing, terms.multiplier())
		total.add(cost)
		seconds += duration
	}
	return total, seconds
}

// hasAllocatedCompute is the process-local fallback for deciding whether an
// open billing window still represents allocated compute. Durable lifecycle
// rows normally make billing_started_at authoritative; this guard prevents a
// stale field on a stopped cache entry from accruing after a partial restart.
func hasAllocatedCompute(inst *Instance) bool {
	if inst == nil || inst.BillingStartedAt.IsZero() {
		return false
	}
	switch inst.LifecycleState {
	case LifecycleRunning, LifecycleStopping, LifecycleTerminating:
		return true
	case "":
		return inst.Status == StatusRunning
	default:
		return false
	}
}

// AccruedCostForWindow uses the same saved rates as settlement. During
// upgrade a still-unquoted window is estimated at the first available rate.
func (m *SandboxManager) AccruedCostForWindow(ctx context.Context, tenantID string, cfg InstanceConfig, start, end time.Time, raw []byte) (float64, int64, error) {
	terms, err := m.estimateTerms(ctx, tenantID, raw)
	if err != nil {
		return 0, 0, err
	}
	cost, duration := computeSandboxCost(cfg, start, end, terms.Pricing, terms.multiplier())
	return cost.TotalUSD, duration, nil
}

func (m *SandboxManager) estimateTerms(ctx context.Context, tenant string, raw []byte) (computeTerms, error) {
	if len(raw) > 0 {
		return decodeComputeTerms(raw)
	}
	return m.currentComputeTerms(ctx, tenant)
}

// captureNetworkBytes samples the backend's cumulative network counters for
// an instance and stashes them on the Instance. Must be called BEFORE the VM
// is torn down — once it's destroyed the counters are gone. Best-effort: a
// failed sample leaves the previously-captured value in place.
func (m *SandboxManager) captureNetworkBytes(ctx context.Context, inst *Instance) {
	if m == nil || inst == nil || m.backend == nil {
		return
	}
	stats, err := m.CollectStats(ctx, inst)
	if err != nil || stats == nil {
		return
	}
	if stats.NetworkRxBytes > 0 {
		inst.LastNetworkRxBytes = stats.NetworkRxBytes
	}
	if stats.NetworkTxBytes > 0 {
		inst.LastNetworkTxBytes = stats.NetworkTxBytes
	}
}

func (m *SandboxManager) recordUsageForInstance(ctx context.Context, inst *Instance, lifecycleEvent EventType, reason string, periodEnd time.Time) bool {
	if inst == nil {
		return true
	}
	return m.recordUsageSnapshot(
		ctx,
		inst.ID,
		inst.BillingStartedAt,
		periodEnd,
		lifecycleEvent,
		reason,
		inst.LastNetworkRxBytes,
		inst.LastNetworkTxBytes,
	)
}

// CloseMissingCompute closes the allocated-compute window when the lifecycle
// health sweeper has authoritatively confirmed that a VM disappeared outside a
// normal stop/terminate transition.
func (m *SandboxManager) CloseMissingCompute(ctx context.Context, sandboxID, reason string, expectedStart, endedAt time.Time) error {
	if m == nil || m.db == nil {
		return nil
	}
	if expectedStart.IsZero() {
		return nil
	}
	if !m.recordUsageSnapshot(ctx, sandboxID, expectedStart, endedAt, EventSandboxError, reason, 0, 0) {
		return fmt.Errorf("persist missing sandbox usage")
	}
	m.mu.Lock()
	if cached := m.instancesBySandbox[sandboxID]; cached != nil && cached.BillingStartedAt.Equal(expectedStart) {
		cached.BillingStartedAt = time.Time{}
		cached.BillingEndedAt = time.Time{}
	}
	m.mu.Unlock()
	return nil
}

func (m *SandboxManager) recordUsageSnapshot(
	ctx context.Context,
	sandboxID string,
	periodStart, periodEnd time.Time,
	lifecycleEvent EventType,
	reason string,
	networkRxBytes, networkTxBytes int64,
) bool {
	if m.db == nil {
		return true
	}

	// A disconnect after confirmed teardown must not move the boundary to
	// the next sweep. Limit the independent persistence attempt.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()

	// Pin the first backend-confirmed end before doing the ledger transaction.
	// If persistence or the process fails afterward, a retry reuses this exact
	// timestamp rather than billing the retry/outage delay.
	window, err := m.pinBillingWindowEnd(ctx, sandboxID, periodStart, periodEnd)
	if err != nil {
		logger.WithFields("sandbox_id", sandboxID, "error", err.Error()).
			Warn("sandbox_manager: failed to pin sandbox billing end")
		return false
	}
	if window.Settled {
		return true
	}
	// Use the same durable ownership and dimensions as live accrual. Restored
	// caches and the JSON config can still carry a previous session or tenant.
	cfg, err := parseInstanceConfig(window.Config)
	if err != nil || window.TenantID == "" {
		logger.WithFields("sandbox_id", sandboxID).Warn("sandbox_manager: missing durable billing configuration or owner")
		return false
	}
	sessionID, tenantID, backend := window.SessionID, window.TenantID, window.Backend
	periodStart, periodEnd = window.Start, window.End
	if window.observer != nil && periodEnd.After(periodStart) {
		window.observe(sandboxID, cfg)
	}

	terms, err := m.termsForMeter(ctx, m.db, sandboxID, tenantID, periodStart, window.Terms)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// Another closer can finish an unpriced upgrade window first.
			var exists bool
			return m.db.GetContext(ctx, &exists, `SELECT EXISTS(SELECT FROM sandbox_usage_records WHERE sandbox_id=$1 AND tenant_id=$2 AND period_start=$3)`, sandboxID, tenantID, periodStart) == nil && exists
		}
		logger.WithError(err).Warn("sandbox: cannot settle without verified terms")
		return false
	}
	pricing, tier, tierMultiplier := terms.Pricing, terms.Tier, terms.multiplier()

	// Shared cost math with LiveAccruedCost — when this row replaces a
	// running sandbox's live estimate, the totals must match exactly so
	// the displayed cost doesn't jump on lifecycle transitions.
	accrual, durationSeconds := accrueCompute(cfg, periodStart, periodEnd, pricing, tierMultiplier)
	if _, err := computeMicros(accrual.total()); err != nil {
		logger.WithError(err).Warn("sandbox: cannot settle amount outside meter range")
		return false
	}
	cost := accrual.breakdown()
	if durationSeconds <= 0 {
		// Negative or empty windows cannot accrue. Clear only this pinned
		// allocation so a concurrent revive retains its own start.
		_, err = m.db.ExecContext(ctx, `UPDATE sandbox_instances
   SET billing_started_at=NULL,billing_ended_at=NULL
   WHERE id=$1 AND billing_started_at=$2 AND billing_ended_at=$3`, sandboxID, periodStart, periodEnd)
		return err == nil
	}

	// Rates after the pricing.Enabled gate — recorded so future audits
	// can reproduce the bill from the snapshot alone.
	cpuRate := pricing.CPUPerHourUSD
	memRate := pricing.MemoryGBPerHourUSD
	diskRate := pricing.DiskGBPerHourUSD
	platformRate := pricing.PlatformFeePerHourUSD
	if !pricing.Enabled {
		cpuRate, memRate, diskRate, platformRate = 0, 0, 0, 0
	}

	pricingSnapshot := map[string]interface{}{
		"enabled":                   pricing.Enabled,
		"currency":                  pricing.Currency,
		"cpu_per_hour_usd":          cpuRate,
		"memory_gb_per_hour_usd":    memRate,
		"disk_gb_per_hour_usd":      diskRate,
		"platform_fee_per_hour_usd": platformRate,
		"included_disk_gib":         pricing.IncludedDiskGiB,
		"disk_tier2_threshold_gib":  pricing.DiskTier2ThresholdGiB,
		"disk_tier2_multiplier":     pricing.DiskTier2Multiplier,
		"tier_multipliers":          pricing.TierMultipliers,
		// New fields — the resolved tier and applied multiplier are
		// recorded explicitly so a future audit can answer "why was
		// this tenant charged $X" without re-running the resolver.
		"tier":                     tier,
		"tier_multiplier":          tierMultiplier,
		"cost_breakdown":           cost,
		"hourly_usd_times_seconds": accrual.stored(),
	}
	pricingJSON, err := json.Marshal(pricingSnapshot)
	if err != nil {
		logger.WithError(err).Warn("sandbox: cannot persist an unpriced ledger entry")
		return false
	}

	usageMetadata := map[string]interface{}{
		"session_id":       sessionID,
		"backend":          backend,
		"lifecycle_event":  lifecycleEvent,
		"reason":           reason,
		"cpu_limit":        cfg.CPULimit,
		"memory_mb":        cfg.MemoryMB,
		"disk_mb":          cfg.DiskMB,
		"metered":          cfg.Metered,
		"network_rx_bytes": networkRxBytes,
		"network_tx_bytes": networkTxBytes,
		"pricing":          pricingSnapshot,
	}
	// The start boundary identifies one allocation window across retries. The
	// lifecycle event/end time are deliberately excluded: a lease retry after
	// the VM is already gone must not create another charge for the same run.
	usageKey := fmt.Sprintf(
		"sandbox:%s:compute:%d",
		sandboxID,
		periodStart.UTC().UnixNano(),
	)
	usageRec := usage.BillingUsageRecord{
		IdempotencyKey: usageKey,
		TenantID:       tenantID,
		ResourceType:   "sandbox",
		ResourceID:     sandboxID,
		SourceType:     "sandbox.usage",
		SourceRef:      usageKey,
		MetricType:     "sandbox.compute_seconds",
		Quantity:       float64(durationSeconds),
		Unit:           "seconds",
		CostUSD:        cost.TotalUSD,
		Currency:       pricing.Currency,
		Metadata:       usageMetadata,
		PeriodStart:    &periodStart,
		PeriodEnd:      &periodEnd,
	}

	// Serialize closes for this sandbox and commit the domain ledger + billing
	// outbox atomically. This makes stop/terminate retries exactly-once for a
	// billing window even when a reconciler lease expires mid-transition.
	tx, err := m.db.BeginTxx(ctx, nil)
	if err != nil {
		logger.WithFields("sandbox_id", sandboxID, "error", err.Error()).
			Warn("sandbox_manager: failed to begin sandbox usage transaction")
		return false
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "sandbox-billing:"+sandboxID); err != nil {
		logger.WithFields("sandbox_id", sandboxID, "error", err.Error()).
			Warn("sandbox_manager: failed to lock sandbox billing window")
		return false
	}
	var alreadyClosed bool
	if err := tx.GetContext(ctx, &alreadyClosed, `
		SELECT EXISTS (
			SELECT 1 FROM sandbox_usage_records
			WHERE sandbox_id = $1 AND period_start = $2
		)`, sandboxID, periodStart.UTC()); err != nil {
		logger.WithFields("sandbox_id", sandboxID, "error", err.Error()).
			Warn("sandbox_manager: failed to check sandbox billing window")
		return false
	}
	if alreadyClosed {
		if _, err := tx.ExecContext(ctx, `
			UPDATE sandbox_instances
			SET billing_started_at = NULL, billing_ended_at = NULL
			WHERE id = $1 AND billing_started_at = $2`, sandboxID, periodStart.UTC()); err != nil {
			logger.WithFields("sandbox_id", sandboxID, "error", err.Error()).
				Warn("sandbox_manager: failed to close duplicate billing window")
			return false
		}
		if err := tx.Commit(); err != nil {
			logger.WithFields("sandbox_id", sandboxID, "error", err.Error()).
				Warn("sandbox_manager: failed to finish duplicate billing-window check")
			return false
		}
		return true
	}

	const q = `
		INSERT INTO sandbox_usage_records (
			sandbox_id, session_id, tenant_id, backend, lifecycle_event, reason,
			period_start, period_end, duration_seconds,
			cpu_limit, memory_mb, disk_mb,
			pricing, cost_total_usd,
			network_rx_bytes, network_tx_bytes
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9,
			$10, $11, $12,
			$13, $14,
			$15, $16
		)`
	if _, err := tx.ExecContext(ctx, q,
		sandboxID, sessionID, tenantID, backend, string(lifecycleEvent), reason,
		periodStart.UTC(), periodEnd.UTC(), durationSeconds,
		cfg.CPULimit, cfg.MemoryMB, cfg.DiskMB,
		pricingJSON, cost.TotalUSD,
		networkRxBytes, networkTxBytes,
	); err != nil {
		logger.WithFields(
			"sandbox_id", sandboxID,
			"event_type", lifecycleEvent,
			"error", err.Error(),
		).Warn("sandbox_manager: failed to persist sandbox usage record")
		return false
	}

	if err := usage.InsertBillingUsageRecordTx(ctx, tx, usageRec); err != nil {
		logger.WithFields(
			"sandbox_id", sandboxID,
			"error", err.Error(),
		).Warn("sandbox_manager: failed to persist billing usage record")
		return false
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE sandbox_instances
		SET billing_started_at = NULL, billing_ended_at = NULL
		WHERE id = $1 AND billing_started_at = $2`, sandboxID, periodStart.UTC()); err != nil {
		logger.WithFields("sandbox_id", sandboxID, "error", err.Error()).
			Warn("sandbox_manager: failed to close sandbox billing window")
		return false
	}
	if err := tx.Commit(); err != nil {
		logger.WithFields("sandbox_id", sandboxID, "error", err.Error()).
			Warn("sandbox_manager: failed to commit sandbox usage transaction")
		return false
	}

	m.emitBillingUsageCommand(ctx, usageRec)

	m.recordEvent(
		sandboxID,
		sessionID,
		tenantID,
		EventUsageMetered,
		"Sandbox usage metered",
		map[string]interface{}{
			"lifecycle_event":  lifecycleEvent,
			"reason":           reason,
			"period_start":     periodStart.UTC().Format(time.RFC3339),
			"period_end":       periodEnd.UTC().Format(time.RFC3339),
			"duration_seconds": durationSeconds,
			"cost_total_usd":   cost.TotalUSD,
			"currency":         pricing.Currency,
		},
		nil,
		"",
	)
	return true
}

type pinnedComputeWindow struct {
	InstanceID  string `db:"instance_id"`
	Incarnation string `db:"workspace_incarnation"`
	observer    AllocationObserver
	Start       time.Time `db:"billing_started_at"`
	End         time.Time `db:"billing_ended_at"`
	SessionID   string    `db:"session_id"`
	TenantID    string    `db:"tenant_id"`
	Backend     string    `db:"backend"`
	Config      []byte    `db:"config"`
	Terms       []byte    `db:"billing_terms"`
	Settled     bool
}

// pinBillingWindowEnd persists the first confirmed end before the ledger
// transaction, so retries cannot charge for downtime. Capture the exact row
// at that boundary, including its PostgreSQL timestamp precision.
func (m *SandboxManager) pinBillingWindowEnd(ctx context.Context, sandboxID string, periodStart, observedEnd time.Time) (pinnedComputeWindow, error) {
	var window pinnedComputeWindow
	const pin = `
   UPDATE sandbox_instances
   SET billing_ended_at = COALESCE(billing_ended_at, $3)
   WHERE id=$1 AND billing_started_at=$2
   RETURNING billing_ended_at, billing_started_at, tenant_id, session_id, backend, config, billing_terms`
	query := pin
	if observer := m.allocationObserver.Load(); observer != nil {
		window.observer = *observer
		query += `, COALESCE(NULLIF(instance_id,''),tenant_id) AS instance_id, workspace_incarnation`
	}
	err := m.db.GetContext(ctx, &window, query, sandboxID, periodStart.UTC(), observedEnd.UTC())
	if errors.Is(err, sql.ErrNoRows) {
		// A prior closer may already have committed the ledger and cleared
		// this window. Never substitute the next run's price or ownership.
		err = m.db.GetContext(ctx, &window.End, `SELECT period_end FROM sandbox_usage_records
      WHERE sandbox_id=$1 AND period_start=$2 LIMIT 1`, sandboxID, periodStart.UTC())
		window.Settled = err == nil
		return window, err
	}
	// Some teardown paths already hold the routing mutex. Only refresh a
	// matching run, and never block settlement on its cache entry.
	if err == nil && m.mu.TryLock() {
		if cached := m.instancesBySandbox[sandboxID]; cached != nil && cached.BillingStartedAt.UTC().Truncate(time.Microsecond).Equal(periodStart.UTC().Truncate(time.Microsecond)) {
			cached.BillingEndedAt = window.End
		}
		m.mu.Unlock()
	}
	return window, err
}

func (m *SandboxManager) emitBillingUsageCommand(ctx context.Context, rec usage.BillingUsageRecord) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil || sys == nil || sys.CommandBus == nil {
		return
	}

	cmd := usagecmd.NewRecordBillingUsageCommand(rec, "", "")
	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		logger.WithFields(
			"idempotency_key", rec.IdempotencyKey,
			"source_type", rec.SourceType,
			"source_ref", rec.SourceRef,
			"error", err.Error(),
		).Warn("sandbox_manager: failed to dispatch billing usage command")
	}
}

func parseInstanceConfig(raw []byte) (InstanceConfig, error) {
	var cfg InstanceConfig
	if len(raw) == 0 {
		return cfg, fmt.Errorf("empty config")
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, err
	}
	cpu, memory, disk := cfg.BillableResources()
	if cpu < 0 || memory < 0 || disk < 0 {
		return cfg, errors.New("negative billable resources")
	}
	return cfg, nil
}

func (m *SandboxManager) resolvePricingFromRuntimeConfig(ctx context.Context, fallback SandboxPricingConfig) SandboxPricingConfig {
	pricing, err := m.readSandboxPricing(ctx, fallback)
	if err != nil {
		return fallback
	}
	return pricing
}

// Operator overrides are deployment-wide and only available on self-hosted
// installations. A failed lookup cannot initialize an immutable charge.
func (m *SandboxManager) readSandboxPricing(ctx context.Context, fallback SandboxPricingConfig) (SandboxPricingConfig, error) {
	if m.managedMachineProfiles.Load() {
		fallback.Enabled = true
		return fallback, nil
	}
	if m.db == nil {
		return fallback, nil
	}
	var raw json.RawMessage
	err := m.db.GetContext(ctx, &raw, `SELECT config FROM runtime_config WHERE section = 'features' AND tenant_id = '' LIMIT 1`)
	if errors.Is(err, sql.ErrNoRows) {
		return fallback, nil
	}
	if err != nil {
		return SandboxPricingConfig{}, fmt.Errorf("read sandbox pricing: %w", err)
	}
	var root struct {
		Sandbox struct {
			Pricing map[string]any `json:"pricing"`
		} `json:"sandbox"`
	}
	if err := json.Unmarshal(raw, &root); err != nil {
		return SandboxPricingConfig{}, fmt.Errorf("decode sandbox pricing: %w", err)
	}
	return mergeSandboxPricing(fallback, root.Sandbox.Pricing), nil
}

// mergeSandboxPricing overlays an operator-set pricing block (the parsed
// runtime_config sandbox.pricing object) onto a fallback config. Only keys
// present in pricingRaw take effect; everything else — crucially the
// IncludedDiskGiB allowance and tier-2 fields, which existing rows predate —
// is inherited from fallback. Pulled out as a pure function so the overlay
// contract is unit-testable without a database. snake_case and camelCase
// keys are both accepted (admin UI writes camelCase; configs use snake_case).
func mergeSandboxPricing(fallback SandboxPricingConfig, pricingRaw map[string]interface{}) SandboxPricingConfig {
	merged := fallback
	if v, ok := pricingRaw["enabled"].(bool); ok {
		merged.Enabled = v
	}
	if v, ok := pricingRaw["currency"].(string); ok && v != "" {
		merged.Currency = v
	}
	if v, ok := toFloat(pricingRaw["cpu_per_hour_usd"], pricingRaw["cpuPerHourUsd"]); ok {
		merged.CPUPerHourUSD = v
	}
	if v, ok := toFloat(pricingRaw["memory_gb_per_hour_usd"], pricingRaw["memoryGbPerHourUsd"]); ok {
		merged.MemoryGBPerHourUSD = v
	}
	if v, ok := toFloat(pricingRaw["disk_gb_per_hour_usd"], pricingRaw["diskGbPerHourUsd"]); ok {
		merged.DiskGBPerHourUSD = v
	}
	if v, ok := toFloat(pricingRaw["platform_fee_per_hour_usd"], pricingRaw["platformFeePerHourUsd"]); ok {
		merged.PlatformFeePerHourUSD = v
	}
	if v, ok := toFloat(pricingRaw["included_disk_gib"], pricingRaw["includedDiskGib"]); ok {
		merged.IncludedDiskGiB = v
	}
	if v, ok := toFloat(pricingRaw["disk_tier2_threshold_gib"], pricingRaw["diskTier2ThresholdGib"]); ok {
		merged.DiskTier2ThresholdGiB = v
	}
	if v, ok := toFloat(pricingRaw["disk_tier2_multiplier"], pricingRaw["diskTier2Multiplier"]); ok {
		merged.DiskTier2Multiplier = v
	}
	if tierMap, ok := pricingRaw["tier_multipliers"].(map[string]interface{}); ok {
		merged.TierMultipliers = mergeTierMultipliers(merged.TierMultipliers, tierMap)
	} else if tierMap, ok := pricingRaw["tierMultipliers"].(map[string]interface{}); ok {
		merged.TierMultipliers = mergeTierMultipliers(merged.TierMultipliers, tierMap)
	}

	return merged
}

func toFloat(values ...interface{}) (float64, bool) {
	for _, value := range values {
		switch v := value.(type) {
		case float64:
			if !math.IsNaN(v) && !math.IsInf(v, 0) {
				return v, true
			}
		case float32:
			f := float64(v)
			if !math.IsNaN(f) && !math.IsInf(f, 0) {
				return f, true
			}
		case int:
			return float64(v), true
		case int64:
			return float64(v), true
		case json.Number:
			if f, err := v.Float64(); err == nil {
				return f, true
			}
		}
	}
	return 0, false
}

func mergeTierMultipliers(base map[string]float64, updates map[string]interface{}) map[string]float64 {
	merged := make(map[string]float64, len(base)+len(updates))
	for k, v := range base {
		merged[k] = v
	}
	for tier, raw := range updates {
		if v, ok := toFloat(raw); ok {
			merged[tier] = v
		}
	}
	return merged
}
