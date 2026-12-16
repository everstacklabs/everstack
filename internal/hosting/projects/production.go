package projects

import (
	"context"

	"github.com/everstacklabs/everstack/internal/hosting/pushauth"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// A replica and its origin have different row locks. Grouping edits take the
// exclusive side of this instance lock so even a write addressed to a peer
// observes an origin placed by a different gateway. No probe runs under it.
const lockGrouping = `SELECT pg_advisory_xact_lock(hashtextextended('hosting-projects/'||$1,0))`
const lockDeployment = `SELECT pg_advisory_xact_lock_shared(hashtextextended('hosting-projects/'||$1,0))`

// Pool membership is bidirectional. A machine that was placed before the
// operator disabled projects may have joined an unplaced app in the interim.
// Only current incarnations count. Membership survives loss of serving state.
const productionPools = `WITH production AS (
 SELECT h.sandbox_id,h.incarnation,h.environment_id,h.project_id,h.component_id
 FROM hosting_placements h
 JOIN hosting_environments e ON e.tenant_id=h.tenant_id AND e.project_id=h.project_id
   AND e.id=h.environment_id AND e.kind='production'
 JOIN sandbox_instances o ON o.id=h.sandbox_id AND o.workspace_incarnation=h.incarnation
   AND COALESCE(NULLIF(o.instance_id,''),o.tenant_id)=$1
 WHERE h.tenant_id=$1
), members AS (
 SELECT a.sandbox_id AS origin,m.id,m.incarnation
 FROM sandbox_apps a
 JOIN sandbox_instances o ON o.id=a.sandbox_id AND o.workspace_incarnation=a.incarnation
   AND COALESCE(NULLIF(o.instance_id,''),o.tenant_id)=$1
 LEFT JOIN sandbox_app_releases r ON r.app_label=a.label AND r.id=a.pending_release
   AND r.state IN ('queued','building')
 CROSS JOIN LATERAL (
   SELECT a.sandbox_id AS id,a.incarnation
   UNION ALL SELECT t.sandbox_id,t.incarnation FROM sandbox_app_targets t
     WHERE t.release_id=a.active_release AND t.position>0
   UNION ALL SELECT machine->>'ID',machine->>'Incarnation' FROM jsonb_array_elements(r.spec->'Machines') machine
     WHERE machine->>'ID'<>a.sandbox_id
 ) m
 WHERE a.tenant_id=$1
)`

const productionMachines = productionPools + `
 SELECT p.sandbox_id AS id,p.environment_id FROM production p WHERE p.sandbox_id=ANY($2::text[])
 UNION
 SELECT s.id,p.environment_id FROM production p
 JOIN members anchor ON anchor.id=p.sandbox_id AND anchor.incarnation=p.incarnation
 JOIN members peer ON peer.origin=anchor.origin
 JOIN sandbox_instances s ON s.id=peer.id AND s.workspace_incarnation=peer.incarnation
 WHERE COALESCE(NULLIF(s.instance_id,''),s.tenant_id)=$1 AND s.id=ANY($2::text[]) LIMIT 9`

// Publish describes a deployment, including a worker with no public port.
// Configuration edits do not add machines or expose a new listener.
type Publish struct {
	Pool []string
	Port int
	// Filled under the production write lock for a release whose local
	// creator and platform actor have different identities.
	ActivityActor string
}

// CheckWrite can reject a request before expensive work, but the check with
// the write transaction is authoritative. Take locks in a separate statement:
// a SELECT that waited for placement still has its pre-lock snapshot.
func (s *Store) CheckWrite(ctx context.Context, tx *sqlx.Tx, tenant, id string, publish *Publish, unpublish bool) error {
	return s.checkWrite(ctx, tx, tenant, id, publish, unpublish, nil, "")
}

// LockPushPool establishes the same lock order as a human deployment before
// taking the app and approval row locks. It grants no write permission.
func (s *Store) LockPushPool(ctx context.Context, tx *sqlx.Tx, tenant string, machines []string) error {
	if s.For(tenant) == nil || tx == nil || len(machines) == 0 || len(machines) > 8 {
		return ErrForbidden
	}
	return lockDeploymentPool(ctx, tx, tenant, machines, true)
}

func lockDeploymentPool(ctx context.Context, tx *sqlx.Tx, tenant string, machines []string, requireAll bool) error {
	if _, err := tx.ExecContext(ctx, lockDeployment, tenant); err != nil {
		return err
	}
	var locked []string
	if err := tx.SelectContext(ctx, &locked, `SELECT s.id FROM sandbox_instances s
 WHERE COALESCE(NULLIF(s.instance_id,''),s.tenant_id)=$1 AND s.id=ANY($2::text[]) ORDER BY s.id FOR UPDATE`, tenant, pq.Array(machines)); err != nil {
		return err
	}
	if requireAll && len(locked) != len(machines) {
		return ErrForbidden
	}
	return nil
}

// CheckPushWrite only accepts publication of the approved Production origin.
// A disappearing placement must never turn this into an unplaced write.
func (s *Store) CheckPushWrite(ctx context.Context, tx *sqlx.Tx, tenant, id, placement string, publish *Publish, proof *pushauth.PushAuthority) error {
	if tx == nil || s.For(tenant) == nil || publish == nil || !proof.Publish(tenant, id, placement, publish.Pool, publish.Port) {
		return ErrForbidden
	}
	return s.checkWrite(ctx, tx, tenant, id, publish, false, proof, placement)
}

func (s *Store) checkWrite(ctx context.Context, tx *sqlx.Tx, tenant, id string, publish *Publish, unpublish bool, proof *pushauth.PushAuthority, placement string) error {
	if s.For(tenant) == nil {
		return nil
	}
	var pool []string
	if publish != nil {
		pool = publish.Pool
	}
	if !validID(tenant) || !validID(id) || len(pool) > 7 {
		return ErrInvalid
	}
	for _, peer := range pool {
		if !validID(peer) {
			return ErrInvalid
		}
	}
	machines := append([]string{id}, pool...)
	ids := pq.Array(machines)
	var db sqlx.QueryerContext = s.DB
	if tx != nil {
		if err := lockDeploymentPool(ctx, tx, tenant, machines, proof != nil); err != nil {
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
		if proof != nil {
			return ErrForbidden
		}
		return nil
	}
	var access Permissions
	if proof != nil {
		var incarnation string
		if err := tx.GetContext(ctx, &incarnation, `SELECT h.incarnation FROM hosting_placements h
 JOIN hosting_environments e ON e.tenant_id=h.tenant_id AND e.project_id=h.project_id AND e.id=h.environment_id
 WHERE h.tenant_id=$1 AND h.sandbox_id=$2 AND h.placement_id=$3 AND e.kind='production'`, tenant, id, placement); err != nil {
			return err
		}
		access = PushAccess(proof, tenant, id, incarnation)
	} else {
		access = Access(ctx, tenant)
	}
	if !access.Production || (unpublish && !access.Delete) || ctx.Value(denyProductionKey{}) == true {
		return ErrForbidden
	}
	if unpublish {
		return nil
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
	if publish != nil {
		if err := s.checkControlPort(ctx, db, tenant, machines, publish.Port); err != nil {
			return err
		}
		if tx != nil {
			if err := checkProductionVolumes(ctx, tx, tenant, machines); err != nil {
				return err
			}
			if proof == nil {
				publish.ActivityActor = releaseActor(ctx, tenant)
			} else {
				publish.ActivityActor = "github_push"
			}
		}
	}
	return nil
}
