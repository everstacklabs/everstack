package projects

import (
	"encoding/json"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/stretchr/testify/require"
)

func TestDirectoryResolvesProductionTargets(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	pgscratch.MustExec(t, s.DB, `
INSERT INTO hosting_projects(id,tenant_id,slug,name,created_by) VALUES('p','one','shop','Shop','owner');
INSERT INTO hosting_environments(id,tenant_id,project_id,slug,name,kind) VALUES
 ('prod','one','p','production','Production','production'),('stage','one','p','staging','Staging','standing');
INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,lifecycle_state,workspace_incarnation)
 SELECT id,id,'two',CASE WHEN id='other' THEN '' ELSE 'one' END,'firecracker','image','running','inc-'||id
 FROM unnest(ARRAY['worker','stage','replaced','dead','other']) id;
INSERT INTO hosting_components(id,tenant_id,project_id,kind,slug,name)
 SELECT 'c-'||id,'one','p',CASE WHEN id='worker' THEN 'worker' ELSE 'sandbox' END,id,id FROM sandbox_instances;
INSERT INTO hosting_placements(tenant_id,project_id,environment_id,component_id,kind,sandbox_id,incarnation)
 SELECT 'one','p',CASE WHEN id='stage' THEN 'stage' ELSE 'prod' END,'c-'||id,
        CASE WHEN id='worker' THEN 'worker' ELSE 'sandbox' END,id,workspace_incarnation FROM sandbox_instances;
UPDATE sandbox_instances SET workspace_incarnation='new' WHERE id='replaced';
UPDATE sandbox_instances SET destroyed_at=now() WHERE id='dead';
INSERT INTO sandbox_app_services(id,tenant_id,name,kind,credential)
 VALUES ('pg-one','one','storage','postgres','DO_NOT_RETURN');
INSERT INTO hosting_components(id,tenant_id,project_id,kind,slug,name) VALUES ('c-db','one','p','postgres','base','Customer data');
INSERT INTO hosting_placements(tenant_id,project_id,environment_id,component_id,kind,service_id)
 VALUES ('one','p','prod','c-db','postgres','pg-one');`)
	page, err := s.Directory(ctx, "one", "")
	require.NoError(t, err)
	raw, err := json.Marshal(page)
	require.NoError(t, err)
	require.JSONEq(t, `{"services":[
		{"project_id":"p","project_slug":"shop","slug":"base","kind":"postgres","name":"Customer data","target_id":"pg-one"},
		{"project_id":"p","project_slug":"shop","slug":"worker","kind":"worker","name":"worker","target_id":"worker"}
	]}`, string(raw))
	empty, err := s.Directory(ctx, "two", "")
	require.NoError(t, err)
	require.Empty(t, empty.Services)
	_, err = s.Directory(ctx, "off", "")
	require.ErrorIs(t, err, ErrNotFound)
	for _, cursor := range []string{"shop", "/worker", "shop/", "shop/worker/other", "../x", "shop/UPPER"} {
		_, err := s.Directory(ctx, "one", cursor)
		require.ErrorIs(t, err, ErrInvalid)
	}
}

func TestDirectoryPagesAcrossProjects(t *testing.T) {
	s := newStore(t)
	pgscratch.MustExec(t, s.DB, `
INSERT INTO hosting_projects(id,tenant_id,slug,name,created_by)
 SELECT id,'one',id,id,'owner' FROM unnest(ARRAY['alpha','beta']) id;
INSERT INTO hosting_environments(id,tenant_id,project_id,slug,name,kind)
 SELECT 'prod-'||id,tenant_id,id,'production','Production','production' FROM hosting_projects;
INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,lifecycle_state)
 SELECT 'sb-'||i,'session-'||i,'one','firecracker','image','running' FROM generate_series(1,201) i;
INSERT INTO hosting_components(id,tenant_id,project_id,kind,slug,name)
 SELECT 'c-'||i,'one',CASE WHEN i<=100 THEN 'alpha' ELSE 'beta' END,'sandbox',
        'app-'||lpad(((i-1)%100+1)::text,3,'0')||CASE WHEN i=201 THEN '-extra' ELSE '' END,'Service'
 FROM generate_series(1,201) i;
INSERT INTO hosting_placements(tenant_id,project_id,environment_id,component_id,kind,sandbox_id,incarnation)
 SELECT 'one',c.project_id,'prod-'||c.project_id,c.id,c.kind,s.id,s.workspace_incarnation
 FROM hosting_components c JOIN sandbox_instances s ON s.id='sb-'||substring(c.id FROM 3);`)
	first, err := s.Directory(t.Context(), "one", "")
	require.NoError(t, err)
	require.Len(t, first.Services, pageSize)
	require.Equal(t, "beta/app-099", first.Next)
	next, err := s.Directory(t.Context(), "one", first.Next)
	require.NoError(t, err)
	require.Empty(t, next.Next)
	require.Len(t, next.Services, 1)
	require.Equal(t, "sb-200", next.Services[0].TargetID)
	seen := map[string]bool{}
	for _, row := range append(first.Services, next.Services...) {
		require.False(t, seen[row.TargetID])
		seen[row.TargetID] = true
	}
}
