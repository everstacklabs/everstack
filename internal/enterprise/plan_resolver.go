package enterprise

import (
	"context"
	"fmt"
	"strings"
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

	enforcementPolicy = &tierEnforcementPolicy{enforce: map[string]bool{}}
)

// tierEnforcementPolicy resolves observe-only vs enforcing per plan tier.
// The zero value is all-shadow. Unknown or empty tiers never enforce
// (fail open + alert, per the enforcement-cluster decision log).
type tierEnforcementPolicy struct {
	mu             sync.RWMutex
	defaultEnforce bool
	enforce        map[string]bool // normalized tier -> enforce override
}

// knownEnforcementTiers bounds the per-tier surface: only catalog tiers can
// be flipped. Anything else in configuration is rejected, never guessed.
var knownEnforcementTiers = map[string]bool{
	"free": true, "basic": true, "pro": true, "enterprise": true,
}

func normalizeTier(tier string) string {
	return strings.ToLower(strings.TrimSpace(tier))
}

// SetShadowEnforcement toggles observe-only mode for ALL tiers. True (the
// default) resolves and reports plan limits without applying them. Kept for
// backward compatibility (startup wiring, tests); prefer SetTierEnforcement
// for rollout and SetEnforcementPolicy for configuration.
func SetShadowEnforcement(v bool) {
	enforcementPolicy.mu.Lock()
	defer enforcementPolicy.mu.Unlock()
	enforcementPolicy.defaultEnforce = !v
	enforcementPolicy.enforce = map[string]bool{}
	publishEnforcementModesLocked()
}

// ShadowEnforcement reports whether NO tier is currently enforced, i.e. the
// process is fully observe-only. With per-tier overrides in play this is
// false as soon as any tier enforces.
func ShadowEnforcement() bool {
	enforcementPolicy.mu.RLock()
	defer enforcementPolicy.mu.RUnlock()
	if enforcementPolicy.defaultEnforce {
		return false
	}
	for _, enforce := range enforcementPolicy.enforce {
		if enforce {
			return false
		}
	}
	return true
}

// SetTierEnforcement flips one tier between shadow (false) and enforcing
// (true). This is the per-tier kill switch and the rollout lever: unknown
// tier names are rejected. Safe to call at runtime.
func SetTierEnforcement(tier string, enforce bool) error {
	tier = normalizeTier(tier)
	if !knownEnforcementTiers[tier] {
		return fmt.Errorf("unknown plan tier %q (want free/basic/pro/enterprise)", tier)
	}
	enforcementPolicy.mu.Lock()
	defer enforcementPolicy.mu.Unlock()
	if enforcementPolicy.enforce == nil {
		enforcementPolicy.enforce = map[string]bool{}
	}
	enforcementPolicy.enforce[tier] = enforce
	publishEnforcementModesLocked()
	return nil
}

// TierEnforced reports whether the given tier's limits are applied rather
// than reported. Empty and unknown tiers never enforce.
func TierEnforced(tier string) bool {
	tier = normalizeTier(tier)
	if !knownEnforcementTiers[tier] {
		return false
	}
	enforcementPolicy.mu.RLock()
	defer enforcementPolicy.mu.RUnlock()
	if enforce, ok := enforcementPolicy.enforce[tier]; ok {
		return enforce
	}
	return enforcementPolicy.defaultEnforce
}

// SetEnforcementPolicy replaces the whole policy: the default plus per-tier
// overrides. Empty overrides mean the default applies to every tier.
func SetEnforcementPolicy(defaultEnforce bool, overrides map[string]bool) {
	enforcementPolicy.mu.Lock()
	defer enforcementPolicy.mu.Unlock()
	enforcementPolicy.defaultEnforce = defaultEnforce
	enforcementPolicy.enforce = map[string]bool{}
	for tier, enforce := range overrides {
		if knownEnforcementTiers[normalizeTier(tier)] {
			enforcementPolicy.enforce[normalizeTier(tier)] = enforce
		}
	}
	publishEnforcementModesLocked()
}

func ParseEnforcementPolicy(s string) (defaultEnforce bool, overrides map[string]bool, err error) {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "shadow") {
		return false, nil, nil
	}
	if strings.EqualFold(s, "enforce") {
		return true, nil, nil
	}
	overrides = map[string]bool{}
	for _, part := range strings.Split(s, ",") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			return false, nil, fmt.Errorf("invalid enforcement policy %q: want tier=enforce|shadow", part)
		}
		tier := normalizeTier(kv[0])
		if !knownEnforcementTiers[tier] {
			return false, nil, fmt.Errorf("unknown plan tier %q in enforcement policy", kv[0])
		}
		switch mode := normalizeTier(kv[1]); mode {
		case "enforce":
			overrides[tier] = true
		case "shadow":
			overrides[tier] = false
		default:
			return false, nil, fmt.Errorf("unknown enforcement mode %q for tier %q (want enforce|shadow)", kv[1], kv[0])
		}
	}
	return false, overrides, nil
}

// publishEnforcementModesLocked mirrors the policy into the
// entitlement_tier_enforced gauge. Caller holds the policy lock.
func publishEnforcementModesLocked() {
	for _, tier := range []string{"free", "basic", "pro", "enterprise"} {
		v := 0.0
		if enforcementPolicy.defaultEnforce {
			v = 1.0
		}
		if enforce, ok := enforcementPolicy.enforce[tier]; ok {
			v = 0.0
			if enforce {
				v = 1.0
			}
		}
		entitlementTierEnforced.WithLabelValues(tier).Set(v)
	}
}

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
