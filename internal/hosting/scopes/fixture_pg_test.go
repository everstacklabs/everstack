package scopes

import (
	"fmt"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

const (
	tenantA = "11111111-1111-4111-8111-111111111111"
	tenantB = "22222222-2222-4222-8222-222222222222"
)

// fixture writes rows with the same statements the Go writers use (the
// triggers only see SQL). Each helper names the writer it mirrors.
type fixture struct {
	t  *testing.T
	db *sqlx.DB
}

func newFixture(t *testing.T, label string) *fixture {
	t.Helper()
	return &fixture{t: t, db: migratedpg.New(t, "scopes_"+label)}
}

func (f *fixture) exec(q string, args ...any) {
	f.t.Helper()
	_, err := f.db.Exec(q, args...)
	require.NoError(f.t, err, q)
}

func (f *fixture) service(tenants ...string) *Service {
	set := projects.Instances{}
	for _, t := range tenants {
		set[t] = struct{}{}
	}
	return New(f.db, set, &projects.Store{Instances: set, DB: f.db})
}

// machine is a running sandbox owned by tenant through instance_id, with a
// different backend tenant, so machine_tenant is distinguishable.
func (f *fixture) machine(id, tenant string) {
	f.t.Helper()
	f.exec(`INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,lifecycle_state,workspace_incarnation)
 VALUES($1,$1,$2,$3,'firecracker','image','running','inc-1')`, id, "backend-"+tenant[:4], tenant)
}

func (f *fixture) incarnation(id string) string {
	f.t.Helper()
	var inc string
	require.NoError(f.t, f.db.Get(&inc, `SELECT workspace_incarnation FROM sandbox_instances WHERE id=$1`, id))
	return inc
}

func (f *fixture) project(tenant, id, slug string) {
	f.exec(`INSERT INTO hosting_projects(id,tenant_id,slug,name,created_by) VALUES($1,$2,$3,$4,'user')`, id, tenant, slug, strings.ToUpper(slug))
}

func (f *fixture) env(tenant, project, id, slug, kind string) {
	expires := "NULL"
	branch := "''"
	if kind == "preview" {
		expires, branch = "now()+interval '1 day'", "'feature'"
	}
	f.exec(fmt.Sprintf(`INSERT INTO hosting_environments(id,tenant_id,project_id,slug,name,kind,branch,expires_at)
 VALUES($1,$2,$3,$4,$4,$5,%s,%s)`, branch, expires), id, tenant, project, slug, kind)
}

func (f *fixture) component(tenant, project, id, kind, slug string) {
	f.exec(`INSERT INTO hosting_components(id,tenant_id,project_id,kind,slug,name) VALUES($1,$2,$3,$4,$5,$5)`, id, tenant, project, kind, slug)
}

// place mirrors placements.go:181 (PlaceTx): a plain INSERT that leaves the
// placement id to the column default and reads it back.
func (f *fixture) place(tenant, project, env, component, kind, sandbox string) string {
	f.t.Helper()
	var id string
	require.NoError(f.t, f.db.Get(&id, `INSERT INTO hosting_placements(tenant_id,project_id,environment_id,component_id,kind,sandbox_id,incarnation,service_id)
 VALUES($1,$2,$3,$4,$5,$6::text,(SELECT workspace_incarnation FROM sandbox_instances WHERE id=$6::text),NULL)
 RETURNING placement_id::text`, tenant, project, env, component, kind, sandbox))
	return id
}

// placeService is the same PlaceTx insert for a service placement.
func (f *fixture) placeService(tenant, project, env, component, kind, service string) string {
	f.t.Helper()
	f.exec(`INSERT INTO sandbox_app_services(id,tenant_id,kind,name,credential) VALUES($1,$2,$3,$1,'sealed')
 ON CONFLICT DO NOTHING`, service, tenant, kind)
	var id string
	require.NoError(f.t, f.db.Get(&id, `INSERT INTO hosting_placements(tenant_id,project_id,environment_id,component_id,kind,sandbox_id,incarnation,service_id)
 VALUES($1,$2,$3,$4,$5,NULL,NULL,$6) RETURNING placement_id::text`, tenant, project, env, component, kind, service))
	return id
}

// placeProduct mirrors product_edits.go:311.
func (f *fixture) placeProduct(tenant, project, env, component, kind, resource, slug string) string {
	f.t.Helper()
	id := uuid.NewString()
	f.exec(`INSERT INTO hosting_product_placements
 (tenant_id,project_id,environment_id,component_id,placement_id,kind,resource_id,resource_created_at,slug,name)
 VALUES ($1,$2,$3,$4,$5,$6,$7,now(),$8,$8)`, tenant, project, env, component, id, kind, resource, slug)
	return id
}

func (f *fixture) app(sandbox, tenant, label string) {
	f.exec(`INSERT INTO sandbox_apps(sandbox_id,tenant_id,incarnation,run_id,label,port,health_path,keep_running,published,revision)
 VALUES($1::text,$2,(SELECT workspace_incarnation FROM sandbox_instances WHERE id=$1::text),'run',$3,3000,'/',true,true,1)`, sandbox, tenant, label)
}

func (f *fixture) release(id, label string) {
	f.exec(`INSERT INTO sandbox_app_releases(id,app_label,spec,state) VALUES($1,$2,'{}','building')`, id, label)
}

// promote mirrors releases.go:446-490 in one transaction: retire the old
// release, delete every target of the app, insert the new pool, mark the
// release live and point the app at it.
func (f *fixture) promote(label, release string, machines ...string) {
	f.t.Helper()
	tx := f.db.MustBegin()
	defer tx.Rollback()
	tx.MustExec(`UPDATE sandbox_app_releases SET state='retired' WHERE id=(SELECT active_release FROM sandbox_apps WHERE label=$1) AND app_label=$1`, label)
	tx.MustExec(`DELETE FROM sandbox_app_targets t USING sandbox_app_releases r WHERE t.release_id=r.id AND r.app_label=$1`, label)
	for i, m := range machines {
		tx.MustExec(`INSERT INTO sandbox_app_targets(sandbox_id,release_id,incarnation,run_id,position,wanted,ready_until)
 VALUES($1::text,$2,(SELECT workspace_incarnation FROM sandbox_instances WHERE id=$1::text),'',$3,true,now())`, m, release, i)
	}
	tx.MustExec(`UPDATE sandbox_app_releases SET state='live',live_at=now() WHERE id=$1 AND app_label=$2`, release, label)
	tx.MustExec(`UPDATE sandbox_apps SET active_release=$1,pending_release=NULL WHERE label=$2`, release, label)
	require.NoError(f.t, tx.Commit())
}

// unpublish mirrors apps.go:275-286.
func (f *fixture) unpublish(sandbox, tenant string) {
	f.exec(`WITH cleared AS (
 UPDATE sandbox_apps a SET published=false,keep_running=false,active_release=NULL,port_release=NULL,
 revision=revision+1,updated_at=now() WHERE a.sandbox_id=$1 AND a.tenant_id=$2 RETURNING a.label,a.pending_release), retired AS (
 UPDATE sandbox_app_releases SET state='retired'
 WHERE app_label IN (SELECT label FROM cleared)
 AND id IS DISTINCT FROM (SELECT pending_release FROM cleared)
 AND state IN ('live','queued','building') RETURNING id)
 DELETE FROM sandbox_app_targets WHERE release_id IN (SELECT id FROM retired)`, sandbox, tenant)
}

// marker mirrors variables.go:351-352.
func (f *fixture) marker(sandbox, tenant string) {
	f.exec(`INSERT INTO sandbox_app_private_machines(sandbox_id,incarnation,tenant_id)
 VALUES($1::text,(SELECT workspace_incarnation FROM sandbox_instances WHERE id=$1::text),$2) ON CONFLICT DO NOTHING`, sandbox, tenant)
}

func (f *fixture) rows(q string, args ...any) []string {
	f.t.Helper()
	var out []string
	require.NoError(f.t, f.db.Select(&out, q, args...))
	return out
}

const placementTuple = `concat_ws('|',tenant_id,placement_id,project_id,environment_id,component_id,kind,resource_id,
 COALESCE(sandbox_id,'-'),COALESCE(incarnation,'-'),COALESCE(machine_tenant,'-'))`
const targetTuple = `concat_ws('|',tenant_id,origin_sandbox_id,origin_incarnation,release_id,position,sandbox_id,incarnation,machine_tenant)`

// consistent asserts the open intervals are exactly the live rows, per tenant.
func (f *fixture) consistent(tenants ...string) {
	f.t.Helper()
	for _, tenant := range tenants {
		open := f.rows(`SELECT `+placementTuple+` FROM hosting_placement_intervals WHERE tenant_id=$1 AND valid_until IS NULL ORDER BY 1`, tenant)
		live := f.rows(`SELECT `+placementTuple+` FROM (`+livePlacements+`) l WHERE l.tenant_id=$1 ORDER BY 1`, tenant)
		require.Equal(f.t, live, open, "placement intervals for %s", tenant)
		open = f.rows(`SELECT `+targetTuple+` FROM hosting_app_target_intervals WHERE tenant_id=$1 AND valid_until IS NULL ORDER BY 1`, tenant)
		live = f.rows(`SELECT `+targetTuple+` FROM (`+liveTargets+`) l WHERE l.tenant_id=$1 ORDER BY 1`, tenant)
		require.Equal(f.t, live, open, "target intervals for %s", tenant)
	}
	var bad int
	require.NoError(f.t, f.db.Get(&bad, `SELECT count(*) FROM (
 SELECT 1 FROM hosting_placement_intervals WHERE valid_until IS NOT NULL AND (valid_until<valid_from OR verified_through<>valid_until)
 UNION ALL SELECT 1 FROM hosting_app_target_intervals WHERE valid_until IS NOT NULL AND (valid_until<valid_from OR verified_through<>valid_until)) x`))
	require.Zero(f.t, bad)
}

type interval struct {
	PlacementID string `db:"placement_id"`
	Open        bool   `db:"open"`
	Uncertain   bool   `db:"uncertain"`
	Restricted  bool   `db:"restricted"`
	Environment string `db:"environment_id"`
	Sandbox     string `db:"sandbox_id"`
	Incarnation string `db:"incarnation"`
}

func (f *fixture) intervals(placement string) []interval {
	f.t.Helper()
	var out []interval
	require.NoError(f.t, f.db.Select(&out, `SELECT placement_id::text,valid_until IS NULL AS open,uncertain,restricted,
 environment_id,COALESCE(sandbox_id,'') AS sandbox_id,COALESCE(incarnation,'') AS incarnation
 FROM hosting_placement_intervals WHERE placement_id=$1 ORDER BY valid_from,valid_until NULLS LAST`, placement))
	return out
}

type targetInterval struct {
	Sandbox    string `db:"sandbox_id"`
	Release    string `db:"release_id"`
	Open       bool   `db:"open"`
	Uncertain  bool   `db:"uncertain"`
	Restricted bool   `db:"restricted"`
}

func (f *fixture) targets(sandbox string) []targetInterval {
	f.t.Helper()
	var out []targetInterval
	require.NoError(f.t, f.db.Select(&out, `SELECT sandbox_id,release_id,valid_until IS NULL AS open,uncertain,restricted
 FROM hosting_app_target_intervals WHERE sandbox_id=$1 ORDER BY valid_from,valid_until NULLS LAST,release_id`, sandbox))
	return out
}

// stack seeds one project with Production, a staging environment, an app
// component and a database component, all for tenant.
func (f *fixture) stack(tenant, prefix string) {
	f.project(tenant, prefix+"p", prefix+"shop")
	f.env(tenant, prefix+"p", prefix+"prod", "production", "production")
	f.env(tenant, prefix+"p", prefix+"stage", "staging", "standing")
	f.component(tenant, prefix+"p", prefix+"web", "app", "web")
	f.component(tenant, prefix+"p", prefix+"db", "postgres", "db")
}
