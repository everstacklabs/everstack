package projects

import (
	"context"
	"database/sql"
	"time"

	"github.com/lib/pq"
)

// Start at the addressed machines. The active pool is indexed by sandbox ID,
// but during a build only the pending release spec contains the new pool.
// A placed app remains protected after unpublish or a failed first
// release. Read only this instance's pending specs by release ID so we
// don't need a JSON index over the entire live release history.
const machineOriginsSQL = `), requested AS MATERIALIZED (
 SELECT s.id,s.workspace_incarnation AS incarnation
 FROM targets t JOIN sandbox_instances s ON s.id=t.id
 WHERE COALESCE(NULLIF(s.instance_id,''),s.tenant_id)=$1
), pending AS MATERIALIZED (
 SELECT a.sandbox_id,r.spec->'Machines' AS machines
 FROM sandbox_apps a
 JOIN sandbox_app_releases r ON r.id=a.pending_release AND r.app_label=a.label
 WHERE a.tenant_id=$1 AND a.pending_release IS NOT NULL AND r.state IN ('queued','building')
), origins AS MATERIALIZED (
 SELECT id FROM requested
 UNION
 SELECT a.sandbox_id FROM requested s
 JOIN sandbox_app_targets t ON t.sandbox_id=s.id AND t.incarnation=s.incarnation
 JOIN sandbox_app_releases r ON r.id=t.release_id
 JOIN sandbox_apps a ON a.tenant_id=$1 AND a.label=r.app_label AND a.active_release=r.id
 UNION
 SELECT a.sandbox_id FROM requested s
 JOIN pending a ON a.machines @> jsonb_build_array(jsonb_build_object('ID',s.id,'Incarnation',s.incarnation))
)`

// AccessTargetIDs locks just the addressed machine and its current pool
// origins against placement. Collect all IDs before returning even for a
// replica. The next statement then sees placements committed before the lock.
// $1 is the instance and $2 the owned machine ID.
const AccessTargetIDs = `ARRAY(WITH targets(id) AS (SELECT $2::text` + machineOriginsSQL + `
 SELECT o.id FROM origins a JOIN sandbox_instances o ON o.id=a.id
 WHERE COALESCE(NULLIF(o.instance_id,''),o.tenant_id)=$1
 ORDER BY o.id FOR KEY SHARE OF o NOWAIT)`

const machineSQL = machineOriginsSQL + `, members AS MATERIALIZED (
 SELECT pool.id,pool.incarnation FROM origins
 JOIN sandbox_apps a ON a.tenant_id=$1 AND a.sandbox_id=origins.id
 JOIN sandbox_instances o ON o.id=a.sandbox_id AND o.workspace_incarnation=a.incarnation
   AND COALESCE(NULLIF(o.instance_id,''),o.tenant_id)=$1
 LEFT JOIN sandbox_app_releases r ON r.app_label=a.label AND r.id=a.pending_release
   AND r.state IN ('queued','building')
 CROSS JOIN LATERAL (
   SELECT a.sandbox_id AS id,a.incarnation
   UNION ALL SELECT t.sandbox_id,t.incarnation FROM sandbox_app_targets t
     WHERE t.release_id=a.active_release
   UNION ALL SELECT m->>'ID',m->>'Incarnation' FROM jsonb_array_elements(r.spec->'Machines') m
 ) pool
)
SELECT EXISTS (
 SELECT 1 FROM members pool
 JOIN hosting_placements h ON h.tenant_id=$1 AND h.sandbox_id=pool.id AND h.incarnation=pool.incarnation
 JOIN hosting_environments e ON e.tenant_id=h.tenant_id AND e.project_id=h.project_id
   AND e.id=h.environment_id AND e.kind='production'
 WHERE h.incarnation=(SELECT p.workspace_incarnation FROM sandbox_instances p
   WHERE p.id=pool.id AND COALESCE(NULLIF(p.instance_id,''),p.tenant_id)=$1)
)`

func (s *Store) checkTargets(ctx context.Context, tenant string, destroy bool, targets string, args ...any) error {
	return s.checkTargetsTx(ctx, nil, tenant, destroy, targets, args...)
}

func (s *Store) checkTargetsTx(ctx context.Context, tx *sql.Tx, tenant string, destroy bool, targets string, args ...any) error {
	if s.For(tenant) == nil {
		return nil
	}
	if s.DB == nil {
		return errAccessUnavailable
	}
	if !validID(tenant) {
		return ErrForbidden
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var protected bool
	query := s.DB.QueryRowContext
	if tx != nil {
		query = tx.QueryRowContext
	}
	if err := query(ctx, `WITH targets(id) AS (`+targets+machineSQL, append([]any{tenant}, args...)...).Scan(&protected); err != nil {
		return err
	}
	if protected {
		access := Access(ctx, tenant)
	}
	return nil
}

// CheckMachines is for external writes after resolving ownership. In contrast
// to CheckWrite, a placement alone does not protect a development machine.
func (s *Store) CheckMachines(ctx context.Context, tenant string, ids []string, destroy bool) error {
	return s.CheckMachinesTx(ctx, nil, tenant, ids, destroy)
}

// CheckMachinesTx evaluates production access after the caller locks the
// target and its pool origins. Pass nil for admission without a transaction.
func (s *Store) CheckMachinesTx(ctx context.Context, tx *sql.Tx, tenant string, ids []string, destroy bool) error {
	return s.checkTargetsTx(ctx, tx, tenant, destroy, `SELECT unnest($2::text[])`, pq.Array(ids))
}

// Recovery retries the stored desired state. A caller with Production
// alone may retry a non-destructive transition. The other targets need
// Delete too, using the same snapshot as the placement lookup.
func (s *Store) CheckRecovery(ctx context.Context, tenant, id string) error {
	if s.For(tenant) == nil {
		return nil
	}
	return s.checkTargets(ctx, tenant, true, `SELECT id FROM sandbox_instances
 WHERE id=$2 AND COALESCE(NULLIF(instance_id,''),tenant_id)=$1
   AND (NOT $3::boolean OR desired_state NOT IN ('running','sleeping','archived'))`, id, allowRetry)
}

// Destroy can purge the newest row, even when terminated. Jobs prefer
// live rows. Include both during handover and keep ties fail-closed.
func (s *Store) CheckSession(ctx context.Context, tenant, session string, ids []string, destroy bool) error {
	return s.checkTargets(ctx, tenant, destroy, `SELECT id FROM (
 SELECT id,destroyed_at,created_at,max(created_at) OVER () AS latest FROM sandbox_instances
 WHERE session_id=$2 AND COALESCE(NULLIF(instance_id,''),tenant_id)=$1
 ) s WHERE destroyed_at IS NULL OR created_at=latest
 UNION SELECT unnest($3::text[])`, session, pq.Array(ids))
}

// CheckWorkload never inherits a user's production permission. The only
// approved ID is the machine saved on a scheduled job or signed webhook.
// Agent runs have no such grant. Include cold session mappings before a
// manager can adopt, revive or replace a guest.
func (s *Store) CheckWorkload(ctx context.Context, tenant string, ids, sessions []string, approved string) error {
	ctx = DenyProductionWrite(ctx)
	if len(sessions) == 0 {
		return s.CheckMachines(ctx, tenant, ids, false)
	}
	return s.checkTargets(ctx, tenant, false, `SELECT id FROM (
 SELECT id FROM (
   SELECT id,destroyed_at,created_at,max(created_at) OVER (PARTITION BY session_id) AS latest
   FROM sandbox_instances WHERE session_id=ANY($2::text[])
     AND COALESCE(NULLIF(instance_id,''),tenant_id)=$1
 ) s WHERE destroyed_at IS NULL OR ($4='' AND created_at=latest)
 UNION SELECT unnest($3::text[])
 ) candidates WHERE id<>$4`, pq.Array(sessions), pq.Array(ids), approved)
}
