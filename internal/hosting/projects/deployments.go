package projects

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/lib/pq"
)

// thingLimit bounds each part of one Deployments read. A larger instance
// sets Truncated, and the console says so instead of guessing.
const thingLimit = 500

// Thing is one readable thing on the Deployments entry, placed in any
// environment of any project or in none. It carries labels and the facts
// the card rules read, never specs, credentials, variables or addresses.
type Thing struct {
	Kind            string `db:"kind"`
	ID              string `db:"id"`
	Name            string `db:"name"`
	ProjectID       string `db:"project_id"`
	ProjectSlug     string `db:"project_slug"`
	ProjectName     string `db:"project_name"`
	EnvironmentID   string `db:"environment_id"`
	EnvironmentKind string `db:"environment_kind"`
	EnvironmentName string `db:"environment_name"`
	ComponentID     string `db:"component_id"`
	PlacementID     string `db:"placement_id"`
	Status          string `db:"status"`
	Image           string `db:"image"`
	// Framework is the sandbox's framework label (next, vite), shown as a logo.
	Framework  string     `db:"framework"`
	CreatedAt  time.Time  `db:"created_at"`
	LastUsedAt *time.Time `db:"last_used_at"`
	// Apps and workers only: the release serving now and the newest one.
	Label          string     `db:"label"`
	ServingRelease string     `db:"serving_release"`
	ServingSince   *time.Time `db:"serving_since"`
	LatestRelease  string     `db:"latest_release"`
	LatestState    string     `db:"latest_state"`
	LatestAt       *time.Time `db:"latest_at"`
	LatestActor    string     `db:"latest_actor"`
	Preview        bool       `db:"preview"`
	// Icon is true when the serving release stored the app's own icon.
	Icon bool `db:"icon"`
	// Copies is how many machines the serving release asks to serve it.
	Copies int `db:"copies"`
	// Buckets only, from the bucket's own counters.
	Bytes   int64 `db:"bytes"`
	Objects int64 `db:"objects"`
	// Sites only, from the site source's projection.
	Site *SiteProduct `db:"-"`
	Raw  []byte       `db:"summary"`
}

type Things struct {
	Projects  int
	Items     []Thing
	Truncated bool
}

// ThingFacts says how much a Deployments read needs about each machine.
type ThingFacts int

const (
	// FactsCards is everything a card shows: releases, pictures, copies.
	FactsCards ThingFacts = iota
	// FactsRules is what R1 reads: the serving and newest release only.
	FactsRules
	// FactsCount is kinds only, for counts: no release is read at all.
	FactsCount
)

// releaseFacts are the app and release columns for a machine row s with its
// app a. Release state is not secret; release detail and spec are not read.
const releaseFacts = `COALESCE(a.label,'') AS label,
 COALESCE(live.id,'') AS serving_release, COALESCE(live.live_at,live.finished_at,live.created_at) AS serving_since,
 COALESCE(latest.id,'') AS latest_release, COALESCE(latest.state,'') AS latest_state,
 COALESCE(latest.finished_at,latest.created_at) AS latest_at, COALESCE(latest.created_by,'') AS latest_actor`

const pictureFacts = `
 EXISTS (SELECT 1 FROM sandbox_app_previews v WHERE v.tenant_id=a.tenant_id AND v.sandbox_id=s.id
  AND v.incarnation=s.workspace_incarnation AND v.release_id=live.id AND v.screenshot IS NOT NULL) AS preview,
 EXISTS (SELECT 1 FROM sandbox_app_previews v WHERE v.tenant_id=a.tenant_id AND v.sandbox_id=s.id
  AND v.incarnation=s.workspace_incarnation AND v.release_id=live.id AND v.icon IS NOT NULL) AS icon,
 (SELECT count(*)::int FROM sandbox_app_targets t WHERE t.release_id=live.id AND t.wanted) AS copies`

const noPictureFacts = `false AS preview, false AS icon, 0 AS copies`

const noReleaseFacts = `COALESCE(a.label,'') AS label, '' AS serving_release, NULL::timestamptz AS serving_since,
 '' AS latest_release, '' AS latest_state, NULL::timestamptz AS latest_at, '' AS latest_actor`

// appJoin is enough for the machine's kind.
const appJoin = `
 LEFT JOIN sandbox_apps a ON ` + originApp

// releaseJoins mirror environment.sql: publication decides which release
// serves, never whether the app exists.
const releaseJoins = `
 LEFT JOIN sandbox_app_releases live ON live.app_label=a.label AND live.id=COALESCE(a.active_release,a.port_release)
  AND live.state='live' AND a.published AND s.desired_state='running'
 LEFT JOIN LATERAL (
  SELECT r.id,r.state,r.created_at,r.finished_at,r.created_by FROM sandbox_app_releases r
  WHERE r.app_label=a.label ORDER BY r.created_at DESC,r.id DESC LIMIT 1
 ) latest ON true`

// machineParts gives the fact columns and joins for one ThingFacts level.
func machineParts(f ThingFacts) (facts, joins string) {
	switch f {
	case FactsCount:
		return noReleaseFacts + ",\n " + noPictureFacts, appJoin
	case FactsRules:
		return releaseFacts + ",\n " + noPictureFacts, appJoin + releaseJoins
	default:
		return releaseFacts + "," + pictureFacts, appJoin + releaseJoins
	}
}

func placedMachinesSQL(f ThingFacts) string {
	machineFacts, machineJoins := machineParts(f)
	return `SELECT ` + machineKind + ` AS kind, s.id, c.name,
 p.id AS project_id, p.slug AS project_slug, p.name AS project_name, e.id AS environment_id, e.kind AS environment_kind, e.name AS environment_name,
 c.id AS component_id, h.placement_id::text AS placement_id, left(s.lifecycle_state,32) AS status,
 left(COALESCE(s.image,''),128) AS image, left(COALESCE(s.labels->>'framework',''),40) AS framework, s.created_at, s.last_used_at, ` + machineFacts + `,
 0::bigint AS bytes, 0::bigint AS objects, NULL::bytea AS summary
 FROM hosting_placements h
 JOIN hosting_projects p ON p.tenant_id=h.tenant_id AND p.id=h.project_id
 JOIN hosting_environments e ON e.tenant_id=h.tenant_id AND e.project_id=h.project_id AND e.id=h.environment_id
 JOIN hosting_components c ON c.tenant_id=h.tenant_id AND c.project_id=h.project_id AND c.id=h.component_id
 JOIN sandbox_instances s ON s.id=h.sandbox_id AND s.workspace_incarnation=h.incarnation AND ` + ownedMachine +
		machineJoins + `
 WHERE h.tenant_id=$1 AND h.sandbox_id IS NOT NULL`
}

const placedServicesSQL = `SELECT d.kind, d.id, c.name,
 p.id AS project_id, p.slug AS project_slug, p.name AS project_name, e.id AS environment_id, e.kind AS environment_kind, e.name AS environment_name,
 c.id AS component_id, h.placement_id::text AS placement_id, left(d.status,32) AS status, '' AS image, '' AS framework,
 d.created_at, NULL::timestamptz AS last_used_at, '' AS label, '' AS serving_release, NULL::timestamptz AS serving_since,
 '' AS latest_release, '' AS latest_state, NULL::timestamptz AS latest_at, '' AS latest_actor, false AS preview,
 false AS icon, 0 AS copies, 0::bigint AS bytes, 0::bigint AS objects, NULL::bytea AS summary
 FROM hosting_placements h
 JOIN hosting_projects p ON p.tenant_id=h.tenant_id AND p.id=h.project_id
 JOIN hosting_environments e ON e.tenant_id=h.tenant_id AND e.project_id=h.project_id AND e.id=h.environment_id
 JOIN hosting_components c ON c.tenant_id=h.tenant_id AND c.project_id=h.project_id AND c.id=h.component_id
 JOIN sandbox_app_services d ON d.tenant_id=h.tenant_id AND d.id=h.service_id AND d.kind=h.kind AND d.purge_after IS NULL
 WHERE h.tenant_id=$1 AND h.service_id IS NOT NULL`

// The same machine set as the unplaced inventory: owned, not a replica,
// not placed at its current incarnation.
func loneMachinesSQL(f ThingFacts) string {
	machineFacts, machineJoins := machineParts(f)
	return `SELECT ` + machineKind + ` AS kind, s.id, left(s.name,96) AS name,
 '' AS project_id, '' AS project_slug, '' AS project_name, '' AS environment_id, '' AS environment_kind, '' AS environment_name,
 '' AS component_id, '' AS placement_id, left(s.lifecycle_state,32) AS status,
 left(COALESCE(s.image,''),128) AS image, left(COALESCE(s.labels->>'framework',''),40) AS framework, s.created_at, s.last_used_at, ` + machineFacts + `,
 0::bigint AS bytes, 0::bigint AS objects, NULL::bytea AS summary
 FROM sandbox_instances s` + machineJoins + `
 WHERE ` + ownedMachine + ` AND NOT (` + replica + `)
  AND NOT EXISTS (SELECT 1 FROM hosting_placements h WHERE h.tenant_id=$1
   AND h.sandbox_id=s.id AND h.incarnation=s.workspace_incarnation)`
}

const loneServicesSQL = `SELECT d.kind, d.id, d.name,
 '' AS project_id, '' AS project_slug, '' AS project_name, '' AS environment_id, '' AS environment_kind, '' AS environment_name,
 '' AS component_id, '' AS placement_id, left(d.status,32) AS status, '' AS image, '' AS framework,
 d.created_at, NULL::timestamptz AS last_used_at, '' AS label, '' AS serving_release, NULL::timestamptz AS serving_since,
 '' AS latest_release, '' AS latest_state, NULL::timestamptz AS latest_at, '' AS latest_actor, false AS preview,
 false AS icon, 0 AS copies, 0::bigint AS bytes, 0::bigint AS objects, NULL::bytea AS summary
 FROM sandbox_app_services d
 WHERE d.tenant_id=$1 AND d.purge_after IS NULL
  AND NOT EXISTS (SELECT 1 FROM hosting_placements h WHERE h.tenant_id=$1 AND h.service_id=d.id)`

// Buckets are never unplaced. $3 is the server-supplied private cell.
const bucketsSQL = `SELECT 'bucket' AS kind, b.id::text AS id, pp.name,
 p.id AS project_id, p.slug AS project_slug, p.name AS project_name, e.id AS environment_id, e.kind AS environment_kind, e.name AS environment_name,
 pp.component_id, pp.placement_id::text AS placement_id, '' AS status, '' AS image, '' AS framework,
 b.created_at, NULL::timestamptz AS last_used_at, '' AS label, '' AS serving_release, NULL::timestamptz AS serving_since,
 '' AS latest_release, '' AS latest_state, NULL::timestamptz AS latest_at, '' AS latest_actor, false AS preview,
 false AS icon, 0 AS copies, b.bytes, b.objects, NULL::bytea AS summary
 FROM hosting_product_placements pp
 JOIN hosting_projects p ON p.tenant_id=pp.tenant_id AND p.id=pp.project_id
 JOIN hosting_environments e ON e.tenant_id=pp.tenant_id AND e.project_id=pp.project_id AND e.id=pp.environment_id
 JOIN hosting_buckets b ON b.tenant_id=pp.tenant_id AND b.project_id=pp.project_id AND b.environment_id=pp.environment_id
  AND b.id=pp.resource_id AND b.created_at=pp.resource_created_at AND b.cell_id=$3
 WHERE pp.tenant_id=$1 AND pp.kind='bucket'`

// DeploymentThings lists every thing the caller may read in tenant. Kinds
// follow master's checks: machines and databases need sandboxes.read (the
// caller checks it), native products need a's grant for their kind, and
// buckets need the dashboard's private cell (empty: none). Agents stay in
// the Agents product and are not listed.
func (s *Store) DeploymentThings(ctx context.Context, tenant, cell string, a ProductAccess) (Things, error) {
	return s.DeploymentThingsFor(ctx, tenant, cell, a, FactsCards)
}

// DeploymentThingsFor is DeploymentThings reading only the machine facts f
// needs. The rows, their kinds and every check are the same at each level.
func (s *Store) DeploymentThingsFor(ctx context.Context, tenant, cell string, a ProductAccess, f ThingFacts) (Things, error) {
	return s.deploymentThings(ctx, tenant, cell, a, f, "", nil)
}

// ThingKey is the column DeploymentThingsBy narrows on.
type ThingKey string

const (
	ThingID      ThingKey = "id"
	ThingProject ThingKey = "project_id"
)

// DeploymentThingsBy is DeploymentThingsFor for named things, or the things
// of named projects, instead of the whole instance: the same rows under the
// same checks, filtered before the limit. A missing, foreign and unreadable
// id are alike simply absent.
func (s *Store) DeploymentThingsBy(ctx context.Context, tenant, cell string, a ProductAccess, f ThingFacts, key ThingKey, values []string) (Things, error) {
	if key != ThingID && key != ThingProject {
		return Things{}, ErrInvalid
	}
	return s.deploymentThings(ctx, tenant, cell, a, f, key, values)
}

func (s *Store) deploymentThings(ctx context.Context, tenant, cell string, a ProductAccess, f ThingFacts, key ThingKey, values []string) (Things, error) {
	if s.For(tenant) == nil {
		return Things{}, ErrNotFound
	}
	if !validID(tenant) {
		return Things{}, ErrInvalid
	}
	if cell != "" {
		if err := s.checkBucketView(ctx, tenant, cell); err != nil {
			cell = ""
		}
	}
	if a.Any() && (s.Products == nil || a.products != s.Products || a.instance != tenant) {
		a = ProductAccess{}
	}
	tx, err := s.DB.BeginTxx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return Things{}, err
	}
	defer tx.Rollback()
	var out Things
	if err := tx.GetContext(ctx, &out.Projects, `SELECT count(*) FROM hosting_projects WHERE tenant_id=$1`, tenant); err != nil {
		return Things{}, err
	}
	// $1 is the tenant and $2 the limit in every part. With a key the part
	// is filtered from outside, so its own rules stay as they are.
	part := func(query, order string, args ...any) ([]Thing, error) {
		args = append([]any{tenant, thingLimit + 1}, args...)
		if key != "" {
			args = append(args, pq.Array(values))
			query = fmt.Sprintf("SELECT * FROM (%s) thing WHERE thing.%s=ANY($%d::text[])", query, key, len(args))
			order = "project_slug,id"
		}
		var rows []Thing
		if err := tx.SelectContext(ctx, &rows, query+"\n ORDER BY "+order+" LIMIT $2", args...); err != nil {
			return nil, err
		}
		if len(rows) > thingLimit {
			rows, out.Truncated = rows[:thingLimit], true
		}
		return rows, nil
	}
	for _, q := range []struct{ query, order string }{
		{placedMachinesSQL(f), "p.slug,c.slug,s.id"},
		{placedServicesSQL, "p.slug,c.slug,d.id"},
		{loneMachinesSQL(f), "s.created_at DESC,s.id"},
		{loneServicesSQL, "d.created_at DESC,d.id"},
	} {
		rows, err := part(q.query, q.order)
		if err != nil {
			return Things{}, err
		}
		out.Items = append(out.Items, rows...)
	}
	if cell != "" {
		rows, err := part(bucketsSQL, "p.slug,pp.slug", cell)
		if err != nil {
			return Things{}, err
		}
		out.Items = append(out.Items, rows...)
	}
	for _, src := range a.sources {
		if src.kind == "agent" {
			continue
		}
		// kind is one of the fixed productKinds, never request data.
		q := `SELECT * FROM (SELECT '` + src.kind + `' AS kind, r.id::text AS id, COALESCE(pp.name,r.name) AS name,
 COALESCE(p.id,'') AS project_id, COALESCE(p.slug,'') AS project_slug, COALESCE(p.name,'') AS project_name,
 COALESCE(e.id,'') AS environment_id, COALESCE(e.kind,'') AS environment_kind, COALESCE(e.name,'') AS environment_name,
 COALESCE(pp.component_id,'') AS component_id, COALESCE(pp.placement_id::text,'') AS placement_id,
 left(r.status,32) AS status, '' AS image, '' AS framework, r.created_at, NULL::timestamptz AS last_used_at,
 '' AS label, '' AS serving_release, NULL::timestamptz AS serving_since, '' AS latest_release, '' AS latest_state,
 NULL::timestamptz AS latest_at, '' AS latest_actor, false AS preview, false AS icon, 0 AS copies,
 0::bigint AS bytes, 0::bigint AS objects, convert_to(r.summary::text,'UTF8') AS summary
 FROM (` + src.rows + `) r
 LEFT JOIN hosting_product_placements pp ON pp.tenant_id=$1 AND pp.kind='` + src.kind + `'
  AND pp.resource_id=r.id AND pp.resource_created_at=r.created_at
 LEFT JOIN hosting_projects p ON p.tenant_id=pp.tenant_id AND p.id=pp.project_id
 LEFT JOIN hosting_environments e ON e.tenant_id=pp.tenant_id AND e.project_id=pp.project_id AND e.id=pp.environment_id
 WHERE NOT EXISTS (SELECT 1 FROM hosting_product_placements o WHERE o.tenant_id=$1 AND o.kind='` + src.kind + `'
  AND o.resource_id=r.id AND o.resource_created_at<>r.created_at)) x`
		rows, err := part(q, "project_slug,name,id")
		if err != nil {
			return Things{}, err
		}
		for i := range rows {
			if src.kind == "site" && rows[i].Raw != nil {
				if v, err := src.decode(rows[i].Raw); err == nil {
					if site, ok := v.(SiteProduct); ok {
						site.URL = ""
						rows[i].Site = &site
					}
				}
			}
			rows[i].Raw = nil
		}
		out.Items = append(out.Items, rows...)
	}
	for i := range out.Items {
		t := &out.Items[i]
		if !validName(t.Name) || strings.ContainsAny(t.Name, ":/@") {
			t.Name = t.ID
		}
		t.Raw = nil
	}
	return out, tx.Commit()
}

// DeploymentEvent is one hosting_activity row since a time, across every
// project of the tenant, under the same visibility rules as the
// environment's recent activity: variable names only with
// sandboxes.write, nothing under zero retention, product kinds only for
// readable sources, buckets only in the caller's cell.
type DeploymentEvent struct {
	Activity
	ProjectID     string `json:"project_id" db:"project_id"`
	EnvironmentID string `json:"environment_id" db:"environment_id"`
}

const eventLimit = 200

func (s *Store) DeploymentEvents(ctx context.Context, tenant string, since time.Time, cell string, a ProductAccess) ([]DeploymentEvent, error) {
	if s.For(tenant) == nil {
		return nil, ErrNotFound
	}
	d, ok := entryaccess.RequestDecision(ctx)
	if ok && contextkeys.IsDashboardUser(ctx) {
		d, ok = d.AwaitVerified(ctx, tenant)
	} else {
		ok = false
	}
	if !ok || !d.Perms.Has("sandboxes.read") {
		return nil, ErrForbidden
	}
	if retention.Enabled(contextkeys.WithTenantID(ctx, tenant)) {
		return nil, nil
	}
	if cell != "" && s.checkBucketView(ctx, tenant, cell) != nil {
		cell = ""
	}
	view := productView{cell: cell}
	if a.Any() && s.Products != nil && a.products == s.Products && a.instance == tenant {
		view.sources = a.sources
	}
	kinds := `x.resource_kind IN ('app','worker','sandbox','postgres','redis')`
	args := []any{tenant, since, d.Perms.Has("sandboxes.write"), eventLimit}
	kinds += view.activity(&args)
	var rows []struct {
		activityRow
		ProjectID     string `db:"project_id"`
		EnvironmentID string `db:"environment_id"`
	}
	err := s.DB.SelectContext(ctx, &rows, `SELECT x.id::text,x.occurred_at,x.actor_id,x.action,x.component_id,
 x.component_name,x.resource_kind,x.project_id,x.environment_id,COALESCE(s.id,'') AS sandbox_id,COALESCE(d.id,'') AS service_id,
 COALESCE(r.id,'') AS release_id,COALESCE(x.variable_name,'') AS variable_name
 FROM hosting_activity x
 LEFT JOIN hosting_placements h ON h.tenant_id=$1 AND h.project_id=x.project_id AND h.environment_id=x.environment_id
   AND h.placement_id=x.placement_id AND h.component_id=x.component_id
 LEFT JOIN sandbox_instances s ON s.id=h.sandbox_id AND s.workspace_incarnation=h.incarnation AND `+ownedMachine+`
 LEFT JOIN sandbox_apps a ON `+originApp+`
 LEFT JOIN sandbox_app_releases r ON r.app_label=a.label AND r.id=x.release_id
 LEFT JOIN sandbox_app_services d ON d.tenant_id=$1 AND d.id=x.service_id
   AND (h.service_id=d.id OR a.label IS NOT NULL)
 WHERE x.tenant_id=$1 AND x.occurred_at>$2
   AND ($3 OR x.action<>'variable_changed')
   AND (`+kinds+`)
   AND NOT EXISTS (SELECT 1 FROM sandbox_instances current_machine
    WHERE current_machine.id=x.sandbox_id AND COALESCE(NULLIF(current_machine.instance_id,''),current_machine.tenant_id)=$1
    AND current_machine.workspace_incarnation IS DISTINCT FROM x.incarnation)
   AND (h.placement_id IS NULL OR (x.occurred_at>=h.placed_at AND (h.service_id IS NOT NULL OR s.id IS NOT NULL)))
 ORDER BY x.occurred_at DESC,x.id DESC LIMIT $4`, args...)
	if err != nil {
		return nil, err
	}
	plain := make([]activityRow, len(rows))
	for i, r := range rows {
		plain[i] = r.activityRow
	}
	names, stop := context.WithTimeout(ctx, 500*time.Millisecond)
	defer stop()
	named := s.nameActorsN(names, d.OrgID, plain, len(plain))
	out := make([]DeploymentEvent, len(named))
	for i := range named {
		out[i] = DeploymentEvent{Activity: named[i], ProjectID: rows[i].ProjectID, EnvironmentID: rows[i].EnvironmentID}
	}
	return out, nil
}

// ActorNames names platform users of the caller's organization, for
// release authors. Unknown ids are left out.
func (s *Store) ActorNames(ctx context.Context, tenant string, ids []string) map[string]string {
	if s.For(tenant) == nil {
		return nil
	}
	d, ok := entryaccess.RequestDecision(ctx)
	if !ok || len(ids) == 0 {
		return nil
	}
	ctx, stop := context.WithTimeout(ctx, 500*time.Millisecond)
	defer stop()
	return s.actorNamesN(ctx, d.OrgID, ids, len(ids))
}
