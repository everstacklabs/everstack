package projects

import (
	"testing"

	"github.com/everstacklabs/everstack/internal/backups/registry"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/stretchr/testify/require"
)

// The whole-instance registry describes a restore into a new instance with
// remapped IDs. The definitions-only backup service does not run that restore.
func TestPlaceAfterWholeInstanceRestore(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	p, err := s.Create(ctx, "old", "owner", "shop", "Shop")
	require.NoError(t, err)
	pgscratch.MustExec(t, s.DB, `
INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,lifecycle_state)
 SELECT id,id,tenant,'firecracker','image','running'
 FROM (VALUES('web','old'),('box','old'),('dev','new'),('jobs','new'),('spare','new')) v(id,tenant);
INSERT INTO sandbox_apps(sandbox_id,tenant_id,incarnation,run_id,label,port,health_path,keep_running,published,revision)
 SELECT id,tenant_id,workspace_incarnation,workspace_run_id,
    CASE id WHEN 'jobs' THEN 'worker-' ELSE 'app-' END||md5(id),3000,'/',true,true,1
 FROM sandbox_instances WHERE id IN ('web','jobs');
INSERT INTO sandbox_app_services(id,tenant_id,name,kind,credential)
 VALUES('db','old','db','postgres','sealed'),('new-db','new','db','postgres','sealed'),('cache','new','cache','redis','sealed');`)
	for i, in := range []Placement{
		{Name: "Box", Slug: "box", SandboxID: "box"},
		{Name: "DB", Slug: "db", ServiceID: "db"},
		{Name: "Web", Slug: "web", SandboxID: "web"},
	} {
		in.Revision = int64(i + 1)
		_, err = s.Place(ctx, "old", p.ID, p.ProductionID, in)
		require.NoError(t, err)
	}
	for _, table := range []string{"hosting_projects", "hosting_components", "hosting_environments"} {
		require.True(t, registry.Tables[table].Captured())
	}
	require.False(t, registry.Tables["hosting_placements"].Captured())
	pgscratch.MustExec(t, s.DB, `
INSERT INTO hosting_projects(id,tenant_id,slug,name,revision,created_by,created_at)
 SELECT 'new-'||id,'new',slug,name,revision,created_by,created_at FROM hosting_projects WHERE tenant_id='old';
INSERT INTO hosting_environments(id,tenant_id,project_id,slug,name,kind,branch,expires_at,created_at)
 SELECT 'new-'||id,'new','new-'||project_id,slug,name,kind,branch,expires_at,created_at FROM hosting_environments WHERE tenant_id='old';
INSERT INTO hosting_components(id,tenant_id,project_id,kind,slug,name)
 SELECT 'new-'||id,'new','new-'||project_id,kind,slug,name FROM hosting_components WHERE tenant_id='old';`)
	env, err := s.Environment(ctx, "new", "shop", "production")
	require.NoError(t, err)
	require.Len(t, env.Components, 3)
	for _, c := range env.Components {
		require.Equal(t, "missing", c.Placement)
	}
	box, db, web := env.Components[0], env.Components[1], env.Components[2]
	place := func(in Placement, want error, kind string) {
		t.Helper()
		in.Revision = env.Project.Revision
		out, err := s.Place(ctx, "new", env.Project.ID, env.ID, in)
		require.ErrorIs(t, err, want)
		if err == nil {
			require.Equal(t, in.ComponentID, out.ComponentID)
			require.Equal(t, kind, out.Kind)
			env.Project.Revision++
			require.Equal(t, env.Project.Revision, out.Revision)
		}
	}
	place(Placement{ComponentID: box.ID[4:], SandboxID: "jobs"}, ErrNotFound, "")
	place(Placement{ComponentID: "missing", SandboxID: "jobs"}, ErrNotFound, "")
	place(Placement{ComponentID: db.ID, ServiceID: "cache"}, ErrInvalid, "")
	place(Placement{ComponentID: box.ID, ServiceID: "new-db"}, ErrInvalid, "")
	place(Placement{ComponentID: db.ID, SandboxID: "dev"}, ErrInvalid, "")
	place(Placement{ComponentID: box.ID, SandboxID: "jobs", Name: "Rename"}, ErrConflict, "")
	place(Placement{ComponentID: box.ID, SandboxID: "jobs"}, nil, "worker")
	place(Placement{ComponentID: box.ID, SandboxID: "spare"}, ErrConflict, "")
	place(Placement{ComponentID: db.ID, ServiceID: "new-db"}, nil, "postgres")
	place(Placement{ComponentID: web.ID, SandboxID: "dev", Slug: "web", Name: "Web"}, nil, "sandbox")
	restored, err := s.Environment(ctx, "new", "shop", "production")
	require.NoError(t, err)
	require.Len(t, restored.Components, 3)
	for i, kind := range []string{"worker", "postgres", "sandbox"} {
		require.Equal(t, env.Components[i].ID, restored.Components[i].ID)
		require.Equal(t, env.Components[i].Slug, restored.Components[i].Slug)
		require.Equal(t, kind, restored.Components[i].Kind)
		require.Equal(t, "placed", restored.Components[i].Placement)
	}
	require.Equal(t, "jobs", restored.Components[0].SandboxID)
	require.Equal(t, "new-db", restored.Components[1].ServiceID)
	require.Equal(t, "dev", restored.Components[2].SandboxID)
	require.Nil(t, restored.Components[2].App)
}
