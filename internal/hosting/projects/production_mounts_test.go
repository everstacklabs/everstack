package projects

import (
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/stretchr/testify/require"
)

func TestPurgeAllowsMachineWritesButRefusesPlacement(t *testing.T) {
	s, p, in := groupingFixture(t)
	pgscratch.MustExec(t, s.DB, `INSERT INTO sandbox_volume_mounts(sandbox_id,tenant_id,volume_id,mount_path) VALUES ('main','one','disk','/data')`)
	release, err := s.LockVolumeDelete(t.Context(), "one", "disk")
	require.NoError(t, err)
	defer release()
	// The simulated storage call is still outstanding. Ordinary machine
	// writers must be free to take their own row lock and even detach.
	_, err = s.DB.Exec(`SELECT id FROM sandbox_instances WHERE id='main' FOR UPDATE NOWAIT`)
	require.NoError(t, err)
	pgscratch.MustExec(t, s.DB, `DELETE FROM sandbox_volume_mounts WHERE sandbox_id='main'`)
	_, err = s.Place(t.Context(), "one", p.ID, p.ProductionID, in)
	require.ErrorIs(t, err, ErrBusy)
	release()
	_, err = s.Place(t.Context(), "one", p.ID, p.ProductionID, in)
	require.NoError(t, err)
}

func TestProductionRejectsSoleVolume(t *testing.T) {
	s, p, in := groupingFixture(t)
	pgscratch.MustExec(t, s.DB, `INSERT INTO sandbox_volume_mounts(sandbox_id,tenant_id,volume_id,mount_path) VALUES ('main','one','disk','/data')`)
	_, err := s.Place(t.Context(), "one", p.ID, p.ProductionID, in)
	require.EqualError(t, err, "Production apps can't use volumes yet. Unmount the volume first.")
}
