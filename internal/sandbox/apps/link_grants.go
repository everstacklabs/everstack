package apps

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/everstacklabs/everstack/internal/sandbox/servicelink"
	"github.com/jmoiron/sqlx"
)

var ErrLinkCapacity = errors.New("database link capacity reached, including standby replicas and pending deployments")

// Serialize reservations across gateway replicas and instances. Count the
// complete pool because a standby may become wanted during a deployment.
// Failed, unpublished and superseded releases release their slots by losing
// their pending/active pointers, without requiring a separate cleanup pass.
func reserveLinks(ctx context.Context, tx *sqlx.Tx, tenant string, count int) error {
	if tenant == "" || count <= 0 || count > maxInstanceLinks {
		return ErrLinkCapacity
	}
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('app-links-pool',0))`); err != nil {
		return err
	}
	// Coordinate with replicas still running the single-instance version.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('app-links/'||$1,0))`, tenant); err != nil {
		return err
	}
	// Read after acquiring the lock so the preceding reservation is visible.
	var total, instance int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(sum(jsonb_array_length(r.spec->'Machines')),0),
 COALESCE(sum(jsonb_array_length(r.spec->'Machines')) FILTER (WHERE a.tenant_id=$1),0)
 FROM sandbox_apps a JOIN sandbox_app_releases r ON r.app_label=a.label AND r.id IN (a.active_release,a.pending_release)
 WHERE r.spec->>'linked'='true'`, tenant).Scan(&total, &instance); err != nil {
		return err
	}
	if instance > maxInstanceLinks-count || total > maxLinks-count {
		return ErrLinkCapacity
	}
	return nil
}

// linkGrant is comparable. A change to either VM identity, the release,
// its environment or either database replaces the complete session.
type linkGrant struct {
	Tenant        string `db:"tenant_id"`
	Label         string `db:"app_label"`
	Version       string
	Release       string `db:"release_id"`
	Sandbox       string `db:"sandbox_id"`
	Incarnation   string
	Run           string `db:"workspace_run_id"`
	BackendTenant string `db:"backend_tenant"`
	OwnerRun      string `db:"owner_run_id"`
	Postgres      string
	Redis         string
}

func (g linkGrant) target() sandbox.ReleaseTarget {
	return sandbox.ReleaseTarget{SandboxID: g.Sandbox, TenantID: g.BackendTenant, OwnerRunID: g.OwnerRun, ReleaseID: g.Release}
}

func (g linkGrant) identity() servicelink.Identity {
	return servicelink.Identity{Tenant: g.Tenant, Label: g.Label, Version: g.Version, Release: g.Release, Sandbox: g.Sandbox, Incarnation: g.Incarnation, Run: g.Run, BackendTenant: g.BackendTenant, OwnerRun: g.OwnerRun}
}

func (g linkGrant) reference(kind string) appservices.Reference {
	ref := appservices.Reference{Tenant: g.Tenant, Label: g.Label, Version: g.Version, Kind: kind}
	switch kind {
	case appservices.Postgres:
		ref.ID = g.Postgres
	case appservices.Redis:
		ref.ID = g.Redis
	}
	return ref
}

// A pending release has no target rows yet. Only its exact primary may
// connect during the unexpired deployment lease. A recovering target also
// needs a matching lease until its exact run is recorded on promotion.
// Active grants do not depend on a worker keeping the original lease.
const eligibleLinks = `SELECT g.tenant_id,g.app_label,g.version,g.release_id,g.sandbox_id,g.incarnation,
 g.workspace_run_id,g.backend_tenant,g.owner_run_id,
 COALESCE(pg.service_id,'') AS postgres,COALESCE(rd.service_id,'') AS redis
 FROM sandbox_app_link_targets g
 JOIN sandbox_app_runtime_units u ON u.tenant_id=g.tenant_id AND u.app_label=g.app_label AND u.release_id=g.release_id
  AND u.sandbox_id=g.sandbox_id AND u.owner_run_id=g.owner_run_id AND u.workspace_run_id=g.workspace_run_id
  AND u.incarnation=g.incarnation AND u.backend_tenant=g.backend_tenant AND NOT u.cleanup
 JOIN sandbox_apps a ON a.label=g.app_label AND a.tenant_id=g.tenant_id
 JOIN sandbox_app_releases r ON r.id=g.release_id AND r.app_label=a.label AND r.spec->>'variable_version'=g.version AND r.spec->>'linked'='true'
 JOIN sandbox_instances origin ON origin.id=a.sandbox_id AND origin.workspace_incarnation=a.incarnation
  AND COALESCE(NULLIF(origin.instance_id,''),origin.tenant_id)=a.tenant_id
 JOIN sandbox_instances s ON s.id=g.sandbox_id AND s.workspace_incarnation=g.incarnation
  AND s.workspace_run_id=g.workspace_run_id AND s.tenant_id=g.backend_tenant AND s.config->>'owner_run_id'=g.owner_run_id
 LEFT JOIN sandbox_app_targets t ON t.sandbox_id=g.sandbox_id AND t.release_id=g.release_id AND t.incarnation=g.incarnation
 LEFT JOIN sandbox_app_environment_services pg ON pg.tenant_id=g.tenant_id AND pg.app_label=g.app_label AND pg.version=g.version AND pg.kind='postgres'
 LEFT JOIN sandbox_app_environment_services rd ON rd.tenant_id=g.tenant_id AND rd.app_label=g.app_label AND rd.version=g.version AND rd.kind='redis'
 WHERE g.tenant_id<>'' AND g.tenant_id=` + owner + ` AND ` + live + ` AND s.destroyed_at IS NULL
 AND origin.desired_state='running' AND origin.destroyed_at IS NULL
 AND COALESCE(origin.config->>'network_mode','') IN ('','allow','whitelist')
 AND (pg.service_id IS NOT NULL OR rd.service_id IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM sandbox_app_services d WHERE d.tenant_id=g.tenant_id
  AND d.id IN (pg.service_id,rd.service_id) AND (d.status<>'ready' OR d.purge_after IS NOT NULL))
 AND ((a.pending_release=g.release_id AND a.sandbox_id=g.sandbox_id AND a.incarnation=g.incarnation
        AND r.state IN ('queued','building') AND a.lease=g.lease AND a.lease_until>clock_timestamp())
   OR (a.active_release=g.release_id AND a.published AND r.state='live' AND t.wanted AND ` + eligibleTarget + `
       AND ((t.position=0 AND a.sandbox_id=s.id AND a.incarnation=g.incarnation) OR t.position>0)
       AND (t.run_id=g.workspace_run_id OR (t.run_id='' AND a.lease=g.lease AND a.lease_until>clock_timestamp()))))`

// Foreground checks always name exactly one instance, including in shared pools.
const authorizedLinks = eligibleLinks + ` AND g.tenant_id=$1`

func (s *Service) validGrant(ctx context.Context, g linkGrant) bool {
	if strings.HasPrefix(g.Label, workerPrefix) && !s.Projects.EnabledFor(g.Tenant) {
		return false
	}
	var current linkGrant
	return s.Databases.Active(ctx, g.Tenant) && s.DB.GetContext(ctx, &current, authorizedLinks+` AND g.release_id=$2 AND g.sandbox_id=$3`, g.Tenant, g.Release, g.Sandbox) == nil && current == g
}

// The HTTP probe may outlive a grant or a database connection. Recheck the
// exact primary, the running session and every linked workload immediately
// before changing the active release. Any failure rolls the promotion back.
func (s *Service) checkPromotionLink(parent context.Context, tx *sqlx.Tx, j job, run string) error {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	var g linkGrant
	const fresh = ` AND g.release_id=$2 AND g.sandbox_id=$3 AND g.lease=$4 AND g.workspace_run_id=$5
 AND g.session_id IS NOT NULL AND g.ready_until>clock_timestamp()`
	if !s.Databases.Active(ctx, j.Tenant) ||
		tx.GetContext(ctx, &g, authorizedLinks+fresh, j.Tenant, j.Key, j.ID, j.Lease, run) != nil ||
		g.Label != j.Label || g.Version != j.Config.VariableVersion {
		return appservices.ErrUnavailable
	}
	for _, kind := range []string{appservices.Postgres, appservices.Redis} {
		ref := g.reference(kind)
		if ref.ID != "" && s.Databases.Probe(ctx, tx, ref) != nil {
			return appservices.ErrUnavailable
		}
	}
	var current linkGrant
	if tx.GetContext(ctx, &current, authorizedLinks+fresh+" FOR SHARE OF g", j.Tenant, j.Key, j.ID, j.Lease, run) != nil || current != g {
		return appservices.ErrUnavailable
	}
	return nil
}

func stageGrant(ctx context.Context, tx *sqlx.Tx, j job, m machine, run string, t sandbox.ReleaseTarget) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO sandbox_app_link_targets
 (tenant_id,app_label,version,release_id,sandbox_id,incarnation,workspace_run_id,backend_tenant,owner_run_id,lease)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
 ON CONFLICT(release_id,sandbox_id) DO UPDATE SET
 incarnation=EXCLUDED.incarnation, workspace_run_id=EXCLUDED.workspace_run_id, backend_tenant=EXCLUDED.backend_tenant,
 owner_run_id=EXCLUDED.owner_run_id, lease=EXCLUDED.lease, ready_until=NULL, session_id=NULL`,
		j.Tenant, j.Label, j.Config.VariableVersion, j.Key, m.ID, m.Incarnation, run, t.TenantID, t.OwnerRunID, j.Lease)
	return err
}

func (s *Service) waitForLink(parent context.Context, j job, t sandbox.ReleaseTarget) error {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return appservices.ErrUnavailable
		case <-ticker.C:
			var ready bool
			err := s.DB.GetContext(ctx, &ready, `SELECT COALESCE(ready_until>clock_timestamp(),false)
 FROM sandbox_app_link_targets WHERE tenant_id=$1 AND release_id=$2 AND sandbox_id=$3 AND lease=$4 AND owner_run_id=$5`, j.Tenant, j.Key, t.SandboxID, j.Lease, t.OwnerRunID)
			if err != nil {
				return appservices.ErrUnavailable
			}
			if ready {
				return nil
			}
		}
	}
}
