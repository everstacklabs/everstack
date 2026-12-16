package projects

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/stretchr/testify/require"
)

func TestSuggestionsAndReplicaPlacement(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	pgscratch.MustExec(t, s.DB, `
INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,lifecycle_state,workspace_incarnation)
 SELECT id,id,CASE WHEN id='foreign' THEN 'two' ELSE 'one' END,'firecracker','img','running','inc-'||id
 FROM unnest(ARRAY['api','web','worker','peer','standby','pending','foreign','bad']) id;
INSERT INTO sandbox_apps(sandbox_id,tenant_id,incarnation,run_id,label,port,health_path,keep_running,published,revision,active_release,pending_release)
 SELECT id,tenant_id,workspace_incarnation,workspace_run_id,
 CASE WHEN id='worker' THEN 'worker-' ELSE 'app-' END||md5(id),3000,'/',true,true,2,
 'live-'||id,CASE WHEN id='api' THEN 'next' END
 FROM sandbox_instances WHERE id NOT IN ('standby','peer','pending');
INSERT INTO sandbox_app_releases(id,app_label,spec,state)
 SELECT active_release,label,jsonb_build_object('repo',CASE sandbox_id
 WHEN 'api' THEN 'acme/shop' WHEN 'web' THEN 'https://github.com/Acme/Shop.git'
 WHEN 'worker' THEN 'acme/shop' WHEN 'bad' THEN 'https://DO_NOT_RETURN@github.com/acme/shop'
 ELSE 'another/company' END),'live' FROM sandbox_apps;
INSERT INTO sandbox_app_releases(id,app_label,spec,state)
 SELECT 'next',label,'{"repo":"not/serving","Machines":[{"ID":"pending","Incarnation":"inc-pending"}]}'::jsonb,'queued'
 FROM sandbox_apps WHERE sandbox_id='api'
 UNION ALL SELECT 'failed',label,'{"repo":"not/serving"}','failed' FROM sandbox_apps WHERE sandbox_id='web';
INSERT INTO sandbox_app_targets(sandbox_id,release_id,incarnation,position,wanted)
 VALUES('peer','live-web','inc-peer',1,true),('standby','live-web','inc-standby',2,false);`)
	for i := 0; i < 2; i++ {
		inv, err := s.Unplaced(ctx, "one", "")
		require.NoError(t, err)
		require.Len(t, inv.Resources, 4)
		require.Equal(t, []Suggestion{{Repository: "acme/shop", SandboxIDs: []string{"api", "web", "worker"}}}, inv.Suggestions)
		encoded, err := json.Marshal(inv)
		require.NoError(t, err)
		for _, hidden := range []string{"foreign", "DO_NOT_RETURN", "github.com", "standby", "peer", "pending"} {
			require.NotContains(t, string(encoded), hidden)
		}
		list, err := s.List(ctx, "one", "")
		require.NoError(t, err)
		require.Empty(t, list.Projects)
	}
	p, err := s.Create(ctx, "one", "owner", "shop", "Shop")
	require.NoError(t, err)
	place := func(id string, rev int64) (Placed, error) {
		return s.Place(ctx, "one", p.ID, p.ProductionID, Placement{Revision: rev, Slug: id, Name: id, SandboxID: id})
	}
	for _, id := range []string{"peer", "standby", "api", "pending"} {
		_, err := place(id, 1)
		require.ErrorIs(t, err, ErrBusy, id)
	}
	worker, err := place("worker", 1)
	require.NoError(t, err)
	require.Equal(t, "worker", worker.Kind)
	web, err := place("web", 2)
	require.NoError(t, err)
	require.Equal(t, "app", web.Kind)
	inv, err := s.Unplaced(ctx, "one", "")
	require.NoError(t, err)
	require.Equal(t, []Suggestion{{Repository: "acme/shop", SandboxIDs: []string{"api"}}}, inv.Suggestions)

	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET workspace_incarnation='replacement'
 WHERE id IN ('worker','peer','pending')`)
	inv, err = s.Unplaced(ctx, "one", "")
	require.NoError(t, err)
	require.Len(t, inv.Resources, 5)
	require.Equal(t, []Suggestion{{Repository: "acme/shop", SandboxIDs: []string{"api"}}}, inv.Suggestions)
	_, err = place("peer", 3)
	require.NoError(t, err)
	_, err = place("pending", 4)
	require.NoError(t, err)
	_, err = s.Remove(ctx, "one", p.ID, p.ProductionID, worker.ComponentID, Removal{Revision: 5})
	require.NoError(t, err)
	fresh, err := place("worker", 6)
	require.NoError(t, err)
	require.Equal(t, "sandbox", fresh.Kind)
}

func TestBoundedPages(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	pgscratch.MustExec(t, s.DB, `
INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,lifecycle_state)
 SELECT 'sb-'||i,'s-'||i,'one','firecracker','img','running' FROM generate_series(1,201) i;
INSERT INTO hosting_projects(id,tenant_id,slug,name,created_by)
 SELECT id,'one',id,id,'user' FROM sandbox_instances;
INSERT INTO hosting_environments(id,tenant_id,project_id,slug,name,kind)
 SELECT id,tenant_id,id,'production','Production','production' FROM hosting_projects;`)
	page, err := s.List(ctx, "one", "")
	require.NoError(t, err)
	require.Len(t, page.Projects, pageSize)
	require.NotEmpty(t, page.Next)
	page, err = s.List(ctx, "one", page.Next)
	require.NoError(t, err)
	require.Len(t, page.Projects, 1)
	require.Empty(t, page.Next)
	inv, err := s.Unplaced(ctx, "one", "")
	require.NoError(t, err)
	require.Len(t, inv.Resources, pageSize)
	require.NotEmpty(t, inv.Next)
	inv, err = s.Unplaced(ctx, "one", inv.Next)
	require.NoError(t, err)
	require.Len(t, inv.Resources, 1)
	require.Empty(t, inv.Next)
	_, err = s.List(ctx, "one", strings.Repeat("s", 49))
	require.ErrorIs(t, err, ErrInvalid)
	_, err = s.Unplaced(ctx, "one", "sandbox/"+strings.Repeat("a", 256))
	require.ErrorIs(t, err, ErrInvalid)
}
