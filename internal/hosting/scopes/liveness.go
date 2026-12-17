package scopes

// The liveness predicate decides whether a placement or app target row is
// still served. It is the one definition shared by the reconciler, the
// resolver, the migration backfill and the trigger closes (textual copies in
// hosting_placement_intervals_<ts>/up.sql: the backfill keyed on each row's
// own tenant, and hosting_interval_machine_live) and later the Phase 6
// credential reconciler. Keep all copies in step;
// TestLivenessMatchesBackfill compares them on one seeded database.
//
// It mirrors liveMembers in internal/hosting/usage/bindings.go without its
// Production-only join, and also covers database and product placements.
//
// Both fragments yield rows for every tenant. A caller always wraps one as
// "SELECT ... FROM (" + fragment + ") l WHERE l.tenant_id=$1 ...", so the
// tenant is the first filter of every query that uses it.

// liveMachine is true when the machine s still runs the given incarnation for
// the given effective owner and is neither destroyed nor terminated.
func liveMachine(s, incarnation, tenant string) string {
	return s + `.workspace_incarnation=` + incarnation +
		` AND COALESCE(NULLIF(` + s + `.instance_id,''),` + s + `.tenant_id)=` + tenant +
		` AND ` + s + `.destroyed_at IS NULL AND ` + s + `.tenant_id<>''` +
		` AND ` + s + `.desired_state IS DISTINCT FROM 'terminated' AND ` + s + `.lifecycle_state IS DISTINCT FROM 'terminated'`
}

// livePlacements: the placement row exists with the same identity and, for a
// machine, the machine is live for the placement's tenant. Database and
// product placements are live while their row exists.
var livePlacements = `SELECT h.tenant_id,h.placement_id,h.project_id,h.environment_id,h.component_id,h.kind,
 COALESCE(h.sandbox_id,h.service_id)::text AS resource_id,h.sandbox_id::text AS sandbox_id,h.incarnation,
 s.tenant_id::text AS machine_tenant
 FROM hosting_placements h
 LEFT JOIN sandbox_instances s ON s.id=h.sandbox_id
 WHERE h.sandbox_id IS NULL OR (` + liveMachine("s", "h.incarnation", "h.tenant_id") + `)
 UNION ALL
 SELECT p.tenant_id,p.placement_id,p.project_id,p.environment_id,p.component_id,p.kind,
 p.resource_id::text,NULL,NULL,NULL
 FROM hosting_product_placements p`

// liveTargets: the target row exists with the same identity, its release is
// the app's active release and live, and the target machine is live for the
// app's tenant. The origin is the app's own machine and incarnation.
var liveTargets = `SELECT a.tenant_id::text AS tenant_id,a.sandbox_id::text AS origin_sandbox_id,
 a.incarnation AS origin_incarnation,t.release_id,t.position,t.sandbox_id,t.incarnation,
 s.tenant_id::text AS machine_tenant
 FROM sandbox_app_targets t
 JOIN sandbox_app_releases r ON r.id=t.release_id AND r.state='live'
 JOIN sandbox_apps a ON a.label=r.app_label AND a.active_release=r.id
 JOIN sandbox_instances s ON s.id=t.sandbox_id AND ` + liveMachine("s", "t.incarnation", "a.tenant_id")

// placementIdentity matches an interval i to a live placement row l.
const placementIdentity = `l.tenant_id=i.tenant_id AND l.placement_id=i.placement_id AND l.project_id=i.project_id
 AND l.environment_id=i.environment_id AND l.component_id=i.component_id AND l.kind=i.kind
 AND l.resource_id=i.resource_id AND l.sandbox_id IS NOT DISTINCT FROM i.sandbox_id
 AND l.incarnation IS NOT DISTINCT FROM i.incarnation AND l.machine_tenant IS NOT DISTINCT FROM i.machine_tenant`

// targetIdentity matches a target interval i to a live target row l.
const targetIdentity = `l.tenant_id=i.tenant_id AND l.sandbox_id=i.sandbox_id AND l.release_id=i.release_id
 AND l.incarnation=i.incarnation AND l.position=i.position AND l.origin_sandbox_id=i.origin_sandbox_id
 AND l.origin_incarnation=i.origin_incarnation AND l.machine_tenant=i.machine_tenant`
