package apps

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
)

func TestPGProductionDatabaseKeepsServingLinks(t *testing.T) {
	s, g, _, pg, _ := withServices(t)
	ctx := t.Context()
	schema, err := os.ReadFile("../../database/migrations/sql/postgres/hosting_projects_20261216010000/up.sql")
	require.NoError(t, err)
	pgscratch.MustExec(t, s.DB, string(schema))
	schema, err = os.ReadFile("../../database/migrations/sql/postgres/hosting_overview_20261216081337/up.sql")
	require.NoError(t, err)
	pgscratch.MustExec(t, s.DB, string(schema))
	s.Projects = &projects.Store{Instances: projects.Instances{"t": {}}, DB: s.DB}
	vm := &linkVM{guest: g, links: map[string]ssh.Conn{}}
	s.Transport = vm
	startSupervisor(t, s)
	req := deployment()
	req.Source.Pool = []string{"replica"}
	req.Source.Minimum = 2
	req.Variables = &VariablePatch{Set: []VariableInput{serviceVariable(appservices.Postgres, pg.ID)}}
	d, err := s.Deploy(ctx, "t", "main", req)
	require.NoError(t, err)
	require.Equal(t, d.Pending, cycle(t, s).Active)
	primary := openDatabase(t, vm.link("main", d.Pending), appservices.Postgres)
	p, err := s.Projects.Create(ctx, "t", "owner", "shop", "Shop")
	require.NoError(t, err)
	in := projects.Placement{ServiceID: pg.ID, Name: "Store", Slug: "store", Revision: 1}
	_, err = s.Projects.Place(ctx, "t", p.ID, p.ProductionID, in)
	var review *projects.AutomationConflict
	require.ErrorAs(t, err, &review)
	require.Len(t, review.Automations, 1)
	require.Equal(t, "main", review.Automations[0].ID)
	in.AutomationFingerprint = review.Fingerprint
	_, err = s.Projects.Place(ctx, "t", p.ID, p.ProductionID, in)
	require.NoError(t, err)
	// A new user deployment must be authorized. The current release's
	// controller can still supply its immutable version to a replacement.
	v, err := s.Variables(ctx, "t", "main")
	require.NoError(t, err)
	req.Port = 3001
	req.Variables = &VariablePatch{Version: v.Version}
	_, err = s.Deploy(ctx, "t", "main", req)
	require.ErrorIs(t, err, projects.ErrForbidden)
	cycle(t, s)
	replica := openDatabase(t, vm.link("replica", d.Pending), appservices.Postgres)
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET workspace_run_id='new' WHERE id='replica'`)
	expectRevoked(t, replica)
	// Only the replica rebooted. Clearing the primary's unit would trigger
	// a second recovery and invalidate the stream under test.
	unit := "/evs-release-" + d.Pending + ".service"
	require.True(t, g.units["replica"+unit])
	delete(g.units, "replica"+unit)
	cycle(t, s)
	require.True(t, g.units["replica"+unit])
	openDatabase(t, vm.link("replica", d.Pending), appservices.Postgres)
	pingDatabase(t, primary)
}
