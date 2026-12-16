package buckets

import (
	"context"
	"database/sql"
	"errors"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/jmoiron/sqlx"
)

type Removal struct {
	Revision int64  `json:"revision"`
	Confirm  string `json:"confirm"`
}

// RemoveTx requires the same exclusive grouping and parent edit contract as
// CreateTx. Closing means commit the admission fence, let Reconcile finish
// outstanding absence checks and retry with fresh authority. Only a final
// removal should emit removal activity and advance the project revision.
func (s *Store) RemoveTx(ctx context.Context, tx *sqlx.Tx, p Scope, in Removal) (removed Bucket, closing bool, err error) {
	if _, err = s.check(ctx, p, deleteBucket); err != nil {
		return Bucket{}, false, err
	}
	revision, err := lockParent(ctx, tx, p)
	if err != nil {
		return Bucket{}, false, err
	}
	b, err := s.bucket(ctx, tx, p, true)
	if err != nil {
		return Bucket{}, false, err
	}
	if _, err = s.authorize(ctx, p, deleteBucket); err != nil {
		return Bucket{}, false, err
	}
	if revision != in.Revision {
		return Bucket{}, false, ErrChanged
	}
	if in.Confirm != b.Name {
		return Bucket{}, false, ErrInvalid
	}
	var live, pending bool
	err = tx.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE state='ready')>0,
 count(*) FILTER (WHERE state IN ('uploading','aborting','deleting'))>0
 FROM hosting_bucket_objects WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND bucket_id=$4
 AND state<>'deleted'`,
		p.Tenant, p.Project, p.Environment, p.Bucket).Scan(&live, &pending)
	if err != nil {
		return Bucket{}, false, safeError(err)
	}
	if live {
		return Bucket{}, false, ErrNotEmpty
	}
	if pending || !empty(b) {
		return Bucket{}, false, ErrPending
	}
	return closeEmpty(ctx, tx, p, b)
}

func empty(b Bucket) bool {
	return b.Usage.Bytes == 0 && b.Usage.Objects == 0 && b.Usage.ReservedBytes == 0 && b.Usage.ReservedObjects == 0
}

func closeEmpty(ctx context.Context, tx *sqlx.Tx, p Scope, b Bucket) (removed Bucket, closing bool, err error) {
	args := []any{p.Tenant, p.Project, p.Environment, p.Bucket}
	if err = exactlyOne(tx.ExecContext(ctx, `UPDATE hosting_buckets SET state='closing'
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND id=$4`, args...)); err != nil {
		return Bucket{}, false, err
	}
	// Keep replay fences until closing. Bound each removal even for a very
	// old bucket with many more historical requests than live files.
	_, err = tx.ExecContext(ctx, `DELETE FROM hosting_bucket_objects
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND bucket_id=$4 AND id IN (
 SELECT id FROM hosting_bucket_objects WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3
 AND bucket_id=$4 AND state='deleted' AND retry_at IS NULL LIMIT 512)`, args...)
	if err != nil {
		return Bucket{}, false, safeError(err)
	}
	if err = tx.GetContext(ctx, &closing, `SELECT EXISTS(SELECT 1 FROM hosting_bucket_objects
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND bucket_id=$4)`, args...); err != nil {
		return Bucket{}, false, safeError(err)
	}
	if closing {
		b.State = "closing"
		return b, true, nil
	}
	if err = exactlyOne(tx.ExecContext(ctx, `UPDATE hosting_bucket_creates SET deleted_at=statement_timestamp()
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND bucket_id=$4 AND deleted_at IS NULL`, args...)); err != nil {
		return Bucket{}, false, err
	}
	if err = exactlyOne(tx.ExecContext(ctx, `DELETE FROM hosting_buckets
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND id=$4`, args...)); err != nil {
		return Bucket{}, false, err
	}
	if err = exactlyOne(tx.ExecContext(ctx, `DELETE FROM hosting_product_placements
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND kind='bucket' AND resource_id=$4
 AND component_id=$5 AND placement_id=$6`, p.Tenant, p.Project, p.Environment, p.Bucket, b.ComponentID, b.PlacementID)); err != nil {
		return Bucket{}, false, err
	}
	return b, false, nil
}

// DrainTx prepares at most one bucket and 100 live files for permanent
// instance offboarding. The control plane holds the exclusive grouping lock,
// verifies deletion on every call and commits each batch before Reconcile
// does any physical work. It must retain tenant metadata until done is true.
// This method is deliberately unavailable on the dashboard request path.
func (s *Store) DrainTx(ctx context.Context, tx *sqlx.Tx, instance string) (done bool, err error) {
	if s == nil || tx == nil || s.deleting == nil || !validID(instance) ||
		contextkeys.IsTenantAuthenticated(ctx) || contextkeys.AgentHop(ctx) != 0 {
		return false, ErrForbidden
	}
	ok, err := s.deleting(ctx, tx, instance)
	if err != nil {
		return false, ErrUnavailable
	}
	if !ok {
		return false, ErrForbidden
	}
	p := Scope{Tenant: instance}
	err = tx.QueryRowContext(ctx, `SELECT project_id, environment_id, id::text
 FROM hosting_buckets WHERE tenant_id=$1 ORDER BY id LIMIT 1`, instance).
		Scan(&p.Project, &p.Environment, &p.Bucket)
	if errors.Is(err, sql.ErrNoRows) {
		var drift bool
		if err := tx.GetContext(ctx, &drift, `SELECT EXISTS (SELECT 1 FROM hosting_bucket_usage
 WHERE tenant_id=$1 AND (bytes<>0 OR objects<>0 OR reserved_bytes<>0 OR reserved_objects<>0))`, instance); err != nil || drift {
			return false, ErrUnavailable
		}
		return true, nil
	}
	if err != nil {
		return false, safeError(err)
	}
	if _, err = lockParent(ctx, tx, p); err != nil {
		return false, err
	}
	b, err := s.bucket(ctx, tx, p, true)
	if err != nil {
		return false, err
	}
	if empty(b) {
		_, _, err := closeEmpty(ctx, tx, p, b)
		return false, err
	}
	if err = exactlyOne(tx.ExecContext(ctx, `UPDATE hosting_buckets SET state='closing'
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND id=$4`,
		p.Tenant, p.Project, p.Environment, p.Bucket)); err != nil {
		return false, err
	}
	// Uploads still have a possible late writer. The ordinary lease expiry
	// path owns them, including the final delayed absence check.
	_, err = tx.ExecContext(ctx, `UPDATE hosting_bucket_objects SET
 state='deleting', retry_at=statement_timestamp(), changed_at=statement_timestamp()
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND bucket_id=$4 AND state='ready'
 AND id IN (SELECT id FROM hosting_bucket_objects
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND bucket_id=$4 AND state='ready'
 ORDER BY logical_key,id LIMIT 100)`, p.Tenant, p.Project, p.Environment, p.Bucket)
	return false, safeError(err)
}
