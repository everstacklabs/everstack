package projects

import (
	"encoding/json"
	"testing"

	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox/previewurl"
	"github.com/stretchr/testify/require"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	return &Store{Instances: Instances{"one": {}, "two": {}, "a": {}, "old": {}, "new": {}}, DB: migratedpg.New(t, "hosting"), Domain: previewurl.Config{BaseDomain: "preview.example.com", TLSEnabled: true}}
}

func TestEnvironmentOrigins(t *testing.T) {
	s := newStore(t)
	pgscratch.MustExec(t, s.DB, `
INSERT INTO hosting_projects(id,tenant_id,slug,name,created_by) VALUES('p','one','shop','Shop','owner');
INSERT INTO hosting_environments(id,tenant_id,project_id,slug,name,kind)
 VALUES('prod','one','p','production','Production','production');
INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,lifecycle_state,workspace_incarnation,workspace_run_id)
 SELECT id,id,'backend','one','firecracker','image','running','inc-'||id,'run-'||id
 FROM unnest(ARRAY['web','peer','jobs','api','reused','port']) id;
INSERT INTO sandbox_apps(sandbox_id,tenant_id,incarnation,run_id,label,port,health_path,keep_running,published,revision,
 active_release,pending_release,port_release,custom_domain,verified_until)
 SELECT id,'one',workspace_incarnation,workspace_run_id,
   CASE WHEN id='jobs' THEN 'worker-' ELSE 'app-' END||md5(id),3000,'/',true,true,3,
   CASE WHEN id<>'port' THEN 'live-'||id END, CASE WHEN id='api' THEN 'building-api' END,
   CASE WHEN id='port' THEN 'live-port' END, id||'.example.com',now()+interval '1 day'
 FROM sandbox_instances WHERE id<>'peer';
INSERT INTO sandbox_app_releases(id,app_label,spec,state,created_at,live_at)
 SELECT 'live-'||sandbox_id,label,jsonb_build_object('variable_version','serving','start','DO_NOT_RETURN',
  'Machines',CASE WHEN sandbox_id='web' THEN '[{"ID":"web","Incarnation":"inc-web"},{"ID":"peer","Incarnation":"inc-peer"}]'::jsonb END),
  'live',now()-interval '1 hour',now()-interval '50 minutes' FROM sandbox_apps;
INSERT INTO sandbox_app_releases(id,app_label,spec,state,detail,finished_at)
 SELECT 'failed-web',label,'{}','failed','DO_NOT_RETURN',now() FROM sandbox_apps WHERE sandbox_id='web';
INSERT INTO sandbox_app_releases(id,app_label,spec,state)
 SELECT 'building-api',label,'{}','building' FROM sandbox_apps WHERE sandbox_id='api';
INSERT INTO sandbox_app_targets(sandbox_id,release_id,incarnation,run_id,position,wanted,ready_until)
 SELECT id,CASE WHEN id='peer' THEN 'live-web' ELSE 'live-'||id END,workspace_incarnation,workspace_run_id,
   CASE WHEN id='peer' THEN 1 ELSE 0 END,true,CASE WHEN id<>'web' THEN now()+interval '55 seconds' END
 FROM sandbox_instances WHERE id<>'port';
INSERT INTO sandbox_app_services(id,tenant_id,kind,name,credential,volume_uid,status)
 VALUES ('pg','one','postgres','store','DO_NOT_RETURN','private-volume','ready'),
 ('cache','one','redis','cache','DO_NOT_RETURN','other-volume','suspended');
INSERT INTO sandbox_app_environments(tenant_id,app_label,version,ciphertext,is_current)
 SELECT 'one',label,'serving','DO_NOT_RETURN',sandbox_id<>'api' FROM sandbox_apps WHERE sandbox_id IN ('web','api','reused')
 UNION ALL SELECT 'one',label,'saved','DO_NOT_RETURN',true FROM sandbox_apps WHERE sandbox_id='api';
INSERT INTO sandbox_app_environment_services(tenant_id,app_label,version,kind,service_id)
 SELECT 'one',app_label,version,CASE WHEN version='saved' THEN 'redis' ELSE 'postgres' END,
 CASE WHEN version='saved' THEN 'cache' ELSE 'pg' END FROM sandbox_app_environments;
INSERT INTO hosting_components(id,tenant_id,project_id,kind,slug,name)
 SELECT 'c-'||sandbox_id,'one','p',CASE WHEN sandbox_id='jobs' THEN 'worker' ELSE 'app' END,sandbox_id,sandbox_id FROM sandbox_apps
 UNION ALL SELECT 'c-'||id,'one','p',kind,name,name FROM sandbox_app_services
 UNION ALL SELECT 'c-missing','one','p','sandbox','missing','Missing';
INSERT INTO hosting_placements(tenant_id,project_id,environment_id,component_id,kind,sandbox_id,incarnation,service_id)
 SELECT 'one','p','prod',c.id,c.kind,s.id,s.workspace_incarnation,d.id FROM hosting_components c
 LEFT JOIN sandbox_instances s ON 'c-'||s.id=c.id LEFT JOIN sandbox_app_services d ON 'c-'||d.id=c.id
 WHERE c.id<>'c-missing';
UPDATE sandbox_instances SET lifecycle_state='terminated',desired_state='terminated',destroyed_at=now() WHERE id='reused';
UPDATE sandbox_instances SET lifecycle_state='running',desired_state='running',destroyed_at=NULL,
 workspace_incarnation='new-inc',workspace_run_id='new-run' WHERE id='reused';
UPDATE sandbox_apps SET incarnation='new-inc',run_id='new-run' WHERE sandbox_id='reused';`)

	env, err := s.Environment(t.Context(), "one", "shop", "production")
	require.NoError(t, err)
	require.Equal(t, "prod", env.ID)
	require.False(t, env.Truncated)
	require.Len(t, env.Components, 8)
	byID := map[string]Component{}
	for _, c := range env.Components {
		byID[c.ID] = c
	}
	web := byID["c-web"]
	require.Equal(t, "placed", web.Placement)
	require.Equal(t, "web", web.SandboxID)
	require.Equal(t, "live-web", web.App.ServingRelease)
	require.Equal(t, "failed-web", web.App.LastFailure)
	require.NotNil(t, web.App.FailedAt)
	require.Equal(t, 2, web.App.Targets)
	require.Equal(t, 1, web.App.Ready)
	require.True(t, *web.App.Healthy)
	require.NotNil(t, web.App.CheckedAt)
	require.Equal(t, "web.example.com", web.App.VerifiedDomain)
	require.Contains(t, web.App.URL, ".preview.example.com")
	require.Equal(t, "worker", byID["c-jobs"].Kind)
	require.Equal(t, "live-jobs", byID["c-jobs"].App.ServingRelease)
	require.Empty(t, byID["c-jobs"].App.URL)
	require.Empty(t, byID["c-jobs"].App.VerifiedDomain)
	require.Equal(t, "building-api", byID["c-api"].App.PendingRelease)
	require.Equal(t, "live-api", byID["c-api"].App.ServingRelease)
	require.Equal(t, "live-port", byID["c-port"].App.ServingRelease)
	require.NotNil(t, byID["c-port"].App.CheckedAt)
	require.Equal(t, "ready", byID["c-pg"].DatabaseStatus)
	require.Equal(t, "suspended", byID["c-cache"].DatabaseStatus)
	require.Equal(t, "missing", byID["c-missing"].Placement)
	require.Equal(t, "machine_replaced", byID["c-reused"].Placement)
	require.Empty(t, byID["c-reused"].SandboxID)
	require.Nil(t, byID["c-reused"].App)
	require.ElementsMatch(t, []Link{
		{ComponentID: "c-web", ServiceID: "pg", State: "both"},
		{ComponentID: "c-api", ServiceID: "pg", State: "serving"},
		{ComponentID: "c-api", ServiceID: "cache", State: "saved"},
	}, env.Links)
	encoded, err := json.Marshal(env)
	require.NoError(t, err)
	for _, hidden := range []string{"DO_NOT_RETURN", "private-volume", "live-reused", "new-inc", "backend", "peer"} {
		require.NotContains(t, string(encoded), hidden)
	}
	// With no current lease, use the newest observed result, including a
	// successful observation whose lease has since expired.
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_app_targets SET next_probe=now()-interval '2 minutes',
 detail='Health check failed',ready_until=NULL WHERE sandbox_id='web';
 UPDATE sandbox_app_targets SET ready_until=now()-interval '1 second' WHERE sandbox_id='peer';
 UPDATE sandbox_apps SET verified_until=now()-interval '1 second' WHERE sandbox_id='web';
 UPDATE sandbox_apps SET custom_domain='secret.svc.cluster.local' WHERE sandbox_id='api';
 UPDATE sandbox_instances SET lifecycle_state='terminated' WHERE id='port'`)
	s.Domain.ListenPort = "443@10.0.0.1"
	env, err = s.Environment(t.Context(), "one", "shop", "production")
	require.NoError(t, err)
	for _, c := range env.Components {
		switch c.ID {
		case "c-web":
			require.Zero(t, c.App.Ready)
			require.True(t, *c.App.Healthy)
			require.NotNil(t, c.App.CheckedAt)
			require.Empty(t, c.App.URL)
			require.Empty(t, c.App.VerifiedDomain)
		case "c-api":
			require.Empty(t, c.App.VerifiedDomain)
		case "c-port":
			require.Equal(t, "missing", c.Placement)
			require.Nil(t, c.App)
		}
	}
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_app_targets SET next_probe=now()+interval '10 seconds' WHERE sandbox_id='web'`)
	env, err = s.Environment(t.Context(), "one", "shop", "production")
	require.NoError(t, err)
	for _, c := range env.Components {
		if c.ID == "c-web" {
			require.False(t, *c.App.Healthy)
			require.NotNil(t, c.App.CheckedAt)
		}
	}
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_app_targets SET detail='' WHERE sandbox_id='web'`)
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET workspace_incarnation='other' WHERE id='peer'`)
	env, err = s.Environment(t.Context(), "one", "shop", "production")
	require.NoError(t, err)
	for _, c := range env.Components {
		if c.ID == "c-web" {
			require.Zero(t, c.App.Ready)
			require.Nil(t, c.App.Healthy)
		}
	}
}
