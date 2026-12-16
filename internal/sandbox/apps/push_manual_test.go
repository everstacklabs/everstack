package apps

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/stretchr/testify/require"
)

func TestPGPushManualAndUnpublish(t *testing.T) {
	f := newPushFixture(t)
	saved := f.enable(t)
	ctx := t.Context()
	req := deployment()
	req.Port = 3001
	manual, err := f.Deploy(f.ctx, f.tenant, f.id, req)
	require.NoError(t, err)
	f.observe(t, strings.Repeat("b", 40))
	m, err := f.claim(ctx)
	require.NoError(t, err)
	require.Equal(t, manual.Pending, m.Key)
	f.process(ctx, m)
	require.Equal(t, m.Key, f.status(t).Active)
	f.runtime()
	require.NoError(t, f.admitNextPush(ctx, f.DB, f.tenant))
	j := f.claimPush(t)
	require.Equal(t, 3000, j.Config.Port)
	require.NoError(t, f.Unpublish(f.ctx, f.tenant, f.id))
	require.Equal(t, j.Key, f.status(t).Pending)
	require.False(t, f.status(t).Published)
	require.Equal(t, "retired", f.releaseState(t, saved.Active))
	f.process(ctx, j)
	require.Empty(t, f.status(t).Pending)
	require.Equal(t, "failed", f.releaseState(t, j.Key))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM hosting_push_rules WHERE tenant_id=$1 AND NOT enabled AND revision=2"))
}

func TestPGPushSettingsChangeOrRollbackDisables(t *testing.T) {
	for _, test := range []string{"settings", "source", "rollback"} {
		t.Run(test, func(t *testing.T) {
			f := newPushFixture(t)
			initial := f.enable(t)
			req := deployment()
			req.Port = 3001
			switch test {
			case "settings":
				req.Source.Start = "npm run another"
			case "source":
				req.Source.Repo = "example/other"
			case "rollback":
				req.Source, req.Rollback = nil, initial.Active
			}
			_, err := f.Deploy(f.ctx, f.tenant, f.id, req)
			require.NoError(t, err)
			f.observe(t, strings.Repeat("b", 40))
			ctx := t.Context()
			m, err := f.claim(ctx)
			require.NoError(t, err)
			f.process(ctx, m)
			require.Equal(t, m.Key, f.status(t).Active)
			require.Zero(t, f.count(t, countWaiting))
			require.Equal(t, 1, f.count(t, countEvents+" AND transition='disabled' AND reason='settings_changed'"))
			require.ErrorIs(t, f.admitNextPush(ctx, f.DB, f.tenant), sql.ErrNoRows)
		})
	}
}

func TestPGPushBillingAndPortBlock(t *testing.T) {
	f := newPushFixture(t)
	g := f.runtime()
	initial := f.enable(t)
	ctx := t.Context()
	g.billing = sandbox.ErrSandboxBillingRequired
	tip := strings.Repeat("d", 40)
	f.observe(t, tip)
	advance := func() {
		_, err := f.DB.Exec(`UPDATE hosting_push_runs SET next_attempt_at=now() WHERE tenant_id=$1 AND state='waiting'`, f.tenant)
		require.NoError(t, err)
		require.NoError(t, f.admitNextPush(ctx, f.DB, f.tenant))
	}
	advance()
	advance()
	require.Equal(t, 1, f.count(t, countWaiting+" AND attempts=0 AND reason='billing_required'"))
	require.Equal(t, 1, f.count(t, countEvents+" AND reason='billing_required'"))
	g.billing, g.occupied = nil, true
	advance()
	require.Equal(t, 1, f.count(t, countWaiting+" AND attempts=1 AND reason='port_busy'"))
	require.Equal(t, 1, f.count(t, countHistory))
	g.occupied = false
	advance()
	j := f.claimPush(t)
	g.billing = sandbox.ErrSandboxBillingRequired
	f.process(ctx, j)
	require.Equal(t, pushBilling, f.lastEvent(t, j.Key).Reason)
	require.Equal(t, 2, f.lastEvent(t, j.Key).Attempt)
	f.process(ctx, f.claimPush(t))
	require.Equal(t, 2, f.lastEvent(t, j.Key).Attempt)
	require.Equal(t, initial.Active, f.status(t).Active)
	g.billing = nil
	f.process(ctx, f.claimPush(t))
	require.Equal(t, 3, f.lastEvent(t, j.Key).Attempt)
	require.Equal(t, j.Key, f.status(t).Active)
}

func TestPGPushTerminalFailuresKeepRoute(t *testing.T) {
	f := newPushFixture(t)
	g := f.runtime()
	saved := f.enable(t)
	ctx := t.Context()
	for i, reason := range []pushReason{pushSHAMismatch, pushBuildFailed, pushUnhealthy, pushExhausted, pushSuperseded} {
		tip := strings.Repeat(string(rune('a'+i)), 40)
		key := f.admit(t, tip)
		j := f.claimPush(t)
		g.mismatch = reason == pushSHAMismatch
		g.failBuild = reason == pushBuildFailed
		switch reason {
		case pushUnhealthy:
			// Recover a still-running candidate and fail its readiness probe.
			require.NoError(t, f.beginPushAttempt(ctx, &j))
			require.NoError(t, f.recordPhase(ctx, j, "start"))
			require.NoError(t, f.preparePushCheckout(ctx, &j))
			require.Empty(t, f.launch(ctx, &j, j.ID))
			_, err := f.DB.Exec(`UPDATE sandbox_apps SET lease_until=now()-interval '1 second'
 WHERE tenant_id=$1 AND sandbox_id=$2 AND lease=$3`, f.tenant, f.id, j.Lease)
			require.NoError(t, err)
			j = f.claimPush(t)
			g.broken[f.id] = true
		case pushExhausted:
			_, err := f.DB.Exec(`UPDATE hosting_push_runs SET attempts=1,retry_deadline=now()-interval '1 minute' WHERE tenant_id=$1 AND release_id=$2`, f.tenant, key)
			require.NoError(t, err)
		case pushSuperseded:
			g.onBuild = func() { f.remote.setTip("") }
		}
		f.process(ctx, j)
		g.broken[f.id] = false
		require.Equal(t, reason, f.lastEvent(t, key).Reason)
		require.Equal(t, "failed", f.releaseState(t, key))
		require.Equal(t, saved.Active, f.status(t).Active)
		require.True(t, g.units[f.id+"/evs-release-"+saved.Active+".service"])
		require.Empty(t, f.status(t).Pending)
		require.Equal(t, 1, f.count(t, `SELECT count(*) FROM sandbox_apps a JOIN sandbox_app_targets t
 ON t.release_id=a.active_release WHERE a.tenant_id=$1 AND a.published AND t.wanted AND t.sandbox_id=a.sandbox_id`))
	}
}
