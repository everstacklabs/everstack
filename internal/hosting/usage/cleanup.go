package usage

import (
	"context"
	"fmt"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// PurgeDeleted is for a trusted control-plane cleanup caller only. Drain
// observers and remove the instance from all gateways before calling it.
// Verify the soft deletion on the accounts primary on every page. A missing
// row, an absent tenant schema or a disabled gate alone is never proof.
// Retry until done. A competing sweep or a full page returns false.
func (l *Ledger) PurgeDeleted(ctx context.Context, accounts *sqlx.DB, tenant string) (done bool, err error) {
	id, err := uuid.Parse(tenant)
	if err != nil || id == uuid.Nil || id.String() != tenant {
		return false, projects.ErrInvalid
	}
	if l == nil || l.db == nil || accounts == nil || l.instances.Contains(tenant) {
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
	tx, err := l.db.BeginTxx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var won bool
	var at time.Time
	if err = tx.QueryRowContext(ctx, electionSQL, tenant).Scan(&won, &at); err != nil || !won {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, "SET LOCAL lock_timeout='250ms'"); err != nil {
		return false, err
	}
	left := int64(pageSize)
	for _, table := range []string{"readings", "entries", "builds", "allocations", "bindings", "periods"} {
		query := fmt.Sprintf(`DELETE FROM hosting_usage_%[1]s WHERE tenant_id=$1 AND ctid IN
			(SELECT ctid FROM hosting_usage_%[1]s WHERE tenant_id=$1 LIMIT $2)`, table)
		result, err := tx.ExecContext(ctx, query, tenant, left)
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
