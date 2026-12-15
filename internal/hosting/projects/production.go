package projects

import (
	"context"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// A replica and its origin have different row locks. Grouping edits take the
// exclusive side of this instance lock so even a write addressed to a peer
// observes an origin placed by a different gateway. No probe runs under it.
const lockGrouping = `SELECT pg_advisory_xact_lock(hashtextextended('hosting-projects/'||$1,0))`
const lockDeployment = `SELECT pg_advisory_xact_lock_shared(hashtextextended('hosting-projects/'||$1,0))`

// Machine membership follows the serving and pending releases, never a
// previous incarnation, a retired release, or a user-supplied pool claim.
const productionMachines = `WITH production AS (
 SELECT h.sandbox_id,h.incarnation,h.environment_id,a.active_release,r.spec->'Machines' AS pending
 FROM hosting_placements h
 JOIN hosting_environments e ON e.tenant_id=h.tenant_id AND e.project_id=h.project_id
   AND e.id=h.environment_id AND e.kind='production'
 JOIN sandbox_instances o ON o.id=h.sandbox_id AND o.workspace_incarnation=h.incarnation
   AND COALESCE(NULLIF(o.instance_id,''),o.tenant_id)=$1
 LEFT JOIN sandbox_apps a ON a.sandbox_id=o.id AND a.incarnation=o.workspace_incarnation AND a.tenant_id=$1
 LEFT JOIN sandbox_app_releases r ON r.app_label=a.label AND r.id=a.pending_release
 WHERE h.tenant_id=$1)
 SELECT DISTINCT s.id,p.environment_id
 FROM sandbox_instances s JOIN production p ON
   (p.sandbox_id=s.id AND p.incarnation=s.workspace_incarnation)
   OR EXISTS (SELECT 1 FROM sandbox_app_targets t WHERE t.sandbox_id=s.id
       AND t.incarnation=s.workspace_incarnation AND t.release_id=p.active_release)
   OR p.pending @> jsonb_build_array(jsonb_build_object('ID',s.id,'Incarnation',s.workspace_incarnation))
 WHERE COALESCE(NULLIF(s.instance_id,''),s.tenant_id)=$1 AND s.id=ANY($2::text[]) LIMIT 9`

// CheckWrite can reject a request before expensive work, but the check with
// the write transaction is authoritative. Take locks in a separate statement:
// a SELECT that waited for placement still has its pre-lock snapshot.
func (s *Store) CheckWrite(ctx context.Context, tx *sqlx.Tx, tenant, id string, pool []string, unpublish bool) error {
	if s == nil {
		return nil
	}
	if !validID(tenant) || !validID(id) || len(pool) > 7 {
		return ErrInvalid
	}
	for _, peer := range pool {
		if !validID(peer) {
			return ErrInvalid
		}
	}
	ids := pq.Array(append([]string{id}, pool...))
	var db sqlx.QueryerContext = s.DB
	if tx != nil {
		if _, err := tx.ExecContext(ctx, lockDeployment, tenant); err != nil {
			return err
		}
		var locked []string
		if err := tx.SelectContext(ctx, &locked, `SELECT s.id FROM sandbox_instances s
 WHERE COALESCE(NULLIF(s.instance_id,''),s.tenant_id)=$1 AND s.id=ANY($2::text[]) ORDER BY s.id FOR UPDATE`, tenant, ids); err != nil {
			return err
		}
		db = tx
	}
	var rows []struct {
		ID          string
		Environment string `db:"environment_id"`
	}
	if err := sqlx.SelectContext(ctx, db, &rows, productionMachines, tenant, ids); err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	access := Access(ctx, tenant)
	if !access.Production || (unpublish && !access.Delete) || ctx.Value(denyProductionKey{}) == true {
		return ErrForbidden
	}
	var origin string
	for _, row := range rows {
		if row.ID == id {
			origin = row.Environment
		}
	}
	for _, row := range rows {
		if row.Environment != origin {
			return ErrBusy
		}
	}
	return nil
}
