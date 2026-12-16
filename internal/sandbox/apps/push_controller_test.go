package apps

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/github"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/stretchr/testify/require"
)

// Record the exact ref. Only a manual deployment should need to resolve main.
type pushGuest struct {
	*guest
	billing            error
	pauseDuring        string
	occupied, mismatch bool
	onBuild            func()
	fetched            []string
	calls              []string
}

func (g *pushGuest) RequireSandboxBilling(string) error { return g.billing }
func (g *pushGuest) ExecBySandboxID(ctx context.Context, id string, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	g.calls = append(g.calls, id)
	line := strings.Join(req.Command, " ")
	if g.pauseDuring != "" && strings.Contains(line, g.pauseDuring) {
		return nil, sandbox.ErrTenantPaused
	}
	if strings.Contains(line, "github_git fetch") {
		ref := req.Command[len(req.Command)-1]
		g.fetched = append(g.fetched, ref)
		if ref == "main" {
			return g.guest.ExecBySandboxID(ctx, id, req)
		}
		if g.mismatch {
			ref = sha
		}
		return &sandbox.ExecResult{Stdout: ref + "\n"}, nil
	}
	if g.occupied && strings.Contains(line, "s.bind(") {
		return &sandbox.ExecResult{ExitCode: 1}, nil
	}
	if g.onBuild != nil && strings.Contains(line, "npm ci") {
		g.onBuild()
	}
	return g.guest.ExecBySandboxID(ctx, id, req)
}

func (f *pushFixture) runtime() *pushGuest {
	g := &pushGuest{guest: f.guest}
	f.Runtime = g
	return g
}

func (f *pushFixture) claimPush(t *testing.T) job {
	t.Helper()
	_, err := f.DB.Exec(`UPDATE sandbox_apps SET next_check=now() WHERE tenant_id=$1 AND sandbox_id=$2`, f.tenant, f.id)
	require.NoError(t, err)
	j, err := f.claim(t.Context())
	require.NoError(t, err)
	require.Equal(t, f.tenant, j.Tenant)
	require.True(t, j.Pending)
	require.NotNil(t, j.Config.Push)
	return j
}

func (f *pushFixture) lastEvent(t *testing.T, key string) PushOutcome {
	t.Helper()
	var e PushOutcome
	err := f.DB.Get(&e, `SELECT transition,reason,attempt,sha FROM hosting_push_events
 WHERE tenant_id=$1 AND release_id=$2 ORDER BY occurred_at DESC LIMIT 1`, f.tenant, key)
	require.NoError(t, err)
	return e
}

func (f *pushFixture) releaseState(t *testing.T, key string) string {
	t.Helper()
	var state string
	require.NoError(t, f.DB.Get(&state, `SELECT r.state FROM sandbox_app_releases r JOIN sandbox_apps a ON r.app_label=a.label
 WHERE a.tenant_id=$1 AND a.sandbox_id=$2 AND r.id=$3`, f.tenant, f.id, key))
	return state
}

func TestPGPushControllerLatestWins(t *testing.T) {
	f := newPushFixture(t)
	g := f.runtime()
	saved := f.enable(t)
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	first := f.admit(t, a)
	j := f.claimPush(t)
	started := make(chan struct{})
	resume := make(chan struct{})
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	g.onBuild = func() {
		close(started)
		select {
		case <-resume:
		case <-ctx.Done():
		}
	}
	go func() { defer close(done); f.process(ctx, j) }()
	select {
	case <-started:
	case <-done:
		t.Fatalf("build never started: %+v", f.lastEvent(t, first))
	case <-time.After(5 * time.Second):
		t.Fatal("build timed out")
	}
	f.observe(t, b)
	require.Equal(t, first, f.status(t).Pending)
	require.Equal(t, saved.Active, f.status(t).Active)
	require.Equal(t, 1, f.count(t, countWaiting))
	require.ErrorIs(t, f.admitNextPush(ctx, f.DB, f.tenant), sql.ErrNoRows)
	require.Equal(t, 2, f.count(t, countHistory))
	close(resume)
	<-done
	g.onBuild = nil
	require.Equal(t, pushSuperseded, f.lastEvent(t, first).Reason)
	require.Equal(t, "failed", f.releaseState(t, first))
	require.False(t, g.units[f.id+"/evs-release-"+first+".service"])
	require.Equal(t, saved.Active, f.status(t).Active)
	require.Empty(t, f.status(t).Pending)
	require.True(t, g.units[f.id+"/evs-release-"+saved.Active+".service"])
	require.NoError(t, f.admitNextPush(ctx, f.DB, f.tenant))
	j = f.claimPush(t)
	f.process(ctx, j)
	require.Equal(t, "served", f.lastEvent(t, j.Key).Transition)
	require.Equal(t, j.Key, f.status(t).Active)
	require.Equal(t, 3001, f.status(t).Port)
	require.Equal(t, []string{a, b}, g.fetched)
	require.Equal(t, 1, f.count(t, countRuns+" AND state='served'"))
	require.Zero(t, f.count(t, countInFlight))
	require.Empty(t, f.status(t).Pending)
	// Even ambiguous completion cannot undo a committed swap.
	require.ErrorIs(t, f.finishPush(ctx, j, pushPolicyUnavailable), ErrChanged)
	require.True(t, g.units[f.id+"/evs-release-"+j.Key+".service"])
	next := f.admit(t, a)
	f.process(ctx, f.claimPush(t))
	require.Equal(t, next, f.status(t).Active)
	require.Equal(t, 3000, f.status(t).Port)
	require.Equal(t, []string{a, b, a}, g.fetched)
}

type busyGitHub struct{ *pushRemote }

func (g busyGitHub) OpenPushRepository(ctx context.Context, q github.PushLookup) (github.PushHead, error) {
	h, err := g.pushRemote.OpenPushRepository(ctx, q)
	h.Access = &github.RepositoryAccess{}
	return h, err
}

func TestPGPushRetryBudget(t *testing.T) {
	f := newPushFixture(t)
	g := f.runtime()
	saved := f.enable(t)
	tip := strings.Repeat("b", 40)
	key := f.admit(t, tip)
	f.platform.Exec(t, "UPDATE everstack.organizations SET plan_tier='pro' WHERE id=$1", f.org)
	f.Push.GitHub = busyGitHub{f.remote}
	g.checkoutErr = sandbox.ErrGitCheckoutBusy
	f.process(t.Context(), f.claimPush(t))
	require.Equal(t, pushBusy, f.lastEvent(t, key).Reason)
	require.Equal(t, 1, f.lastEvent(t, key).Attempt)
	require.Equal(t, key, f.status(t).Pending)
	require.Equal(t, "queued", f.releaseState(t, key))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM sandbox_apps WHERE tenant_id=$1 AND lease IS NULL AND next_check>now()`))
	f.Push.GitHub = f.remote
	g.billing = sandbox.ErrTenantPaused
	f.process(t.Context(), f.claimPush(t))
	require.Equal(t, pushPaused, f.lastEvent(t, key).Reason)
	require.Equal(t, 2, f.lastEvent(t, key).Attempt)
	require.Equal(t, key, f.status(t).Pending)
	require.Equal(t, saved.Active, f.status(t).Active)
	g.billing = nil
	f.process(t.Context(), f.claimPush(t))
	require.Equal(t, "served", f.lastEvent(t, key).Transition)
	require.Equal(t, 3, f.lastEvent(t, key).Attempt)
	require.Equal(t, key, f.status(t).Active)
	require.Equal(t, 2, f.count(t, countHistory))
	next := strings.Repeat("d", 40)
	key2 := f.admit(t, next)
	g.billing = sandbox.ErrTenantPaused
	for i := 1; i <= maxPushAttempts; i++ {
		f.process(t.Context(), f.claimPush(t))
		event := f.lastEvent(t, key2)
		require.Equal(t, i, event.Attempt)
		if i < maxPushAttempts {
			require.Equal(t, pushPaused, event.Reason)
			require.Equal(t, key2, f.status(t).Pending)
		}
		f.observe(t, next)
	}
	require.Equal(t, pushExhausted, f.lastEvent(t, key2).Reason)
	require.Equal(t, "failed", f.releaseState(t, key2))
	require.Equal(t, key, f.status(t).Active)
	require.Empty(t, f.status(t).Pending)
	require.Equal(t, 3, f.count(t, countHistory))
	require.Zero(t, f.count(t, countWaiting))
}

func TestPushFailureTypes(t *testing.T) {
	require.Equal(t, pushBilling, reasonFor(sandbox.ErrSandboxBillingRequired))
	require.Equal(t, pushPaused, reasonFor(sandbox.ErrTenantPaused))
	require.Equal(t, pushBusy, reasonFor(sandbox.ErrGitCheckoutBusy))
	require.NotEqual(t, pushBusy, reasonFor(errors.New(sandbox.ErrGitCheckoutBusy.Error())))
	for i := range 10 {
		delay := nextPushDelay(i)
		require.GreaterOrEqual(t, delay, 15*time.Second)
		require.LessOrEqual(t, delay, 5*time.Minute)
	}
}

func TestPGPushPauseAfterPreflight(t *testing.T) {
	f := newPushFixture(t)
	g := f.runtime()
	saved := f.enable(t)
	key := f.admit(t, strings.Repeat("e", 40))
	for i, command := range []string{"github_git fetch", "npm ci", "s.bind(", "systemd-run"} {
		g.pauseDuring = command
		j := f.claimPush(t)
		f.process(t.Context(), j)
		last := f.lastEvent(t, key)
		require.Equal(t, pushPaused, last.Reason, command)
		require.Equal(t, i+1, last.Attempt)
		require.Equal(t, key, f.status(t).Pending)
		require.Equal(t, saved.Active, f.status(t).Active)
	}
	g.pauseDuring = ""
	f.process(t.Context(), f.claimPush(t))
	require.Equal(t, key, f.status(t).Active)
	require.Equal(t, 5, f.lastEvent(t, key).Attempt)
	require.Equal(t, 2, f.count(t, countHistory))
}
