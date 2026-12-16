package apps

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func (f *pushFixture) status(t *testing.T) Deployment {
	t.Helper()
	d, err := f.deploymentStatus(t.Context(), f.tenant, f.id)
	require.NoError(t, err)
	return d
}

func (f *pushFixture) admit(t *testing.T, tip string) string {
	t.Helper()
	f.observe(t, tip)
	require.NoError(t, f.admitNextPush(t.Context(), f.DB, f.tenant))
	d := f.status(t)
	require.NotEmpty(t, d.Pending)
	require.Equal(t, 1, f.count(t, countInFlight))
	return d.Pending
}

func TestPGPushAdmissionAndSupersession(t *testing.T) {
	f := newPushFixture(t)
	saved := f.enable(t)
	first := f.admit(t, strings.Repeat("b", 40))
	require.Equal(t, saved.Active, f.status(t).Active)
	require.Equal(t, 2, f.count(t, countHistory))
	f.observe(t, strings.Repeat("c", 40))
	f.observe(t, strings.Repeat("d", 40))
	require.ErrorIs(t, f.admitNextPush(t.Context(), f.DB, f.tenant), sql.ErrNoRows)
	require.Equal(t, first, f.status(t).Pending)
	require.Equal(t, 1, f.count(t, countWaiting))
	require.Equal(t, 1, f.count(t, countInFlight))
	require.Equal(t, 2, f.count(t, countHistory))
	req := deployment()
	req.Port = 3001
	_, err := f.Deploy(f.ctx, f.tenant, f.id, req)
	require.ErrorIs(t, err, ErrBusy)
	off := false
	_, err = f.PutPushSettings(f.ctx, f.tenant, f.id, PushChange{Enabled: &off, Revision: &saved.Revision})
	require.NoError(t, err)
	require.Equal(t, first, f.status(t).Pending)
	require.Zero(t, f.count(t, countWaiting))
}

func TestPGPushStormDuringManualBuild(t *testing.T) {
	f := newPushFixture(t)
	saved := f.enable(t)
	g := f.runtime()
	req := deployment()
	req.Port = 3001
	d, err := f.Deploy(f.ctx, f.tenant, f.id, req)
	require.NoError(t, err)
	j, err := f.claim(t.Context())
	require.NoError(t, err)
	require.Equal(t, d.Pending, j.Key)
	require.Nil(t, j.Config.Push)
	g.onBuild = func() {
		require.Equal(t, "building", f.releaseState(t, j.Key))
		f.observe(t, strings.Repeat("c", 40))
		ref := f.remote.requests[len(f.remote.requests)-1].Ref
		for range 1000 {
			f.WakePush(t.Context(), ref, uuid.NewString())
		}
		f.observe(t, strings.Repeat("d", 40))
		require.Equal(t, saved.Active, f.status(t).Active)
		require.Equal(t, d.Pending, f.status(t).Pending)
		require.Equal(t, 2, f.count(t, countHistory))
		require.Equal(t, 1, f.count(t, countWaiting))
		require.Equal(t, 0, f.count(t, countInFlight))
		require.ErrorIs(t, f.admitNextPush(t.Context(), f.DB, f.tenant), sql.ErrNoRows)
	}
	f.process(t.Context(), j)
	require.Equal(t, j.Key, f.status(t).Active)
	require.Equal(t, 2, f.count(t, countHistory))
	require.Equal(t, 1, f.count(t, countWaiting+" AND sha=repeat('d',40)"))
	require.NoError(t, f.admitNextPush(t.Context(), f.DB, f.tenant))
	require.Equal(t, 1, f.count(t, countInFlight+" AND sha=repeat('d',40)"))
	require.Equal(t, 3, f.count(t, countHistory))
}

func TestPGPushOwnerBecomingAdminStaysApproved(t *testing.T) {
	f := newPushFixture(t)
	f.enable(t)
	f.observe(t, strings.Repeat("b", 40))
	f.platform.Exec(t, "UPDATE everstack.organization_members SET role='admin' WHERE organization_id=$1 AND user_id=$2", f.org, f.user)
	require.NoError(t, f.admitNextPush(t.Context(), f.DB, f.tenant))
	f.runtime()
	j := f.claimPush(t)
	f.process(t.Context(), j)
	require.Equal(t, j.Key, f.status(t).Active)
	require.Zero(t, f.count(t, countEvents+" AND transition='revoked'"))
}
