package projects

import (
	"context"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/stretchr/testify/require"
)

func groupingFixture(t *testing.T) (*Store, Project, Placement) {
	t.Helper()
	s := newStore(t)
	pgscratch.MustExec(t, s.DB, `INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,lifecycle_state,workspace_incarnation)
 VALUES('main','main','legacy','one','firecracker','test','running','inc-main');
 INSERT INTO sandbox_volumes(id,tenant_id,name) VALUES ('disk','one','Disk')`)
	p, err := s.Create(t.Context(), "one", "user", "sample", "Sample")
	require.NoError(t, err)
	return s, p, Placement{Revision: 1, Name: "Site", Slug: "site", SandboxID: "main"}
}

func TestGroupingLockTimeout(t *testing.T) {
	s, p, in := groupingFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 9*time.Second)
	defer cancel()
	block, err := s.DB.BeginTxx(ctx, nil)
	require.NoError(t, err)
	defer block.Rollback()
	_, err = block.ExecContext(ctx, lockDeployment, "one")
	require.NoError(t, err)
	_, err = s.Place(ctx, "one", p.ID, p.ProductionID, in)
	require.ErrorIs(t, err, ErrBusy)
	require.NoError(t, block.Rollback())
	tx, err := s.groupingTx(ctx, "one")
	require.NoError(t, err)
	defer tx.Rollback()
	var setting string
	require.NoError(t, tx.GetContext(ctx, &setting, `SHOW lock_timeout`))
	require.Equal(t, "5s", setting)
	require.NoError(t, tx.Rollback())
	_, err = s.Place(ctx, "one", p.ID, p.ProductionID, in)
	require.NoError(t, err)
}

func TestProductionPlacementBusyMachine(t *testing.T) {
	s, p, in := groupingFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	block, err := s.DB.BeginTxx(ctx, nil)
	require.NoError(t, err)
	defer block.Rollback()
	_, err = block.ExecContext(ctx, `SELECT id FROM sandbox_instances WHERE id='main' FOR UPDATE`)
	require.NoError(t, err)
	_, err = s.Place(ctx, "one", p.ID, p.ProductionID, in)
	require.ErrorIs(t, err, ErrBusy)
	_, err = s.Create(ctx, "one", "user", "other", "Other")
	require.NoError(t, err)
}
