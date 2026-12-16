package projects

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVolumePurgeBlocksNewMounts(t *testing.T) {
	s, _, _ := groupingFixture(t)
	ctx := t.Context()
	// Even a previously unused volume needs a fence for the whole purge.
	release, err := s.LockVolumeDelete(ctx, "one", "disk")
	require.NoError(t, err)
	defer release()
	for _, ids := range [][]string{{"disk"}, {"other", "disk"}, {""}} {
		require.ErrorIs(t, s.CheckVolumeMounts(ctx, nil, "one", "new-machine", ids), errAccessUnavailable)
		tx, err := s.DB.BeginTx(ctx, nil)
		require.NoError(t, err)
		require.ErrorIs(t, s.CheckVolumeMounts(ctx, tx, "one", "new-machine", ids), errAccessUnavailable)
		require.NoError(t, tx.Rollback())
	}
	require.NoError(t, s.CheckVolumeMounts(ctx, nil, "one", "new-machine", []string{"other"}))
	require.NoError(t, s.CheckVolumeMounts(ctx, nil, "two", "new-machine", []string{"disk"}))
	release()
	for _, ids := range [][]string{{"disk"}, {""}} {
		tx, err := s.DB.BeginTx(ctx, nil)
		require.NoError(t, err)
		require.NoError(t, s.CheckVolumeMounts(ctx, tx, "one", "new-machine", ids))
		unlock, err := s.LockVolumeDelete(ctx, "one", "disk")
		if unlock != nil {
			unlock()
		}
		require.ErrorIs(t, err, errAccessUnavailable)
		require.NoError(t, tx.Rollback())
	}
	unlock, err := s.LockVolumeDelete(ctx, "one", "disk")
	require.NoError(t, err)
	unlock()
}
