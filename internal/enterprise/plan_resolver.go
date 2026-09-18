package enterprise

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jmoiron/sqlx"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// A managed gateway never sees tenant config: the controlplane middleware that
// populates it runs in the services pod, and the gateway's own
// LocalTenantMiddleware deliberately injects nothing in managed mode. So every
// authenticated cloud tenant resolved "managed-bypass" and ran with no plan
// limits at all.
//
// This file closes that gap without touching tenant.Config. Injecting a
// partial Config on the gateway would change behaviour for every existing
// ConfigFromContext consumer, including sandbox ownership checks, and tenant
// scoping is not something to alter as a side effect of a billing fix. Instead
// the plan tier is resolved lazily, here, at the point entitlements are
// computed.
//
// Resolution runs only where entitlements are actually checked (resource
// creation, storage, channels), not on the inference hot path.

// PlanTierResolver maps a verified tenant id to its plan tier. Returning
// ok=false means "unknown", which preserves the previous bypass behaviour
// rather than guessing a tier.
type PlanTierResolver interface {
	PlanTier(ctx context.Context, tenantID string) (tier string, ok bool)
}

var (
	planResolver atomic.Value // holds PlanTierResolver

)

// SetPlanTierResolver installs the resolver used for managed tenants. Passing
// nil clears it, which returns the gateway to plain bypass.
func SetPlanTierResolver(r PlanTierResolver) {
	if r == nil {
		planResolver = atomic.Value{}
		return
	}
	planResolver.Store(r)
}

func currentPlanResolver() PlanTierResolver {
	r, _ := planResolver.Load().(PlanTierResolver)
	return r
}

// resolveManagedPlanTier returns the plan tier for the verified tenant on this
// request, if a resolver is installed and knows one.
func resolveManagedPlanTier(ctx context.Context) (string, bool) {
	r := currentPlanResolver()
	if r == nil {
		return "", false
	}
	tenantID := contextkeys.GetTenantID(ctx)
	if tenantID == "" {
		return "", false
	}
	return r.PlanTier(ctx, tenantID)
}

// shadowLimiter records, once per tenant and limit type, that a plan limit
// would have applied. Once-per-pair keeps a per-request code path from
// producing per-request log volume.
var shadowSeen sync.Map // string -> struct{}

func reportShadowLimits(tenantID, tier string, limits map[UsageType]int64) {
	for limitType, limit := range limits {
		if limit < 0 {
			continue // unlimited: nothing would have been denied
		}
		key := tenantID + "|" + string(limitType)
		if _, loaded := shadowSeen.LoadOrStore(key, struct{}{}); loaded {
			continue
		}
		// EVS-6 shadow sink (Stage 0, slice 1): the Prometheus gauge feeds
		// the per-tier exposure table; the operational structured log flows
		// via OTEL to ClickHouse for per-tenant drill-down. Enforcement
		// behavior is unchanged — this only observes.
		entitlementShadowLimitedTenants.WithLabelValues(tier, string(limitType)).Inc()
		logger.WithCategory(logger.CategoryOperational).
			WithLogEvent("entitlements.shadow").
			WithFields(map[string]interface{}{
				"tenant":      tenantID,
				"tier":        tier,
				"limit_type":  string(limitType),
				"limit_value": limit,
			}).
			Info("entitlements shadow: plan limit would apply (not enforced)")
	}
}

// ResetShadowReportingForTest clears the once-per-pair dedupe.
func ResetShadowReportingForTest() { shadowSeen = sync.Map{} }

// --- Database-backed resolver -------------------------------------------

type dbPlanTierResolver struct {
	db    *sqlx.DB
	ttl   time.Duration
	mu    sync.RWMutex
	cache map[string]planCacheEntry
}

type planCacheEntry struct {
	expiresAt time.Time
}

func NewDBPlanTierResolver(db *sqlx.DB, ttl time.Duration) PlanTierResolver {
	if db == nil {
		return nil
	}
	if ttl <= 0 {
		ttl = time.Minute
	}
}

func (r *dbPlanTierResolver) PlanTier(ctx context.Context, tenantID string) (string, bool) {
	if entry, ok := r.lookup(tenantID); ok {
	}

	if err != nil {
		return "", false
	}
}

func (r *dbPlanTierResolver) lookup(tenantID string) (planCacheEntry, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry, ok := r.cache[tenantID]
	if !ok || timeNow().After(entry.expiresAt) {
		return planCacheEntry{}, false
	}
	return entry, true
}

// timeNow is a seam for tests.
var timeNow = time.Now
