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

// ManagedAlertEntitlements reads the authenticated tenant's Cloud alert policy.
// Self-hosted and dev gateways retain their license policy without plan caps.
func ManagedAlertEntitlements(ctx context.Context) (plans.AlertEntitlements, bool, error) {
	if IsDev() || !ManagedGateway() {
		return plans.AlertEntitlements{}, false, nil
	}
	cfg, err := plans.Embedded()
	if err != nil {
		return plans.AlertEntitlements{}, true, fmt.Errorf("%w: %v", ErrPlanLookupUnavailable, err)
	}
	free := cfg.AlertsForTier("free")
	tenantID := strings.TrimSpace(contextkeys.GetTenantID(ctx))
	if !hasEntitlementPrincipal(ctx) || tenantID == "" {
		return free, true, nil
	}
	tier := "free"
	switch r := currentPlanResolver().(type) {
	case OrgScopeResolver:
		org, err := r.ResolveOrgScope(ctx, tenantID)
		switch {
		case err == nil:
			if org.Exempt {
				return plans.AlertEntitlements{MaxEnabledRules: -1, TargetTypes: []string{"email", "webhook", "channel"}}, true, nil
			}
			tier = normalizeTier(org.Tier)
		case errors.Is(err, billingidentity.ErrNoOrganization), errors.Is(err, billingidentity.ErrContestedTenant):
			// A tenant with no organization (a deleted instance) or a
			// contested one has nobody to manage its alerts: run none.
			return plans.AlertEntitlements{MaxEnabledRules: 0}, true, nil
		default:
			return plans.AlertEntitlements{}, true, fmt.Errorf("%w: %v", ErrPlanLookupUnavailable, err)
		}
	case nil:
		return plans.AlertEntitlements{}, true, ErrPlanLookupUnavailable
	default:
		if t, ok := r.PlanTier(ctx, tenantID); ok {
			tier = normalizeTier(t)
		}
	}
	return cfg.AlertsForTier(tier), true, nil
}

// ManagedAlertEntitlementsForTenant is for background work whose tenant was
// resolved by the server, never for tenant IDs supplied by an RPC body.
func ManagedAlertEntitlementsForTenant(ctx context.Context, tenantID string) (plans.AlertEntitlements, bool, error) {
	return ManagedAlertEntitlements(WithServerResolvedTenant(ctx, tenantID))
}
