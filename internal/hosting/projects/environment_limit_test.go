package projects

import (
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/stretchr/testify/require"
)

func TestEnvironmentLimit(t *testing.T) {
	s := newStore(t)
	pgscratch.MustExec(t, s.DB, `
INSERT INTO hosting_projects(id,tenant_id,slug,name,created_by) VALUES('p','one','shop','Shop','owner');
INSERT INTO hosting_environments(id,tenant_id,project_id,slug,name,kind)
 VALUES('prod','one','p','production','Production','production');
INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,lifecycle_state)
 SELECT 'sb-'||i,'session-'||i,'one','firecracker','image','running' FROM generate_series(1,50) i;
INSERT INTO sandbox_apps(sandbox_id,tenant_id,incarnation,run_id,label,port,health_path,keep_running,published,revision,active_release)
 SELECT id,'one',workspace_incarnation,workspace_run_id,'app-'||md5(id),3000,'/',true,true,20,'release-19-'||id
 FROM sandbox_instances;
INSERT INTO sandbox_app_releases(id,app_label,spec,state,created_at,finished_at)
 SELECT 'release-'||i||'-'||sandbox_id,label,'{"variable_version":"current"}',
 CASE i WHEN 19 THEN 'live' WHEN 20 THEN 'failed' ELSE 'retired' END,now()+i*interval '1 minute',now()
 FROM sandbox_apps CROSS JOIN generate_series(1,20) i;
INSERT INTO sandbox_app_targets(sandbox_id,release_id,incarnation,run_id,position,wanted,ready_until)
 SELECT sandbox_id,active_release,incarnation,run_id,0,true,now()+interval '59 seconds' FROM sandbox_apps;
INSERT INTO sandbox_app_services(id,tenant_id,kind,name,credential)
 VALUES('db','one','postgres','store','sealed');
INSERT INTO sandbox_app_environments(tenant_id,app_label,version,ciphertext,is_current)
 SELECT 'one',label,'current','sealed',true FROM sandbox_apps;
INSERT INTO sandbox_app_environment_services(tenant_id,app_label,version,kind,service_id)
 SELECT 'one',label,'current','postgres','db' FROM sandbox_apps;
INSERT INTO hosting_components(id,tenant_id,project_id,kind,slug,name)
 SELECT 'comp-'||id,'one','p','app',id,id FROM sandbox_instances;
INSERT INTO hosting_placements(tenant_id,project_id,environment_id,component_id,kind,sandbox_id,incarnation)
 SELECT 'one','p','prod','comp-'||id,'app',id,workspace_incarnation FROM sandbox_instances;
ANALYZE sandbox_instances, sandbox_apps, sandbox_app_releases, sandbox_app_targets,
 sandbox_app_environments, sandbox_app_environment_services, hosting_components, hosting_placements;`)
	ctx := t.Context()
	env, err := s.Environment(ctx, "one", "shop", "production")
	require.NoError(t, err)
	require.Len(t, env.Components, 50)
	require.Len(t, env.Links, 50)
	require.False(t, env.Truncated)
	for i, c := range env.Components {
		require.Equal(t, "release-19-"+c.SandboxID, c.App.ServingRelease)
		require.Equal(t, "release-20-"+c.SandboxID, c.App.LastFailure)
		require.Equal(t, Link{ComponentID: c.ID, ServiceID: "db", State: "both", Outside: true}, env.Links[i])
	}
	if testing.Verbose() {
		var plan []string
		require.NoError(t, s.DB.SelectContext(ctx, &plan, "EXPLAIN (ANALYZE, BUFFERS) "+environmentSQL, "one", "shop", "production", componentLimit+1))
		t.Logf("50 apps:\n%s", strings.Join(plan, "\n"))
	}
	_, err = s.DB.Exec(`INSERT INTO hosting_components(id,tenant_id,project_id,kind,slug,name)
 SELECT 'extra-'||i,'one','p','sandbox','zz-'||i,'test' FROM generate_series(1,$1::int) i`, componentLimit-50)
	require.NoError(t, err)
	env, err = s.Environment(ctx, "one", "shop", "production")
	require.NoError(t, err)
	require.Len(t, env.Components, componentLimit)
	require.False(t, env.Truncated)
	pgscratch.MustExec(t, s.DB, `INSERT INTO hosting_components(id,tenant_id,project_id,kind,slug,name)
 VALUES('overflow','one','p','sandbox','overflow','test')`)
	env, err = s.Environment(ctx, "one", "shop", "production")
	require.NoError(t, err)
	require.Len(t, env.Components, componentLimit)
	require.True(t, env.Truncated)
}
