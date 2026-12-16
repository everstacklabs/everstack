package apps

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/stretchr/testify/require"
)

func TestPGPreviewRollout(t *testing.T) {
	ctx := t.Context()
	s := previewService(t)
	d := publishPort(t, s, "t", "main")
	job, err := s.claimPreview(ctx)
	require.NoError(t, err)
	require.NoError(t, s.finishPreview(ctx, job, []byte("image"), []byte("icon")))
	require.Equal(t, []byte("image"), s.PreviewImage(ctx, "t", "main", d.Active, false))
	delete(s.Projects.Instances, "t")
	t.Run("existing", func(t *testing.T) {
		yes := true
		d.Healthy = &yes
		require.Nil(t, s.PreviewStatus(ctx, "t", "main", d))
		require.Empty(t, s.PreviewImage(ctx, "t", "main", d.Active, true))
	})
	publishPort(t, s, "t", "replica")
	t.Run("claims", func(t *testing.T) {
		_, err := s.claimPreview(ctx)
		require.ErrorIs(t, err, sql.ErrNoRows)
	})
	publishPort(t, s, "x", "other")
	x, err := s.claimPreview(ctx)
	require.NoError(t, err)
	require.Equal(t, "x", x.tenant)
	delete(s.Projects.Instances, "x")
	s.Dialer = nil
	s.DB = nil
	_, err = s.dialPreview(ctx, x)
	require.ErrorIs(t, err, ErrChanged)
	_, _, err = s.capturePreview(ctx, x)
	require.ErrorIs(t, err, ErrUnavailable)
	require.ErrorIs(t, s.finishPreview(ctx, x, []byte("no"), nil), ErrChanged)
}

func TestPGWorkerRollout(t *testing.T) {
	s, g := setup(t)
	enableProjects(t, s)
	ctx := t.Context()
	s.Runtime = &workerGuest{guest: g}
	_, err := s.Deploy(ctx, "t", "main", workerRequest())
	require.NoError(t, err)
	delete(s.Projects.Instances, "t")
	_, err = s.Deploy(ctx, "t", "replica", workerRequest())
	require.ErrorIs(t, err, ErrInvalid)
	t.Run("queued", func(t *testing.T) {
		_, err := s.claim(ctx)
		require.ErrorIs(t, err, sql.ErrNoRows)
	})
	s.Projects.Instances["t"] = struct{}{}
	d := cycle(t, s)
	require.Equal(t, ReleaseLive, d.State)
	delete(s.Projects.Instances, "t")
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_apps SET next_check=now()`, `UPDATE sandbox_app_targets SET ready_until=now()+interval '5 seconds',next_probe=now()`)
	_, err = s.claim(ctx)
	require.ErrorIs(t, err, sql.ErrNoRows)
	_, err = s.nextProbe(ctx)
	require.ErrorIs(t, err, sql.ErrNoRows)
	targets, err := s.followTargets(ctx, "")
	require.NoError(t, err)
	require.Empty(t, targets)
	status, err := s.Status(ctx, "t", "main")
	require.NoError(t, err)
	require.Equal(t, Deployment{}, status)
	_, err = s.Release(ctx, "t", "main", d.Active)
	require.ErrorIs(t, err, sql.ErrNoRows)
	_, err = s.ReleaseLogs(ctx, "t", "main", d.Active, "")
	require.ErrorIs(t, err, sql.ErrNoRows)
	// Withdrawn workers must remain removable.
	require.NoError(t, s.Unpublish(ctx, "t", "main"))
}

func TestPGUnlistedPublicApp(t *testing.T) {
	ctx := t.Context()
	s, _ := setup(t)
	enableProjects(t, s)
	delete(s.Projects.Instances, "t")
	s.Projects.DB = nil
	pgscratch.MustExec(t, s.DB, "ALTER TABLE hosting_placements RENAME TO unavailable")
	d, err := s.Deploy(ctx, "t", "main", deployment())
	require.NoError(t, err)
	active := cycle(t, s)
	require.Equal(t, d.Pending, active.Active)
	raw, err := json.Marshal(active)
	require.NoError(t, err)
	require.NotContains(t, string(raw), `"worker"`)
	require.NotContains(t, string(raw), `"preview"`)
	target, err := s.Resolve(ctx, active.Label)
	require.NoError(t, err)
	require.Empty(t, target.HostingPlacementID)
}
