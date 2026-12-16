package projects

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/stretchr/testify/require"
)

func TestProjectsIsolationAndRevisions(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	pgscratch.MustExec(t, s.DB, `
INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,lifecycle_state)
 VALUES ('sb-one','a','two','one','firecracker','img','running'),('sb-two','b','two','','firecracker','img','running');
INSERT INTO sandbox_app_services(id,tenant_id,name,kind,credential)
 VALUES ('db-one','one','store','postgres','DO_NOT_RETURN'), ('db-two','two','cache','redis','DO_NOT_RETURN');`)
	ps := map[string]Project{}
	placed := map[string]Placed{}
	for _, tenant := range []string{"one", "two"} {
		p, err := s.Create(ctx, tenant, "user", "shop-"+tenant, "Shop")
		require.NoError(t, err)
		require.EqualValues(t, 1, p.Revision)
		env, err := s.Environment(ctx, tenant, p.Slug, "production")
		require.NoError(t, err)
		require.Equal(t, p, env.Project)
		require.Empty(t, env.Components)
		_, err = s.Create(ctx, tenant, "user", p.Slug, "Duplicate")
		require.ErrorIs(t, err, ErrConflict)
		inv, err := s.Unplaced(ctx, tenant, "")
		require.NoError(t, err)
		require.Len(t, inv.Resources, 2)
		require.Equal(t, "sb-"+tenant, inv.Resources[0].ID)
		require.Equal(t, "db-"+tenant, inv.Resources[1].ID)
		sb, err := s.Place(ctx, tenant, p.ID, p.ProductionID, Placement{Revision: 1, Name: "Web", Slug: "web", SandboxID: "sb-" + tenant})
		require.NoError(t, err)
		require.Equal(t, "sandbox", sb.Kind)
		placed[tenant] = sb
		_, err = s.Place(ctx, tenant, p.ID, p.ProductionID, Placement{Revision: 1, Name: "DB", Slug: "db", ServiceID: "db-" + tenant})
		require.ErrorIs(t, err, ErrChanged)
		db, err := s.Place(ctx, tenant, p.ID, p.ProductionID, Placement{Revision: 2, Name: "DB", Slug: "db", ServiceID: "db-" + tenant})
		require.NoError(t, err)
		require.Equal(t, map[string]string{"one": "postgres", "two": "redis"}[tenant], db.Kind)
		_, err = s.Place(ctx, tenant, p.ID, p.ProductionID, Placement{Revision: 3, Name: "Again", Slug: "again", SandboxID: "sb-" + tenant})
		require.ErrorIs(t, err, ErrConflict)
		p, err = s.Rename(ctx, tenant, p.ID, 3, "", "Renamed")
		require.NoError(t, err)
		require.Equal(t, "Renamed", p.Name)
		require.Equal(t, "shop-"+tenant, p.Slug)
		ps[tenant] = p
	}
	for _, tenant := range []string{"one", "two"} {
		other := map[string]string{"one": "two", "two": "one"}[tenant]
		p, q := ps[tenant], ps[other]
		for _, foreign := range []string{other, "unknown"} {
			f := ps[foreign]
			component := placed[foreign].ComponentID
			if foreign == "unknown" {
				f.ID = "missing"
				f.Slug = "missing"
				f.ProductionID = "missing"
				component = "missing"
			}
			_, err := s.Environment(ctx, tenant, f.Slug, "production")
			require.ErrorIs(t, err, ErrNotFound)
			_, err = s.Rename(ctx, tenant, f.ID, 4, "", "X")
			require.ErrorIs(t, err, ErrNotFound)
			require.ErrorIs(t, s.Delete(ctx, tenant, f.ID, Removal{Revision: 4}), ErrNotFound)
			for _, target := range []struct{ project, environment, sb, db string }{
				{p.ID, p.ProductionID, "sb-" + foreign, ""},
				{p.ID, p.ProductionID, "", "db-" + foreign},
				{p.ID, f.ProductionID, "sb-" + tenant, ""},
				{f.ID, f.ProductionID, "sb-" + tenant, ""},
			} {
				_, err = s.Place(ctx, tenant, target.project, target.environment, Placement{Revision: 4, Name: "Test", Slug: "test", SandboxID: target.sb, ServiceID: target.db})
				require.ErrorIs(t, err, ErrNotFound)
				_, err = s.Remove(ctx, tenant, target.project, target.environment, component, Removal{Revision: 4})
				require.ErrorIs(t, err, ErrNotFound)
			}
		}
		list, err := s.List(ctx, tenant, "")
		require.NoError(t, err)
		require.Equal(t, []Project{p}, list.Projects)
		inv, err := s.Unplaced(ctx, tenant, "")
		require.NoError(t, err)
		require.Empty(t, inv.Resources)
		env, err := s.Environment(ctx, tenant, p.Slug, "production")
		require.NoError(t, err)
		require.Len(t, env.Components, 2)
		data, err := json.Marshal(env)
		require.NoError(t, err)
		for _, hidden := range []string{"DO_NOT_RETURN", q.ID, q.ProductionID, "sb-" + other, "db-" + other} {
			require.NotContains(t, string(data), hidden)
		}
		_, err = s.Remove(ctx, tenant, p.ID, p.ProductionID, placed[tenant].ComponentID, Removal{Revision: 3})
		require.ErrorIs(t, err, ErrChanged)
		require.ErrorIs(t, s.Delete(ctx, tenant, p.ID, Removal{Revision: 3}), ErrChanged)
		_, err = s.Rename(ctx, tenant, p.ID, 3, "", "Oops")
		require.ErrorIs(t, err, ErrChanged)
	}
	for tenant, p := range ps {
		p, err := s.Remove(ctx, tenant, p.ID, p.ProductionID, placed[tenant].ComponentID, Removal{Revision: 4})
		require.NoError(t, err)
		require.EqualValues(t, 5, p.Revision)
		inv, err := s.Unplaced(ctx, tenant, "")
		require.NoError(t, err)
		require.Len(t, inv.Resources, 1)
		require.NoError(t, s.Delete(ctx, tenant, p.ID, Removal{Revision: 5}))
		inv, err = s.Unplaced(ctx, tenant, "")
		require.NoError(t, err)
		require.Len(t, inv.Resources, 2)
		list, err := s.List(ctx, tenant, "")
		require.NoError(t, err)
		require.Empty(t, list.Projects)
	}
}

func TestConcurrentRenames(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	p, err := s.Create(ctx, "a", "me", "aa", "A")
	require.NoError(t, err)
	results := make(chan error, 2)
	for _, name := range []string{"BB", "CC"} {
		go func() {
			_, err := s.Rename(ctx, "a", p.ID, 1, strings.ToLower(name), name)
			results <- err
		}()
	}
	require.ElementsMatch(t, []error{nil, ErrChanged}, []error{<-results, <-results})
}

func TestConcurrentCreateLimit(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	_, err := s.DB.Exec(`INSERT INTO hosting_projects(id,tenant_id,slug,name,created_by)
SELECT 'p'||n,'one','p'||n,'Example','me' FROM generate_series(1,$1::int) n`, projectLimit-1)
	require.NoError(t, err)
	results := make(chan error, 2)
	start := make(chan struct{})
	for _, slug := range []string{"blue", "green"} {
		go func() {
			<-start
			_, err := s.Create(ctx, "one", "me", slug, slug)
			results <- err
		}()
	}
	close(start)
	require.ElementsMatch(t, []error{nil, ErrLimit}, []error{<-results, <-results})
	var count int
	require.NoError(t, s.DB.Get(&count, "SELECT count(*) FROM hosting_projects WHERE tenant_id='one'"))
	require.Equal(t, projectLimit, count)
	require.NoError(t, s.DB.Get(&count, "SELECT count(*) FROM hosting_environments WHERE tenant_id='one'"))
	require.Equal(t, 1, count)
	_, err = s.Create(ctx, "two", "me", "green", "Green")
	require.NoError(t, err)
}

func TestAvailableProjectSlug(t *testing.T) {
	for _, name := range []string{"Apps", "Databases", "Ü", "1 app", "a", strings.Repeat("x", 96)} {
		var taken []string
		for range projectLimit {
			slug := availableProjectSlug(name, taken)
			require.True(t, validProjectSlug(slug), slug)
			require.NotContains(t, taken, slug)
			taken = append(taken, slug)
		}
	}
}
