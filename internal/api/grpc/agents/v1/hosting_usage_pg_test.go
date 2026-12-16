package v1

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	"github.com/everstacklabs/everstack/internal/hosting/pricing"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/usage"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

const (
	usageOrg = "aaaaaaaa-0000-4000-8000-000000000000"
	usageOne = "aaaaaaaa-0000-4000-8000-000000000001"
	usageTwo = "aaaaaaaa-0000-4000-8000-000000000002"
)

type usageHTTPFixture struct {
	http.Handler
	server     *Server
	db         *sqlx.DB
	own, other projects.Project
}

func newUsageHTTP(t *testing.T) usageHTTPFixture {
	t.Helper()
	db := migratedpg.New(t, "usage_http")
	db.SetMaxOpenConns(1)
	store := &projects.Store{DB: db, Instances: projects.Instances{usageOne: {}, usageTwo: {}}}
	app := &apps.Service{DB: db, Projects: store, AllowVariables: func(ctx context.Context, id string) bool {
		return projects.Access(ctx, id).Production
	}}
	server := &Server{sandboxApps: app, HostingPrices: pricing.NewCache(db)}
	require.NoError(t, server.HostingPrices.Reload(t.Context()))
	server.SetHostingUsage(usage.New(db, store.Instances, server.HostingPrices, app.CanAccessMachine), nil)
	create := func(tenant string) projects.Project {
		p, err := store.Create(t.Context(), tenant, "actor", "same-slug", "Example")
		require.NoError(t, err)
		return p
	}
	return usageHTTPFixture{usageRouter(t, server), server, db, create(usageOne), create(usageTwo)}
}

// Use the migrated gateway schema and real authorization callback. Both
// instances intentionally share their organization, slug and raw meter alias.
func (f usageHTTPFixture) seed(t *testing.T, tenant string, p projects.Project, prefix string, count int) {
	t.Helper()
	exec := func(query string, args ...any) {
		_, err := f.db.ExecContext(t.Context(), query, args...)
		require.NoError(t, err)
	}
	exec(`INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,lifecycle_state,workspace_incarnation,config)
		SELECT 'guest-'||$2::text||i,'session-'||$2||i,'raw-alias',$1,'firecracker','test','running','inc-'||$2||i,
		'{"env_vars":{"TOKEN":"DO_NOT_SEND"}}'::jsonb FROM generate_series(1,$3::int) i`, tenant, prefix, count)
	exec(`INSERT INTO hosting_components(id,tenant_id,project_id,kind,slug,name)
		SELECT $3::text||i,$1,$2,'sandbox',$3||i,'Service '||$3||i FROM generate_series(1,$4::int) i`, tenant, p.ID, prefix, count)
	exec(`INSERT INTO hosting_placements(tenant_id,project_id,environment_id,component_id,kind,sandbox_id,incarnation)
		SELECT $1,$2,$3,id,'sandbox','guest-'||id,'inc-'||id FROM hosting_components WHERE tenant_id=$1 AND project_id=$2`,
		tenant, p.ID, p.ProductionID)
	exec(`INSERT INTO hosting_usage_periods(tenant_id,month,started_at,through)
		SELECT $1,m::date,m AT TIME ZONE 'UTC',greatest(now(),(m AT TIME ZONE 'UTC')+interval '60 seconds')
		FROM (SELECT date_trunc('month',now() AT TIME ZONE 'UTC') AS m) month_start`, tenant)
	exec(`INSERT INTO hosting_usage_entries(tenant_id,posted_month,usage_month,source_key,binding_id,metric,dimension,
		project_id,environment_id,component_id,placement_id,kind,origin_id,origin_incarnation,sandbox_id,incarnation,
		quantity,quality,slice_start,slice_end)
		SELECT h.tenant_id,p.month,p.month,'source-never-exposed',h.placement_id,v.metric,'small',h.project_id,h.environment_id,
		h.component_id,h.placement_id,h.kind,h.sandbox_id,h.incarnation,h.sandbox_id,h.incarnation,
		v.quantity,v.quality,p.started_at,p.started_at+interval '60 seconds'
		FROM hosting_placements h JOIN hosting_usage_periods p ON p.tenant_id=h.tenant_id
		CROSS JOIN (VALUES ('compute',60,'measured'),('compute.cpu',60000,'measured'),
		('compute.memory',61440,'measured'),('compute.sandbox_charge',1110,'estimated')) v(metric,quantity,quality)
		WHERE h.tenant_id=$1 AND h.project_id=$2`, tenant, p.ID)
}

func usageProjectPath(id string) string { return "/v1/hosting/projects/" + id + "/usage" }

func TestHostingUsagePGObservedSleepingMachine(t *testing.T) {
	f := newUsageHTTP(t)
	ledger, store := f.server.hostingUsage.ledger, f.server.sandboxApps.Projects
	store.Membership = []projects.MembershipHook{ledger}
	_, err := f.db.ExecContext(t.Context(), `INSERT INTO sandbox_instances
		(id,session_id,tenant_id,instance_id,backend,image,lifecycle_state,workspace_incarnation,config)
		VALUES('asleep','session-asleep','legacy',$1,'firecracker','test','sleeping','inc-asleep','{}')`, usageOne)
	require.NoError(t, err)
	item, err := store.Place(t.Context(), usageOne, f.own.ID, f.own.ProductionID,
		projects.Placement{Revision: f.own.Revision, Slug: "resting", Name: "Resting", SandboxID: "asleep"})
	require.NoError(t, err)
	member := usageUser(t, usageOne, usageOrg, "member")
	read := func() usage.Project {
		t.Helper()
		raw := getUsage(t, f, member, usageProjectPath(f.own.ID)+"?component_id="+item.ComponentID, 200)
		var project usage.Project
		require.NoError(t, json.Unmarshal([]byte(raw), &project))
		require.Nil(t, project.Totals.EstimateMicros)
		require.Nil(t, project.Totals.SandboxChargeMicros)
		return project
	}
	before := read()
	require.Nil(t, before.AsOf)
	require.Empty(t, before.Rows)
	require.Contains(t, before.Gaps, "unobserved")
	won, err := ledger.Sweep(t.Context(), usageOne)
	require.NoError(t, err)
	require.True(t, won)
	observed := read()
	require.NotNil(t, observed.AsOf)
	require.NotEqual(t, before.Revision, observed.Revision)
	require.Len(t, observed.Rows, 2)
	require.Equal(t, "copies.current", observed.Rows[0].Metric)
	require.Equal(t, "copies.peak", observed.Rows[1].Metric)
	for _, row := range observed.Rows {
		require.Equal(t, "0", *row.Quantity)
		require.Equal(t, "measured", row.Quality)
		require.Nil(t, row.EstimateMicros)
	}
	var home usage.Home
	require.NoError(t, json.Unmarshal([]byte(getUsage(t, f, member, usagePath, 200)), &home))
	require.Equal(t, []usage.Summary{observed.Summary}, home.Projects)
}

func TestHostingUsagePGUnobservedAndUnavailable(t *testing.T) {
	f := newUsageHTTP(t)
	ctx := usageUser(t, usageOne, usageOrg, "viewer")
	path := usageProjectPath(f.own.ID)
	for _, url := range []string{path, path + "?month=2000-03", usagePath} {
		raw := getUsage(t, f, ctx, url, 200)
		for _, expected := range []string{`"as_of":null`, `"started_at":null`, `"metrics":[]`, `"estimate_micros":null`,
			`"sandbox_charge_micros":null`, `"allowances":[]`, `"unobserved"`, `"network_unavailable"`} {
			require.Contains(t, raw, expected)
		}
		require.NotContains(t, raw, `"quantity":"0"`)
	}
	pgscratch.MustExec(t, f.db, `ALTER TABLE hosting_usage_entries RENAME TO private_table_name`)
	for _, url := range []string{path, usagePath} {
		require.JSONEq(t, `{"error":"hosting unavailable"}`, getUsage(t, f, ctx, url, 503))
	}
}

func TestHostingUsagePGRequiresLiveParent(t *testing.T) {
	f := newUsageHTTP(t)
	f.seed(t, usageOne, f.own, "web", 1)
	store := f.server.sandboxApps.Projects
	second, err := store.Create(t.Context(), usageOne, "actor", "another", "Another")
	require.NoError(t, err)
	member := usageUser(t, usageOne, usageOrg, "member")
	path, other := usageProjectPath(f.own.ID), usageProjectPath(second.ID)
	missing := getUsage(t, f, member, usageProjectPath("missing"), 404)
	for _, url := range []string{usageProjectPath(f.own.Slug), path + "?environment_id=" + second.ProductionID,
		other + "?environment_id=" + f.own.ProductionID, other + "?component_id=web1",
		other + "?environment_id=" + second.ProductionID + "&component_id=web1"} {
		require.Equal(t, missing, getUsage(t, f, member, url, 404))
	}
	require.Contains(t, getUsage(t, f, member, path, 200), "web1")
	require.NoError(t, store.Delete(t.Context(), usageOne, f.own.ID, projects.Removal{Revision: f.own.Revision}))
	var retained int
	require.NoError(t, f.db.Get(&retained, `SELECT count(*) FROM hosting_usage_entries WHERE tenant_id=$1 AND project_id=$2`,
		usageOne, f.own.ID))
	require.Positive(t, retained)
	require.Equal(t, missing, getUsage(t, f, member, path, 404))
	grid := getUsage(t, f, member, usagePath, 200)
	require.Contains(t, grid, second.ID)
	require.NotContains(t, grid, f.own.ID)
	require.NotContains(t, grid, "compute.sandbox_charge")
}
