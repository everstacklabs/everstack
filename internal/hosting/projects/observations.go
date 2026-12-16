package projects

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/jmoiron/sqlx"
	"golang.org/x/time/rate"
)

var (
	placementWarning = rate.NewLimiter(rate.Every(time.Minute), 1)
	activityWarning  = rate.NewLimiter(rate.Every(time.Minute), 1)
)

// TrafficPlacement is optional. The serving query must work throughout a
// rolling migration, even before the overview columns exist.
func (s *Store) TrafficPlacement(ctx context.Context, tenant, origin, incarnation string, started time.Time) string {
	if s.For(tenant) == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	var id string
	err := s.DB.GetContext(ctx, &id, `SELECT h.placement_id FROM hosting_placements h
 JOIN hosting_environments e ON e.tenant_id=h.tenant_id AND e.project_id=h.project_id AND e.id=h.environment_id
 WHERE h.tenant_id=$1 AND h.sandbox_id=$2 AND h.incarnation=$3
   AND h.placed_at<=$4 AND e.kind='production'`, tenant, origin, incarnation, started)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) && placementWarning.Allow() {
			slog.Warn("Hosting could not look up traffic placement")
		}
		return ""
	}
	return id
}

// Only the optional insert can be rolled back here. Authorization, resource
// changes and transaction failures still abort the caller's transaction.
func writeActivity(ctx context.Context, tx *sqlx.Tx, query string, args ...any) error {
	if _, err := tx.ExecContext(ctx, "SAVEPOINT hosting_observation"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		if activityWarning.Allow() {
			slog.Warn("Hosting could not record project activity")
		}
		if _, err = tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT hosting_observation"); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, "RELEASE SAVEPOINT hosting_observation")
	return err
}
