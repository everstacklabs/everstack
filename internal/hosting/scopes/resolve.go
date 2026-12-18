package scopes

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/lib/pq"
)

// ErrNotFound is the one answer for a foreign, missing, deleted or
// unreadable scope. Callers must not distinguish them.
var ErrNotFound = projects.ErrNotFound

// MaxMembers bounds one resolution. A larger scope sets Truncated.
const MaxMembers = 1000

var (
	machineKinds = []string{"app", "worker", "sandbox", "postgres", "redis"}
	productKinds = []string{"function", "site", "agent"}
)

// ScopeRef is the scope named by the browser: slugs or ids, resolved on the
// server within the caller's tenant. Project alone is a project scope,
// Project and Environment an environment scope, and all four a resource
// scope. ID names a component by id or slug, or the resource by its id.
type ScopeRef struct {
	Project, Environment, Kind, ID string
}

// Window bounds the members. A zero To means now.
type Window struct {
	From, To time.Time
}

// Member is one resource or replica machine that belonged to the scope for
// [From, Until]. SandboxID and MachineTenant are empty for non-machines.
// Restricted is true when the interval was flagged or a marker exists now.
//
// Environment is the environment of the placement the member came from.
// Open is true while the interval is open and its source row still matches
// the liveness predicate, so Until is now. Neither is sent to the browser.
type Member struct {
	Kind          string    `db:"kind"`
	ResourceID    string    `db:"resource_id"`
	Environment   string    `db:"environment_id"`
	SandboxID     string    `db:"sandbox_id"`
	MachineTenant string    `db:"machine_tenant"`
	Restricted    bool      `db:"restricted"`
	From          time.Time `db:"from_ts"`
	Until         time.Time `db:"until_ts"`
	Uncertain     bool      `db:"uncertain"`
	Open          bool      `db:"open"`
}

// Echo is the resolved scope, by id. Every scoped response repeats it and
// the console refuses to render on a mismatch.
type Echo struct {
	Level         string `json:"level"`
	ProjectID     string `json:"project_id"`
	EnvironmentID string `json:"environment_id,omitempty"`
	Kind          string `json:"kind,omitempty"`
	ResourceID    string `json:"resource_id,omitempty"`
}

type Named struct {
	ID   string `json:"id" db:"id"`
	Slug string `json:"slug" db:"slug"`
	Name string `json:"name" db:"name"`
	Kind string `json:"kind,omitempty" db:"kind"`
}

type Resource struct {
	Kind        string `json:"kind" db:"kind"`
	ID          string `json:"id" db:"resource_id"`
	ComponentID string `json:"component_id" db:"component_id"`
	Slug        string `json:"slug" db:"slug"`
	Name        string `json:"name" db:"name"`
}

type Crumb struct {
	Label string `json:"label"`
	Path  string `json:"path"`
}

type Can struct {
	Read       bool `json:"read"`
	Write      bool `json:"write"`
	Production bool `json:"production"`
	Delete     bool `json:"delete"`
}

// Resolved carries the scope it resolved. Members are for scoped readers
// in this process and are never sent to the browser as they are.
type Resolved struct {
	Scope       Echo      `json:"scope"`
	Project     Named     `json:"project"`
	Environment *Named    `json:"environment,omitempty"`
	Resource    *Resource `json:"resource,omitempty"`
	Crumbs      []Crumb   `json:"crumbs"`
	Path        string    `json:"path"`
	Can         Can       `json:"can"`
	Members     []Member  `json:"-"`
	Truncated   bool      `json:"-"`
}

type bucketCellKey struct{}

// WithBucketCell carries the private bucket cell from the bucket
// dashboard's own grant. It is server-supplied only, never a request value.
func WithBucketCell(ctx context.Context, cell string) context.Context {
	return context.WithValue(ctx, bucketCellKey{}, cell)
}

func bucketCell(ctx context.Context) string {
	cell, _ := ctx.Value(bucketCellKey{}).(string)
	return cell
}

// BucketCell is the cell WithBucketCell attached, or empty.
func BucketCell(ctx context.Context) string { return bucketCell(ctx) }

type bucketUnknownKey struct{}

// WithBucketUnknown records that the bucket dashboard's check could not be
// made. Scoped reads still treat buckets as not readable; Pinned and Recent
// must not tell a person their bucket is gone because of it.
func WithBucketUnknown(ctx context.Context) context.Context {
	return context.WithValue(ctx, bucketUnknownKey{}, true)
}

func bucketUnknown(ctx context.Context) bool {
	unknown, _ := ctx.Value(bucketUnknownKey{}).(bool)
	return unknown
}

// readable returns the kinds this caller may read in tenant, through
// master's existing checks: sandboxes.read for machines and databases, the
// store's product authorization for functions, sites and agents, and the
// bucket view (sandboxes.read, storage.read, no agent, no zero retention)
// for buckets. A failed check reads as "not readable", never as an error.
func (s *Service) readable(ctx context.Context, tenant string) ([]string, Can) {
	kinds, can, _ := s.readableAccess(ctx, tenant)
	return kinds, can
}

// readableAccess is readable plus the product grant it was decided from,
// for reads that list products themselves.
func (s *Service) readableAccess(ctx context.Context, tenant string) ([]string, Can, projects.ProductAccess) {
	kinds, can, grant, _ := s.accessKinds(ctx, tenant)
	return kinds, can, grant
}

// accessKinds is readableAccess plus the kinds whose check could not be
// made: they are not in kinds, but that is not a decision against them.
func (s *Service) accessKinds(ctx context.Context, tenant string) ([]string, Can, projects.ProductAccess, []string) {
	var grant projects.ProductAccess
	// projects.Access alone does not refuse agents. Scoped reads never
	// serve an agent hop, an agent sandbox or an API key.
	if !contextkeys.IsDashboardUser(ctx) || contextkeys.AgentHop(ctx) != 0 || sandbox.IsAgentSandbox(ctx) ||
		contextkeys.GetTenantID(ctx) != tenant {
		return nil, Can{}, grant, nil
	}
	access := projects.Access(ctx, tenant)
	can := Can{Read: access.Read, Write: access.Write, Production: access.Production, Delete: access.Delete}
	var kinds, unknown []string
	if !access.Read {
		return nil, can, grant, nil
	}
	kinds = append(kinds, machineKinds...)
	if s.store != nil && s.store.Products != nil {
		a, err := s.store.Products.Authorize(ctx, tenant)
		switch {
		case err == nil:
			grant = a
			for _, k := range productKinds {
				if a.Read(k) {
					kinds = append(kinds, k)
				}
			}
		case !errors.Is(err, projects.ErrForbidden) && !errors.Is(err, projects.ErrNotFound):
			unknown = append(unknown, productKinds...)
		}
	}
	if cell := bucketCell(ctx); cell != "" && s.store != nil && s.store.CheckBucketView(ctx, tenant, cell) == nil {
		kinds = append(kinds, "bucket")
	} else if bucketUnknown(ctx) {
		unknown = append(unknown, "bucket")
	}
	return kinds, can, grant, unknown
}

// Resolve turns a scope into its ids, names and members for one verified
// tenant. The tenant is the instance id from the verified session and is
// the first filter of every query. Slugs are resolved here, never trusted.
// Existence is decided on the live tables, never on the interval tables,
// which outlive their parents.
func (s *Service) Resolve(ctx context.Context, tenant string, ref ScopeRef, w Window) (Resolved, error) {
	if !s.EnabledFor(tenant) || s.store == nil {
		return Resolved{}, ErrNotFound
	}
	// Decide the caller's rights before any lookup, so a missing and an
	// unreadable id do the same work before the same answer.
	kinds, can := s.readable(ctx, tenant)
	resource := ref.Kind != "" || ref.ID != ""
	if !can.Read || ref.Project == "" || (resource && (ref.Environment == "" || ref.Kind == "" || ref.ID == "")) {
		return Resolved{}, ErrNotFound
	}
	tx, err := s.db.BeginTxx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return Resolved{}, err
	}
	defer tx.Rollback()

	var out Resolved
	err = tx.GetContext(ctx, &out.Project, `SELECT id,slug,name,'' AS kind FROM hosting_projects
 WHERE tenant_id=$1 AND (id=$2 OR slug=$2) ORDER BY (id=$2) DESC LIMIT 1`, tenant, ref.Project)
	if err != nil {
		return Resolved{}, notFound(err)
	}
	out.Scope = Echo{Level: "project", ProjectID: out.Project.ID}
	out.Path = "/deployments/projects/" + out.Project.Slug
	out.Crumbs = []Crumb{{Label: out.Project.Name, Path: out.Path}}

	if ref.Environment != "" {
		var env Named
		err = tx.GetContext(ctx, &env, `SELECT id,slug,name,kind FROM hosting_environments
 WHERE tenant_id=$1 AND project_id=$2 AND (id=$3 OR slug=$3) ORDER BY (id=$3) DESC LIMIT 1`,
			tenant, out.Project.ID, ref.Environment)
		if err != nil {
			return Resolved{}, notFound(err)
		}
		out.Environment = &env
		out.Scope.Level, out.Scope.EnvironmentID = "environment", env.ID
		out.Path += "/" + env.Slug
		out.Crumbs = append(out.Crumbs, Crumb{Label: env.Name, Path: out.Path})
	}

	if resource {
		// An unknown or unreadable kind is looked up anyway and then gets
		// the same answer as a missing id.
		var r Resource
		err = tx.GetContext(ctx, &r, `SELECT l.kind,l.resource_id,l.component_id,
 COALESCE(c.slug,pp.slug,'') AS slug,COALESCE(c.name,pp.name,'') AS name
 FROM (`+livePlacements+`) l
 LEFT JOIN hosting_components c ON c.tenant_id=l.tenant_id AND c.project_id=l.project_id AND c.id=l.component_id
 LEFT JOIN hosting_product_placements pp ON pp.tenant_id=l.tenant_id AND pp.placement_id=l.placement_id
 WHERE l.tenant_id=$1 AND l.project_id=$2 AND l.environment_id=$3 AND l.kind=$4
 AND (l.component_id=$5 OR l.resource_id=$5 OR COALESCE(c.slug,pp.slug)=$5)
 AND (l.kind<>'bucket' OR EXISTS (SELECT 1 FROM hosting_buckets b WHERE b.tenant_id=$1 AND b.project_id=l.project_id
  AND b.environment_id=l.environment_id AND b.id::text=l.resource_id AND b.cell_id=$6))
 ORDER BY (l.component_id=$5) DESC,(l.resource_id=$5) DESC LIMIT 1`,
			tenant, out.Project.ID, out.Environment.ID, ref.Kind, ref.ID, bucketCell(ctx))
		if err != nil || !slices.Contains(kinds, r.Kind) {
			return Resolved{}, notFound(err)
		}
		out.Resource = &r
		out.Scope.Level, out.Scope.Kind, out.Scope.ResourceID = "resource", r.Kind, r.ID
		out.Path += "/services/" + r.Slug
		out.Crumbs = append(out.Crumbs, Crumb{Label: r.Name, Path: out.Path})
	}

	env, kind, id := "", "", ""
	if out.Environment != nil {
		env = out.Environment.ID
	}
	if out.Resource != nil {
		kind, id = out.Resource.Kind, out.Resource.ID
	}
	var to any
	if !w.To.IsZero() {
		to = w.To
	}
	err = tx.SelectContext(ctx, &out.Members, membersSQL, tenant, out.Project.ID, env, kind, id,
		pq.Array(kinds), w.From, to, bucketCell(ctx), MaxMembers+1)
	if err != nil {
		return Resolved{}, err
	}
	if len(out.Members) > MaxMembers {
		out.Members, out.Truncated = out.Members[:MaxMembers], true
	}
	out.Can = can
	return out, tx.Commit()
}

func notFound(err error) error {
	if err == nil || errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// membersSQL applies the reader rule to every interval of the scope:
//   - closed: [valid_from, valid_until], zero length is empty;
//   - open and still live: [valid_from, now], or [valid_from, $8] when the
//     read names its end, so a bounded read sees the same Until on every
//     call even if the interval closes after that end;
//   - open and no longer live: [valid_from, verified_through].
//
// An app or worker also contributes each replica target of its origin,
// clipped to the origin's own interval. Members are clipped to the window
// and filtered to the kinds the caller may read; a bucket must also sit in
// the caller's private cell.
//
// $1 tenant, $2 project or ” for every project of the tenant (instance
// reads only), $3 environment or ”, $4 kind or ”, $5 resource id or ”,
// $6 readable kinds, $7 from, $8 to or NULL for now, $9 bucket cell,
// $10 limit.
var membersSQL = `WITH lp AS (
 SELECT * FROM (` + livePlacements + `) l WHERE l.tenant_id=$1 AND ($2='' OR l.project_id=$2)
), p AS (
 SELECT i.kind,i.resource_id,i.environment_id,i.sandbox_id,i.incarnation,i.machine_tenant,i.restricted,i.uncertain,i.valid_from,
  i.valid_until IS NULL AND EXISTS (SELECT 1 FROM lp l WHERE ` + placementIdentity + `) AS live,
  CASE WHEN i.valid_until IS NOT NULL THEN i.valid_until
   WHEN EXISTS (SELECT 1 FROM lp l WHERE ` + placementIdentity + `) THEN COALESCE($8::timestamptz,now())
   ELSE i.verified_through END AS until_ts
 FROM hosting_placement_intervals i
 WHERE i.tenant_id=$1 AND ($2='' OR i.project_id=$2) AND ($3='' OR i.environment_id=$3)
  AND ($4='' OR (i.kind=$4 AND i.resource_id=$5))
  AND i.kind=ANY($6::text[]) AND i.valid_from<=COALESCE($8::timestamptz,now())
  AND (i.kind<>'bucket' OR EXISTS (SELECT 1 FROM hosting_buckets b WHERE b.tenant_id=$1
   AND b.id::text=i.resource_id AND b.cell_id=$9))
), tg AS (
 SELECT i.origin_sandbox_id,i.origin_incarnation,i.sandbox_id,i.incarnation,i.machine_tenant,i.restricted,
  i.uncertain,i.valid_from,
  i.valid_until IS NULL AND EXISTS (SELECT 1 FROM (` + liveTargets + `) l WHERE l.tenant_id=$1 AND ` + targetIdentity + `) AS live,
  CASE WHEN i.valid_until IS NOT NULL THEN i.valid_until
   WHEN EXISTS (SELECT 1 FROM (` + liveTargets + `) l WHERE l.tenant_id=$1 AND ` + targetIdentity + `) THEN COALESCE($8::timestamptz,now())
   ELSE i.verified_through END AS until_ts
 FROM hosting_app_target_intervals i
 WHERE i.tenant_id=$1 AND i.origin_sandbox_id IN (SELECT sandbox_id FROM p WHERE kind IN ('app','worker'))
), m AS (
 SELECT kind,resource_id,environment_id,sandbox_id,incarnation,machine_tenant,restricted,uncertain,live,valid_from AS from_ts,until_ts FROM p
 UNION ALL
 SELECT p.kind,p.resource_id,p.environment_id,t.sandbox_id,t.incarnation,t.machine_tenant,t.restricted,t.uncertain OR p.uncertain,
  t.live AND p.live,GREATEST(t.valid_from,p.valid_from),LEAST(t.until_ts,p.until_ts)
 FROM p JOIN tg t ON t.origin_sandbox_id=p.sandbox_id AND t.origin_incarnation=p.incarnation AND t.sandbox_id<>p.sandbox_id
 WHERE p.kind IN ('app','worker')
)
SELECT kind,resource_id,environment_id,COALESCE(sandbox_id,'') AS sandbox_id,COALESCE(machine_tenant,'') AS machine_tenant,
 restricted OR (sandbox_id IS NOT NULL AND EXISTS (SELECT 1 FROM sandbox_app_private_machines x
  WHERE x.sandbox_id=m.sandbox_id AND x.incarnation=m.incarnation)) AS restricted,
 GREATEST(from_ts,$7::timestamptz) AS from_ts,LEAST(until_ts,COALESCE($8::timestamptz,now())) AS until_ts,uncertain,
 live AS open
FROM m
WHERE LEAST(until_ts,COALESCE($8::timestamptz,now()))>GREATEST(from_ts,$7::timestamptz)
ORDER BY 7,4,2 LIMIT $10`
