package enterprise

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/everstacklabs/everstack/internal/billingidentity"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/pkg/plans"
)

// ErrPlanLookupUnavailable means the organization's plan could not be read, so
// a feature check can neither allow nor refuse. Callers answer "try again",
// never an upgrade prompt.
var ErrPlanLookupUnavailable = errors.New("plan lookup unavailable")

// ManagedFeature reports whether the Cloud plan of the tenant on ctx includes
// a feature, read from the plan's feature list in pkg/plans/plans.json.
//
// applies is false off a managed gateway (and on dev builds): the caller then
// uses the self-hosted license check. On a managed gateway:
//   - an internal organization (exempt from plan caps) has every feature;
//   - a tenant with no organization, or a contested one, gets the free plan;
//   - a failed lookup returns ErrPlanLookupUnavailable.
//
// Unlike plan limits, features are not subject to shadow enforcement: a
// feature a plan does not list is simply not available.
func ManagedFeature(ctx context.Context, feature string) (enabled, applies bool, err error) {
	if IsDev() || !ManagedGateway() {
		return false, false, nil
	}
	if !hasEntitlementPrincipal(ctx) {
		return false, true, nil
	}
	tenantID := strings.TrimSpace(contextkeys.GetTenantID(ctx))
	if tenantID == "" {
		return false, true, nil
	}

	tier := "free"
	switch r := currentPlanResolver().(type) {
	case OrgScopeResolver:
		org, lookupErr := r.ResolveOrgScope(ctx, tenantID)
		switch {
		case lookupErr == nil:
			if org.Exempt {
				return true, true, nil
			}
			if org.Tier != "" {
				tier = org.Tier
			}
		case errors.Is(lookupErr, billingidentity.ErrNoOrganization), errors.Is(lookupErr, billingidentity.ErrContestedTenant):
			// No organization to read a plan from: the free plan applies.
		default:
			return false, true, fmt.Errorf("%w: %v", ErrPlanLookupUnavailable, lookupErr)
		}
	case nil:
		return false, true, ErrPlanLookupUnavailable
	default:
		if t, ok := r.PlanTier(ctx, tenantID); ok && t != "" {
			tier = t
		}
	}
	return planHasFeature(tier, feature), true, nil
}

func planHasFeature(tier, feature string) bool {
	cfg, err := plans.Embedded()
	if err != nil || cfg == nil {
		return false
	}
	plan, ok := cfg.GetPlan(normalizeTier(tier))
	if !ok {
		return false
	}
	for _, f := range plan.Features {
		if f.Name == feature {
			return f.Enabled
		}
	}
	return false
}
