package projects

import (
	"encoding/json"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/stretchr/testify/require"
)

func TestPlacementTxScope(t *testing.T) {
	s, p, in := groupingFixture(t)
	ctx := t.Context()
	other, err := s.Create(ctx, "two", "me", "other", "Other")
	require.NoError(t, err)
	pgscratch.MustExec(t, s.DB, `
INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image)
 VALUES('foreign','foreign','one','two','firecracker','test');
INSERT INTO sandbox_app_services(id,tenant_id,name,kind,credential)
 VALUES('foreign','two','foreign','postgres','sealed');
INSERT INTO hosting_components(tenant_id,project_id,id,kind,slug,name)
 SELECT 'two',id,'foreign','sandbox','site','Site' FROM hosting_projects WHERE tenant_id='two'`)

	tx := s.DB.MustBegin()
	defer tx.Rollback()
	require.NoError(t, LockGroupingTx(ctx, tx, "one"))
	_, err = s.CreateTx(ctx, tx, "one", "me", "apps", "Reserved")
	require.ErrorIs(t, err, ErrInvalid)
	for _, id := range []string{other.ID, "missing"} {
		_, err = s.EditTx(ctx, tx, "one", id, p.Revision)
		require.ErrorIs(t, err, ErrNotFound)
	}
	edit, err := s.EditTx(ctx, tx, "one", p.ID, p.Revision)
	require.NoError(t, err)
	for _, env := range []string{other.ProductionID, "missing"} {
		_, err = s.PlaceTx(ctx, tx, "one", &edit, env, in)
		require.ErrorIs(t, err, ErrNotFound)
		require.ErrorIs(t, s.RemoveTx(ctx, tx, "one", &edit, env, "foreign", Removal{}), ErrNotFound)
	}
	for _, id := range []string{"foreign", "missing"} {
		for _, resource := range []Placement{
			{SandboxID: id, Name: "Site", Slug: "site"},
			{ServiceID: id, Name: "Data", Slug: "data"},
			{SandboxID: in.SandboxID, ComponentID: id},
		} {
			out, err := s.PlaceTx(ctx, tx, "one", &edit, p.ProductionID, resource)
			require.ErrorIs(t, err, ErrNotFound)
			require.Empty(t, out)
		}
		require.ErrorIs(t, s.RemoveTx(ctx, tx, "one", &edit, p.ProductionID, id, Removal{}), ErrNotFound)
	}
	_, err = s.PlaceTx(ctx, tx, "two", &edit, p.ProductionID, in)
	require.ErrorIs(t, err, ErrNotFound)
	_, err = s.PlaceTx(ctx, tx, "one", &p, p.ProductionID, in)
	require.ErrorIs(t, err, ErrNotFound)
	require.NoError(t, tx.Rollback())

	placed, err := s.Place(ctx, "one", p.ID, p.ProductionID, in)
	require.NoError(t, err)
	wire, err := json.Marshal(placed)
	require.NoError(t, err)
	require.JSONEq(t, `{"component_id":"`+placed.ComponentID+`","kind":"sandbox","revision":2}`, string(wire))
}

func TestPlacementTxRacesStandaloneEdit(t *testing.T) {
	s, p, in := groupingFixture(t)
	ctx := t.Context()
	pgscratch.MustExec(t, s.DB, `INSERT INTO sandbox_app_services(id,tenant_id,name,kind,credential)
 VALUES('store','one','store','postgres','sealed')`)
	tx := s.DB.MustBegin()
	defer tx.Rollback()
	require.NoError(t, LockGroupingTx(ctx, tx, "one"))
	edit, err := s.EditTx(ctx, tx, "one", p.ID, p.Revision)
	require.NoError(t, err)
	results := make(chan error, 1)
	go func() {
		_, err := s.Rename(ctx, "one", p.ID, p.Revision, "racer", "Racer")
		results <- err
	}()
	web, err := s.PlaceTx(ctx, tx, "one", &edit, p.ProductionID, in)
	require.NoError(t, err)
	data, err := s.PlaceTx(ctx, tx, "one", &edit, p.ProductionID, Placement{ServiceID: "store", Name: "Store", Slug: "store"})
	require.NoError(t, err)
	require.Equal(t, p.Revision+1, web.Revision)
	require.Equal(t, web.Revision, data.Revision)
	require.NoError(t, tx.Commit())
	require.ErrorIs(t, <-results, ErrChanged)

	// The removal, its audit event and the second revision bump must all
	// disappear together when the caller aborts.
	tx = s.DB.MustBegin()
	defer tx.Rollback()
	require.NoError(t, LockGroupingTx(ctx, tx, "one"))
	err = s.RemoveTx(ctx, tx, "one", &edit, p.ProductionID, web.ComponentID, Removal{})
	require.ErrorIs(t, err, ErrNotFound)
	next, err := s.EditTx(ctx, tx, "one", p.ID, edit.Revision)
	require.NoError(t, err)
	require.NoError(t, s.RemoveTx(ctx, tx, "one", &next, p.ProductionID, web.ComponentID, Removal{}))
	const audit = `SELECT count(*) FROM hosting_activity WHERE tenant_id='one' AND project_id=$1 AND placement_id=$2 AND action='resource_removed'`
	var events int
	require.NoError(t, tx.Get(&events, audit, p.ID, web.PlacementID))
	require.Equal(t, 1, events)
	require.NoError(t, tx.Rollback())
	require.NoError(t, s.DB.Get(&events, audit, p.ID, web.PlacementID))
	require.Zero(t, events)
	env, err := s.Environment(ctx, "one", p.Slug, "production")
	require.NoError(t, err)
	require.Equal(t, edit.Revision, env.Project.Revision)
	require.Len(t, env.Components, 2)
}
