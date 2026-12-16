package projects

import (
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestProductionMachines(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	pgscratch.MustExec(t, s.DB, `
INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,lifecycle_state,workspace_incarnation)
 SELECT id,'session-'||id,'backend','one','firecracker','image','running','inc-'||id
 FROM unnest(ARRAY['main','peer','standby','next','worker','port','dev','free','past']) id;
INSERT INTO sandbox_apps(sandbox_id,tenant_id,incarnation,run_id,label,port,health_path,keep_running,published,revision,active_release,pending_release)
 SELECT id,'one',workspace_incarnation,workspace_run_id,
 CASE WHEN id='worker' THEN 'worker-' ELSE 'app-' END||md5(id),3000,'/',true,id<>'past',1,
 CASE WHEN id='main' THEN 'active' END,CASE WHEN id='main' THEN 'pending' END
 FROM sandbox_instances WHERE id IN ('main','worker','port','past','free');
INSERT INTO sandbox_app_releases(id,app_label,spec,state)
 SELECT 'active',label,'{}','live' FROM sandbox_apps WHERE sandbox_id='main'
 UNION ALL SELECT 'pending',label,'{"Machines":[{"ID":"next","Incarnation":"inc-next"}]}'::jsonb,'queued'
 FROM sandbox_apps WHERE sandbox_id='main';
INSERT INTO sandbox_app_targets(sandbox_id,release_id,incarnation,run_id,position,wanted)
 SELECT id,'active',workspace_incarnation,workspace_run_id,row_number() OVER(ORDER BY id),id='peer'
 FROM sandbox_instances WHERE id IN ('peer','standby');
INSERT INTO hosting_projects(id,tenant_id,slug,name,created_by) VALUES('p','one','shop','Shop','owner');
INSERT INTO hosting_environments(id,tenant_id,project_id,slug,name,kind)
 VALUES('prod','one','p','production','Production','production');
INSERT INTO hosting_components(id,tenant_id,project_id,kind,slug,name)
 SELECT 'c-'||id,'one','p','sandbox',id,id FROM sandbox_instances WHERE id IN ('main','worker','port','dev','past');
INSERT INTO hosting_placements(tenant_id,project_id,environment_id,component_id,kind,sandbox_id,incarnation)
 SELECT 'one','p','prod','c-'||id,'sandbox',id,workspace_incarnation FROM sandbox_instances WHERE id IN ('main','worker','port','dev','past');`)
	for _, id := range []string{"main", "peer", "standby", "next", "worker", "port", "past"} {
		require.ErrorIs(t, s.CheckMachines(ctx, "one", []string{id}, false), ErrForbidden, id)
		require.ErrorIs(t, s.CheckSession(ctx, "one", "session-"+id, nil, true), ErrForbidden, id)
		require.NoError(t, s.CheckMachines(ctx, "two", []string{id}, false))
	}
	// An unpublished app retains its own placement. A current pool and a
	// failed first release are also independent of serving state.
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_apps SET published=false,pending_release=NULL WHERE sandbox_id IN ('main','worker');
INSERT INTO sandbox_app_releases(id,app_label,spec,state,finished_at)
 SELECT 'first',label,'{}','failed',now() FROM sandbox_apps WHERE sandbox_id='worker';`)
	for _, id := range []string{"main", "peer", "standby", "worker", "past"} {
		require.ErrorIs(t, s.CheckMachines(ctx, "one", []string{id}, false), ErrForbidden, id)
		require.ErrorIs(t, s.CheckWrite(ctx, nil, "one", id, nil, false), ErrForbidden, id)
	}
	env, err := s.Environment(ctx, "one", "shop", "production")
	require.NoError(t, err)
	for _, c := range env.Components {
		if c.SandboxID == "dev" {
			require.Nil(t, c.App)
			continue
		}
		require.NotNil(t, c.App)
		require.Empty(t, c.App.ServingRelease)
		if c.SandboxID == "worker" {
			require.Equal(t, "first", c.App.LastFailure)
		}
	}
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_apps SET pending_release='pending' WHERE sandbox_id='main'`)
	// A new terminated row can be the destroy target while a job still
	// uses the live machine under the same session.
	pgscratch.MustExec(t, s.DB, `INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,lifecycle_state,created_at,destroyed_at)
 VALUES ('handover','session-peer','one','firecracker','image','terminated',now()+interval '1 second',now())`)
	require.ErrorIs(t, s.CheckSession(ctx, "one", "session-peer", nil, false), ErrForbidden)
	require.NoError(t, s.CheckMachines(ctx, "one", []string{"dev", "free"}, true))
	require.ErrorIs(t, s.CheckMachines(ctx, "one", []string{"dev", "free", "next"}, true), ErrForbidden)
	require.NoError(t, (*Store)(nil).CheckMachines(ctx, "one", []string{"main"}, true))
	pgscratch.MustExec(t, s.DB, `UPDATE hosting_placements SET sandbox_id='standby',incarnation='inc-standby' WHERE sandbox_id='main'`)
	for _, id := range []string{"main", "peer", "standby", "next"} {
		require.ErrorIs(t, s.CheckMachines(ctx, "one", []string{id}, false), ErrForbidden, id)
	}
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET workspace_incarnation='new' WHERE id='next'`)
	require.NoError(t, s.CheckMachines(ctx, "one", []string{"next"}, false))
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET workspace_incarnation='new' WHERE id='standby'`)
	require.NoError(t, s.CheckMachines(ctx, "one", []string{"main", "peer", "standby"}, false))
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET desired_state='terminated', lifecycle_state='terminated',destroyed_at=now() WHERE id='port'`)
	require.ErrorIs(t, s.CheckMachines(ctx, "one", []string{"port"}, true), ErrForbidden)
	require.ErrorIs(t, s.CheckSession(ctx, "one", "session-port", nil, true), ErrForbidden)
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET workspace_incarnation='new',desired_state='running',lifecycle_state='running',destroyed_at=NULL WHERE id='port'`)
	require.NoError(t, s.CheckMachines(ctx, "one", []string{"port"}, true))
	require.NoError(t, s.CheckAgent(ctx, uuid.NewString(), uuid.NewString(), false))
	require.NoError(t, s.CheckCoding(ctx, "one", "p", "", "request"))
	require.NoError(t, s.CheckCheckpoint(ctx, "one", "none", false))
	require.NoError(t, s.CheckCron(ctx, "one", 12, false))
	require.NoError(t, s.CheckWebhook(ctx, "one", 21))
	require.NoError(t, s.CheckSSHKeyDelete(ctx, "one", 999, "owner"))
	if testing.Verbose() {
		pgscratch.MustExec(t, s.DB, `
INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,lifecycle_state)
 SELECT 'x'||i,'x'||i,'one','firecracker','image','running' FROM generate_series(1,5000)i;
INSERT INTO sandbox_apps(sandbox_id,tenant_id,incarnation,run_id,label,port,health_path,keep_running,published,revision)
 SELECT id,'one',workspace_incarnation,workspace_run_id,'app-'||md5(id),3000,'/',true,true,1 FROM sandbox_instances WHERE id LIKE 'x%';
INSERT INTO sandbox_app_releases(id,app_label,spec,state)
 SELECT 'r'||sandbox_id,label,'{}','retired' FROM sandbox_apps WHERE sandbox_id LIKE 'x%';
ANALYZE sandbox_instances,sandbox_apps,sandbox_app_targets,sandbox_app_releases,hosting_placements;`)
		var plan []string
		require.NoError(t, s.DB.Select(&plan, `EXPLAIN (ANALYZE,BUFFERS) WITH targets(id) AS (SELECT unnest($2::text[])`+machineSQL, "one", pq.Array([]string{"free"})))
		t.Logf("Unplaced machine with 5000 unrelated apps:\n%s", strings.Join(plan, "\n"))
	}
}
