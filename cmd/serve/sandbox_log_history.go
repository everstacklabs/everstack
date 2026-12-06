package serve

import (
	"context"
	"time"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/internal/billingidentity"
	"github.com/everstacklabs/everstack/internal/enterprise"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
	"github.com/everstacklabs/everstack/pkg/plans"
	"github.com/jmoiron/sqlx"
)

// sandboxLogRetention is independent of usage-limit rollout. History needs a
// current retention window even for tiers where other usage limits are in shadow mode.
func sandboxLogRetention(managed bool, db *sqlx.DB, monitor enterprise.LicenseMonitor, cfg validator.SandboxLogHistoryConfig) loghistory.RetentionResolver {
	catalog, _ := plans.Embedded()
	return func(ctx context.Context, tenantID string) (int, bool) {
		tier := "free"
		var licensedDays int64
		switch {
		case managed:
			lookup, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			org, err := billingidentity.ResolveActiveOrganization(lookup, db, tenantID)
			if err != nil {
				return 0, false
			}
			tier = org.Tier
		case monitor != nil:
		}
		tier = plans.CanonicalTier(tier)
		if tier == "enterprise" && cfg.EnterpriseRetentionDays > 0 {
			return cfg.EnterpriseRetentionDays, true
		}
		if licensedDays > 0 {
			return int(licensedDays), true
		}
		days, ok := catalog.GetPlanLimits(tier).GetUsageLimit(string(enterprise.UsageTypeSandboxLogRetention))
		return int(days), ok && days > 0
	}
}
