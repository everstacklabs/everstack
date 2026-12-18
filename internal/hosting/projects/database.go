package projects

import (
	"context"

	"github.com/everstacklabs/everstack/internal/hosting/pushauth"
	"github.com/jmoiron/sqlx"
)

// Inspection uses the request decision. A tunnel refreshes its own login
// before dialing and throughout its lifetime.
func (s *Store) CheckDatabase(ctx context.Context, tenant, id string) error {
	return s.CheckDatabaseTx(ctx, nil, tenant, id)
}

// The deployment takes lockDeployment before locking the app or service.
// Read the placement on that transaction, including for an unchanged link.
func (s *Store) CheckDatabaseTx(ctx context.Context, tx *sqlx.Tx, tenant, id string) error {
	return s.checkDatabase(ctx, tx, tenant, id, false, nil, "", "")
}

func (s *Store) CheckPushDatabaseTx(ctx context.Context, tx *sqlx.Tx, tenant, label, version, id string, proof *pushauth.PushAuthority) error {
	if tx == nil || s.For(tenant) == nil || !proof.Database(tenant, label, version, id) {
		return ErrForbidden
	}
	return s.checkDatabase(ctx, tx, tenant, id, false, proof, label, version)
}

// Serialize retirement with placement before taking the service row lock.
// A placement that follows retirement cannot place a row with purge_after.
func (s *Store) CheckRetirement(ctx context.Context, tx *sqlx.Tx, tenant, id string) error {
	if s.For(tenant) == nil {
		return nil
	}
	if _, err := tx.ExecContext(ctx, lockDeployment, tenant); err != nil {
		return err
	}
	return s.checkDatabase(ctx, tx, tenant, id, true, nil, "", "")
}

func (s *Store) checkDatabase(ctx context.Context, tx *sqlx.Tx, tenant, id string, retire bool, proof *pushauth.PushAuthority, label, version string) error {
	if s.For(tenant) == nil {
		return nil
	}
	if s.DB == nil {
		return errAccessUnavailable
	}
	var db sqlx.QueryerContext = s.DB
	if tx != nil {
		db = tx
	}
	var placed bool
	err := sqlx.GetContext(ctx, db, &placed, `SELECT EXISTS(
 SELECT 1 FROM hosting_placements h JOIN hosting_environments e
   ON e.tenant_id=h.tenant_id AND e.project_id=h.project_id AND e.id=h.environment_id
 WHERE h.tenant_id=$1 AND h.service_id=$2 AND e.kind='production')`, tenant, id)
	if err != nil {
		return err
	}
	if placed {
		var access Permissions
		if proof != nil {
			access.Production = proof.Database(tenant, label, version, id)
		} else {
			access = Access(ctx, tenant)
		}
		if !access.Production || (retire && !access.Delete) || ctx.Value(denyProductionKey{}) == true {
			return ErrForbidden
		}
	}
	return nil
}

// A link can be saved for the next release, active, or being installed.
// Use precisely the same set in each direction of the placement review.
const linkedServices = `SELECT l.service_id FROM sandbox_app_environment_services l
 JOIN sandbox_app_environments v ON v.tenant_id=l.tenant_id AND v.app_label=l.app_label AND v.version=l.version
 WHERE l.tenant_id=$1 AND l.app_label=a.label AND (v.is_current OR EXISTS (
   SELECT 1 FROM sandbox_app_releases r WHERE r.app_label=a.label AND r.id IN (a.active_release,a.pending_release)
   AND r.spec->>'variable_version'=v.version))`

// A redeploy may have changed the saved version while the previous one
// still serves. Confirm each outside app once, including a pending release.
// The grouping lock excludes new user deployments until placement commits.
const linkedAppsSQL = productionPools + `
SELECT 'linked_app',s.id,'',left(COALESCE(NULLIF(s.name,''),s.id),96),'','','',
 sha256(convert_to(jsonb_build_array(a.label,a.incarnation,s.name)::text,'UTF8'))
FROM sandbox_apps a JOIN sandbox_instances s ON s.id=a.sandbox_id AND s.workspace_incarnation=a.incarnation
WHERE a.tenant_id=$1 AND ` + ownedMachine + `
 AND $2 IN (` + linkedServices + `)
 AND NOT EXISTS (SELECT 1 FROM members m JOIN production p ON p.sandbox_id=m.id AND p.incarnation=m.incarnation
   WHERE m.origin=a.sandbox_id)
 AND NOT EXISTS (SELECT 1 FROM hosting_placements h JOIN hosting_environments e
   ON e.tenant_id=h.tenant_id AND e.project_id=h.project_id AND e.id=h.environment_id AND e.kind='production'
   WHERE h.tenant_id=$1 AND h.service_id=$2 AND h.project_id=$3)
ORDER BY s.id LIMIT 201`

// Only consider pools losing their last current production placement.
// A whole project deletion also unplaces its own databases.
const productionDatabasesSQL = productionPools + `, losing AS (
 SELECT m.origin FROM members m JOIN production p ON p.sandbox_id=m.id AND p.incarnation=m.incarnation
 GROUP BY m.origin HAVING bool_and(p.project_id=$2 AND ($3::text='' OR p.component_id=$3))
), linked AS (
 SELECT DISTINCT l.service_id FROM losing
 JOIN sandbox_apps a ON a.sandbox_id=losing.origin AND a.tenant_id=$1
 JOIN sandbox_instances s ON s.id=a.sandbox_id AND s.workspace_incarnation=a.incarnation
 CROSS JOIN LATERAL (` + linkedServices + `) l
 WHERE ` + ownedMachine + `
)
SELECT 'production_database',d.id,'',d.name,'','','',''::bytea
FROM linked l JOIN sandbox_app_services d ON d.id=l.service_id AND d.tenant_id=$1
JOIN hosting_placements h ON h.tenant_id=$1 AND h.service_id=d.id
JOIN hosting_environments e ON e.tenant_id=$1 AND e.project_id=h.project_id AND e.id=h.environment_id AND e.kind='production'
WHERE h.project_id<>$2 OR $3<>''
ORDER BY d.id LIMIT 201`
