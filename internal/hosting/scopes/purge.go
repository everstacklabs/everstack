package scopes

import (
	"context"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

const purgePage = 1000

var purgeTables = []string{
	"hosting_placement_intervals", "hosting_app_target_intervals",
	"hosting_resource_series", "hosting_series_watermarks", "hosting_user_visits",
	"hosting_user_pins", "hosting_user_recents",
}

// PurgeDeleted is for a trusted control-plane cleanup caller only, with the
// same contract as the usage ledger's PurgeDeleted: remove the instance from
// all gateways first, and verify the soft deletion on the accounts primary
// on every page. A missing row, an absent tenant schema or a disabled gate
// alone is never proof. Retry until done; a competing pass or a full page
// returns false. Like the ledger's, it has no caller yet.
func (s *Service) PurgeDeleted(ctx context.Context, accounts *sqlx.DB, tenant string) (done bool, err error) {
	id, err := uuid.Parse(tenant)
	if err != nil || id == uuid.Nil || id.String() != tenant {
		return false, projects.ErrInvalid
	}
	if s == nil || s.db == nil || accounts == nil || s.instances.Contains(tenant) {
		return false, projects.ErrForbidden
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var deleted bool
	err = accounts.GetContext(ctx, &deleted, `SELECT EXISTS (SELECT 1 FROM everstack.managed_instances
		WHERE id=$1 AND deleted_at IS NOT NULL AND status='deleting')`, tenant)
	if err != nil {
		return false, err
	}
	if !deleted {
		return false, projects.ErrNotFound
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var won bool
	if err = tx.QueryRowContext(ctx, electionSQL, tenant).Scan(&won); err != nil || !won {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, "SET LOCAL lock_timeout='250ms'"); err != nil {
		return false, err
	}
	left := int64(purgePage)
	for _, table := range purgeTables {
		result, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE tenant_id=$1 AND ctid IN
			(SELECT ctid FROM `+table+` WHERE tenant_id=$1 LIMIT $2)`, tenant, left)
		if err != nil {
			return false, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return false, err
		}
		left -= n
		if left == 0 {
			break
		}
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return left > 0, nil
}
