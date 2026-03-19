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
