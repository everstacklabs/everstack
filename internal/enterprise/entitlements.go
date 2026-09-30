package enterprise

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/jmoiron/sqlx"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/pkg/plans"
	"github.com/everstacklabs/everstack/pkg/tenant"
)

// Entitlements is the resolved set of usage limits a request operates under.
// It is the code form of the resolution truth table in
// docs/design/editions-and-billing.md section 3:
//
//	dev build                  -> unlimited
//	managed tenant, plan known -> that plan's limits (from pkg/plans)
//	managed tenant, plan nil   -> unlimited (legacy bypass, incremental rollout)
//	managed tenant, tier resolved, shadow on  -> unlimited, limits logged
//	managed tenant, tier resolved, shadow off -> that plan's limits
//	active license             -> the license state's limits (grace included)
//	otherwise                  -> CE limits (= free plan)
//
// Feature gating intentionally stays with FeatureGateInterceptor and the
// license monitor (they carry per-tenant overrides the resolver cannot see);
// this type resolves LIMITS.
type Entitlements struct {
	// Tier is the effective plan tier ("free", "basic", "pro", "enterprise",
	// or "dev").
	Tier string
	// Source records which truth-table row applied: "dev", "managed-plan",
	// "managed-bypass", "license", or "ce". Useful in error messages and logs.
	Source string
	// Limits maps usage types to caps (-1 or absent = unlimited,
	// 0 = unavailable). A nil map means everything is unlimited.
	Limits map[UsageType]int64
}

// Limit returns the cap for a usage type. ok=false means unlimited.
func (e Entitlements) Limit(t UsageType) (limit int64, ok bool) {
	if e.Limits == nil {
		return -1, false
	}
	v, present := e.Limits[t]
	if !present || v < 0 {
		return -1, false
	}
	return v, true
}

// managedGateway records whether this process serves other people's tenants,
// i.e. a shared cloud gateway rather than someone's own install. Set once at
// startup from cmd/serve; a process is one or the other for its whole life.
//
// It is process state rather than a context value because the enforcement
// points that need it (entitlement resolution, licence middleware) run on
// contexts that may not descend from the one the startup flag was set on.
var managedGateway atomic.Bool

// ManagedGateway reports whether this process serves other people's tenants.
func ManagedGateway() bool { return managedGateway.Load() }

// ResolveEntitlements resolves the effective entitlements for a request.
// It records every outcome in the entitlementResolutions counter (EVS-6
// shadow sink: source × tier mix, no tenant labels) and delegates the
// truth-table logic to resolveEntitlements.
func ResolveEntitlements(ctx context.Context, monitor LicenseMonitor) Entitlements {
	ent := resolveEntitlements(ctx, monitor)
	observeEntitlementResolution(ent)
	return ent
}

func resolveEntitlements(ctx context.Context, monitor LicenseMonitor) Entitlements {
	if IsDev() {
		return Entitlements{Tier: "dev", Source: "dev"}
	}

	if tc := tenant.ConfigFromContext(ctx); tc != nil {
		if tc.PlanTier != nil && *tc.PlanTier != "" {
			if limits, ok := planLimitsForTier(*tc.PlanTier); ok {
				return Entitlements{Tier: *tc.PlanTier, Source: "managed-plan", Limits: limits}
			}
			// Unknown tier string or unparseable plans data: fail open for
			// managed tenants (cloud availability beats gateway-local
			// enforcement; the cloud-side billing path still meters).
			logger.Warnf("entitlements: unknown managed plan tier %q, applying managed bypass", *tc.PlanTier)
		}
		return Entitlements{Tier: "", Source: "managed-bypass"}
	}

	if Edition() != "ce" && monitor != nil {
		if state := monitor.GetLicenseState(); state != nil && state.Active {
			if len(state.UsageLimits) == 0 {
				// Plan data missing on an active license: fail closed to CE
				// limits until a refresh delivers the real plan
				// (editions-and-billing.md, fail-open fix).
				return Entitlements{Tier: state.Tier, Source: "license-degraded-data", Limits: ceLimitsCopy()}
			}
			limits := make(map[UsageType]int64, len(state.UsageLimits))
			for _, ul := range state.UsageLimits {
				limits[ul.Type] = ul.Limit
			}
			return Entitlements{Tier: state.Tier, Source: "license", Limits: limits}
		}
	}

	return Entitlements{Tier: "free", Source: "ce", Limits: ceLimitsCopy()}
}

func planLimitsForTier(tier string) (map[UsageType]int64, bool) {
	cfg, err := plans.Embedded()
	if err != nil || cfg == nil {
		return nil, false
	}
	plan, ok := cfg.GetPlan(tier)
	if !ok {
		return nil, false
	}
	limits := make(map[UsageType]int64, len(plan.UsageLimits))
	for _, ul := range plan.UsageLimits {
		limits[UsageType(ul.Type)] = ul.Value
	}
	return limits, true
}

func ceLimitsCopy() map[UsageType]int64 {
	limits := make(map[UsageType]int64, len(CEUsageLimits))
	for k, v := range CEUsageLimits {
		limits[k] = v
	}
	return limits
}

var ErrResourceLimit = errors.New("resource limit reached")

func CheckResourceLimit(ctx context.Context, db *sqlx.DB, monitor LicenseMonitor, limitType UsageType, countQuery string, args []interface{}, delta int64, resourceName string) error {
	ent := ResolveEntitlements(ctx, monitor)
	limit, capped := ent.Limit(limitType)
	if !capped {
		return nil
	}
	if limit == 0 {
	}
	if db == nil {
		return nil
	}

	queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var count int64
	return nil
}

// ResourceUnavailable reports whether a usage type is entirely unavailable
// (limit 0) under the current entitlements, without running a count query.
// For handlers that gate creation of a resource whose own cap lives on a
// different limit type, and that therefore have nothing to count here.
func ResourceUnavailable(ctx context.Context, monitor LicenseMonitor, limitType UsageType) bool {
	limit, capped := ResolveEntitlements(ctx, monitor).Limit(limitType)
	return capped && limit == 0
}
