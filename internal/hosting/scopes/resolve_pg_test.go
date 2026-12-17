package scopes

import (
	"context"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/producttest"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type resolveEnv struct {
	*fixture
	pf       *producttest.Fixture
	svc      *Service
	a, b     string
	ownerA   context.Context
	ownerB   context.Context
	bucket   string
	cell     string
	siteComp string
}

// Two instances of one organization, each with the same project slug, a
// placed app with a replica, a database, a site and a bucket.
func newResolveEnv(t *testing.T) *resolveEnv {
	pf := producttest.New(t)
	require.NoError(t, pf.Products.RegisterSites(pf.DB, pf.Instances, nil))
	e := &resolveEnv{fixture: &fixture{t: t, db: pf.DB}, pf: pf, a: pf.Instance, b: pf.Sibling,
		cell: "cell-1", bucket: uuid.NewString()}
	e.svc = New(pf.DB, pf.Instances, pf.Store)
	e.ownerA = retention.WithPolicy(pf.Owner, false)
	e.ownerB = retention.WithPolicy(pf.Login(t, e.b), false)
	for _, tenant := range []string{e.a, e.b} {
		x := tenant[:4]
		e.project(tenant, "p-"+x, "shop")
		e.env(tenant, "p-"+x, "prod-"+x, "production", "production")
		e.component(tenant, "p-"+x, "web-"+x, "app", "web")
		e.component(tenant, "p-"+x, "db-"+x, "postgres", "db")
		e.machine("o-"+x, tenant)
		e.machine("r-"+x, tenant)
		e.place(tenant, "p-"+x, "prod-"+x, "web-"+x, "app", "o-"+x)
		e.placeService(tenant, "p-"+x, "prod-"+x, "db-"+x, "postgres", "svc-"+x)
		e.app("o-"+x, tenant, "label-"+x)
		e.release("rel-"+x, "label-"+x)
		e.promote("label-"+x, "rel-"+x, "o-"+x, "r-"+x)
		e.placeProduct(tenant, "p-"+x, "prod-"+x, "site-"+x, "site", uuid.NewString(), "landing")
	}
	x := e.a[:4]
	e.placeProduct(e.a, "p-"+x, "prod-"+x, "bucket-"+x, "bucket", e.bucket, "files")
	e.exec(`INSERT INTO hosting_bucket_fences(tenant_id) VALUES($1)`, e.a)
	e.exec(`INSERT INTO hosting_buckets(tenant_id,project_id,environment_id,id,cell_id,created_by,created_at)
 VALUES($1,$2,$3,$4,$5,'user',(SELECT resource_created_at FROM hosting_product_placements WHERE resource_id=$4::uuid))`,
		e.a, "p-"+x, "prod-"+x, e.bucket, e.cell)
	return e
}

func (e *resolveEnv) resolve(ctx context.Context, ref ScopeRef) (Resolved, error) {
	return e.svc.Resolve(ctx, e.a, ref, Window{})
}

func TestResolveScopes(t *testing.T) {
	e := newResolveEnv(t)
	x := e.a[:4]

	// Project scope, by slug and by id.
	for _, p := range []string{"shop", "p-" + x} {
		got, err := e.resolve(e.ownerA, ScopeRef{Project: p})
		require.NoError(t, err)
		require.Equal(t, Echo{Level: "project", ProjectID: "p-" + x}, got.Scope)
		require.Equal(t, "/deployments/projects/shop", got.Path)
		require.True(t, got.Can.Read)
	}

	// Environment scope.
	env, err := e.resolve(e.ownerA, ScopeRef{Project: "shop", Environment: "production"})
	require.NoError(t, err)
	require.Equal(t, Echo{Level: "environment", ProjectID: "p-" + x, EnvironmentID: "prod-" + x}, env.Scope)
	require.Equal(t, "/deployments/projects/shop/production", env.Path)
	require.Len(t, env.Crumbs, 2)

	// Resource scope by component slug, component id and resource id.
	for _, id := range []string{"web", "web-" + x, "o-" + x} {
		got, err := e.resolve(e.ownerA, ScopeRef{Project: "shop", Environment: "production", Kind: "app", ID: id})
		require.NoError(t, err, id)
		require.Equal(t, Echo{Level: "resource", ProjectID: "p-" + x, EnvironmentID: "prod-" + x, Kind: "app", ResourceID: "o-" + x}, got.Scope)
		require.Equal(t, "/deployments/projects/shop/production/services/web", got.Path)
		var machines []string
		for _, m := range got.Members {
			require.Equal(t, "o-"+x, m.ResourceID)
			machines = append(machines, m.SandboxID)
		}
		require.ElementsMatch(t, []string{"o-" + x, "r-" + x}, machines, "the origin and its replica")
	}

	// A readable product kind and a readable bucket in the caller's cell.
	_, err = e.resolve(e.ownerA, ScopeRef{Project: "shop", Environment: "production", Kind: "site", ID: "landing"})
	require.NoError(t, err)
	got, err := e.resolve(WithBucketCell(e.ownerA, e.cell), ScopeRef{Project: "shop", Environment: "production", Kind: "bucket", ID: "files"})
	require.NoError(t, err)
	require.Equal(t, e.bucket, got.Resource.ID)
	kinds := map[string]bool{}
	got, err = e.resolve(WithBucketCell(e.ownerA, e.cell), ScopeRef{Project: "shop", Environment: "production"})
	require.NoError(t, err)
	for _, m := range got.Members {
		kinds[m.Kind] = true
	}
	require.Equal(t, map[string]bool{"app": true, "postgres": true, "site": true, "bucket": true}, kinds)
}

// Test 13: a foreign, a missing, a deleted and an unreadable-kind id get the
// same ErrNotFound. Bucket without storage.read, a kind without its read
// permission, an agent hop, an agent sandbox and an API key are refused.
func TestResolveUniformNotFound(t *testing.T) {
	e := newResolveEnv(t)
	xb := e.b[:4]
	env := func(kind, id string) ScopeRef {
		return ScopeRef{Project: "shop", Environment: "production", Kind: kind, ID: id}
	}
	// Deleted: a destroyed machine and a removed database.
	x := e.a[:4]
	e.machine("gone-"+x, e.a)
	e.component(e.a, "p-"+x, "gone-"+x, "sandbox", "gone")
	e.place(e.a, "p-"+x, "prod-"+x, "gone-"+x, "sandbox", "gone-"+x)
	e.exec(`UPDATE sandbox_instances SET destroyed_at=now() WHERE id=$1`, "gone-"+x)

	cases := map[string]struct {
		ctx context.Context
		ref ScopeRef
	}{
		"foreign project id":      {e.ownerA, ScopeRef{Project: "p-" + xb}},
		"foreign environment id":  {e.ownerA, ScopeRef{Project: "shop", Environment: "prod-" + xb}},
		"foreign machine":         {e.ownerA, env("app", "o-"+xb)},
		"foreign component id":    {e.ownerA, env("app", "web-"+xb)},
		"missing project":         {e.ownerA, ScopeRef{Project: "nope"}},
		"missing resource":        {e.ownerA, env("app", "nope")},
		"deleted machine":         {e.ownerA, env("sandbox", "gone")},
		"wrong kind":              {e.ownerA, env("worker", "web")},
		"unknown kind":            {e.ownerA, env("printer", "web")},
		"function without source": {e.ownerA, env("function", "anything")},
		"site without sites.read": {producttest.Restrict(t, e.ownerA, "owner", "sites.read"), env("site", "landing")},
		"bucket without cell":     {e.ownerA, env("bucket", "files")},
		"bucket without storage.read": {producttest.Restrict(t, WithBucketCell(e.ownerA, e.cell), "owner", "storage.read"),
			env("bucket", "files")},
		"bucket in another cell":      {WithBucketCell(e.ownerA, "cell-2"), env("bucket", "files")},
		"bucket under zero retention": {retention.WithPolicy(WithBucketCell(e.ownerA, e.cell), true), env("bucket", "files")},
		"agent hop":                   {contextkeys.WithAgentHop(e.ownerA, 1), ScopeRef{Project: "shop"}},
		"agent sandbox":               {sandbox.WithAgentSandbox(e.ownerA), ScopeRef{Project: "shop"}},
		"api key":                     {contextkeys.WithAPIKeyID(e.ownerA, "key"), ScopeRef{Project: "shop"}},
		"without sandboxes.read":      {producttest.Restrict(t, e.ownerA, "owner", "sandboxes.read"), ScopeRef{Project: "shop"}},
		"other tenant session":        {e.ownerB, ScopeRef{Project: "shop"}},
	}
	for name, c := range cases {
		_, err := e.resolve(c.ctx, c.ref)
		require.ErrorIs(t, err, ErrNotFound, name)
		require.Equal(t, ErrNotFound.Error(), err.Error(), name)
	}
	// Not in the scopes set at all.
	off := New(e.db, projects.Instances{e.b: {}}, e.pf.Store)
	_, err := off.Resolve(e.ownerA, e.a, ScopeRef{Project: "shop"}, Window{})
	require.ErrorIs(t, err, ErrNotFound)
}

// Test 14: tenant B's ids resolve to 404 for tenant A, and members never
// include another tenant's rows, even an interval row that names A's
// project and environment ids.
func TestResolveCrossTenant(t *testing.T) {
	e := newResolveEnv(t)
	x, xb := e.a[:4], e.b[:4]
	e.exec(`INSERT INTO hosting_placement_intervals(tenant_id,placement_id,project_id,environment_id,component_id,kind,
 resource_id,sandbox_id,incarnation,machine_tenant,restricted,valid_from,verified_through)
 VALUES($1,gen_random_uuid(),$2,$3,$4,'app','o-'||$5,'o-'||$5,'inc-1','backend',false,now()-interval '1 hour',now())`,
		e.b, "p-"+x, "prod-"+x, "web-"+x, xb)
	e.exec(`INSERT INTO hosting_app_target_intervals(tenant_id,origin_sandbox_id,origin_incarnation,release_id,position,
 sandbox_id,incarnation,machine_tenant,restricted,valid_from,verified_through)
 VALUES($1,$2,'inc-1','rel-x',1,'spy','inc-1','backend',false,now()-interval '1 hour',now())`, e.b, "o-"+x)
	got, err := e.svc.Resolve(e.ownerA, e.a, ScopeRef{Project: "shop"}, Window{From: time.Now().Add(-24 * time.Hour)})
	require.NoError(t, err)
	require.NotEmpty(t, got.Members)
	for _, m := range got.Members {
		require.NotContains(t, []string{"o-" + xb, "r-" + xb, "spy"}, m.SandboxID)
		require.NotContains(t, m.ResourceID, xb)
	}
	// Tenant B sees only its own project under the same slug.
	got, err = e.svc.Resolve(e.ownerB, e.b, ScopeRef{Project: "shop"}, Window{})
	require.NoError(t, err)
	require.Equal(t, "p-"+xb, got.Scope.ProjectID)
	for _, m := range got.Members {
		require.NotContains(t, []string{"o-" + x, "r-" + x}, m.SandboxID)
	}
	// A's session asking for B's tenant is refused.
	_, err = e.svc.Resolve(e.ownerA, e.b, ScopeRef{Project: "shop"}, Window{})
	require.ErrorIs(t, err, ErrNotFound)
}

// The reader rule: closed, open and live, open and no longer live; a marker
// that exists now restricts a member whose flag was never set.
func TestResolveReaderRule(t *testing.T) {
	e := newResolveEnv(t)
	x := e.a[:4]
	ref := ScopeRef{Project: "shop", Environment: "production", Kind: "app", ID: "web"}
	got, err := e.resolve(e.ownerA, ref)
	require.NoError(t, err)
	for _, m := range got.Members {
		require.WithinDuration(t, time.Now(), m.Until, 5*time.Second, "open and live runs to now")
		require.False(t, m.Restricted)
	}
	// Lose the close of the replica, then make it not live.
	e.exec(`ALTER TABLE sandbox_app_targets DISABLE TRIGGER hosting_intervals_target`)
	e.exec(`DELETE FROM sandbox_app_targets WHERE sandbox_id=$1`, "r-"+x)
	e.exec(`ALTER TABLE sandbox_app_targets ENABLE TRIGGER hosting_intervals_target`)
	var through time.Time
	require.NoError(t, e.db.Get(&through, `SELECT verified_through FROM hosting_app_target_intervals WHERE sandbox_id=$1`, "r-"+x))
	// A marker inserted with the trigger off restricts at read time.
	e.exec(`ALTER TABLE sandbox_app_private_machines DISABLE TRIGGER hosting_intervals_marker`)
	e.marker("o-"+x, e.a)
	e.exec(`ALTER TABLE sandbox_app_private_machines ENABLE TRIGGER hosting_intervals_marker`)
	got, err = e.resolve(e.ownerA, ref)
	require.NoError(t, err)
	require.Len(t, got.Members, 1, "a zero-length clipped replica is empty")
	require.True(t, got.Members[0].Restricted)
	// Advance verified_through and the clipped replica has a length again.
	e.exec(`UPDATE hosting_app_target_intervals SET valid_from=valid_from-interval '1 minute' WHERE sandbox_id=$1`, "r-"+x)
	got, err = e.resolve(e.ownerA, ref)
	require.NoError(t, err)
	require.Len(t, got.Members, 2)
	for _, m := range got.Members {
		if m.SandboxID == "r-"+x {
			require.WithinDuration(t, through, m.Until, time.Millisecond, "open but not live stops at verified_through")
		}
	}
}
