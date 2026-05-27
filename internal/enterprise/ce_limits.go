package enterprise

import (
	"context"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"
)

const (
	CEMaxAgents           = 3
	CEMaxPersistentAgents = 1
	CEMaxConcurrentAgents = 1
	CESandboxMemoryMB     = 512
)

// CheckCELimit enforces a CE usage limit by counting rows against a threshold.
// The countQuery must return a single integer (COUNT(*)).
//
// Pass a non-nil LicenseMonitor to skip enforcement when a cloud license is
// active. If monitor is nil, limits are always enforced.
func CheckCELimit(ctx context.Context, db *sqlx.DB, monitor LicenseMonitor, countQuery string, args []interface{}, limit int, resourceName string) error {

	queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var count int
	if err := db.GetContext(queryCtx, &count, countQuery, args...); err != nil {
		return fmt.Errorf("failed to check %s limit: %w", resourceName, err)
	}
	if count >= limit {
		return fmt.Errorf("%s limit reached: %d/%d — upgrade to Everstack Cloud for higher limits (https://everstack.ai/pricing)", resourceName, count, limit)
	}
	return nil
}

// CheckPlanLimit enforces a plan-tier usage limit by counting rows against
// the limit from the license state's UsageLimits array. For CE builds or
// EE without an active license, it falls back to the CE constant.
func CheckPlanLimit(ctx context.Context, db *sqlx.DB, monitor LicenseMonitor, limitType UsageType, countQuery string, args []interface{}, ceLimit int, resourceName string) error {
	if monitor == nil {
		return CheckCELimit(ctx, db, monitor, countQuery, args, ceLimit, resourceName)
	}

	state := monitor.GetLicenseState()
	if state == nil || !state.Active {
		return CheckCELimit(ctx, db, monitor, countQuery, args, ceLimit, resourceName)
	}

	limit := int64(-1)
	for _, ul := range state.UsageLimits {
		if ul.Type == limitType {
			limit = ul.Limit
			break
		}
	}

	if limit == 0 {
		return fmt.Errorf("%s is not available on your current plan — upgrade at https://everstack.ai/pricing", resourceName)
	}
	if db == nil {
		return nil
	}

	queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var count int
	if err := db.GetContext(queryCtx, &count, countQuery, args...); err != nil {
		return fmt.Errorf("failed to check %s limit: %w", resourceName, err)
	}
	if int64(count) >= limit {
		return fmt.Errorf("%s limit reached: %d/%d — upgrade your plan for higher limits (https://everstack.ai/pricing)", resourceName, count, limit)
	}
	return nil
}
