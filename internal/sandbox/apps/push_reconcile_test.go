package apps

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/github"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func (f *pushFixture) forceCheck(t *testing.T) pushCheck {
	t.Helper()
	_, err := f.DB.Exec("UPDATE hosting_push_sources SET next_check_at=now() WHERE tenant_id=$1", f.tenant)
	require.NoError(t, err)
	check, err := f.duePush(t.Context(), f.DB, f.tenant)
	require.NoError(t, err)
	return check
}

func (f *pushFixture) observe(t *testing.T, sha string) {
	t.Helper()
	f.remote.setTip(sha)
	require.NoError(t, f.checkPush(t.Context(), f.DB, f.forceCheck(t)))
}

func (f *pushFixture) count(t *testing.T, sql string) int {
	t.Helper()
	var count int
	require.NoError(t, f.DB.Get(&count, sql, f.tenant))
	return count
}

const countWaiting = "SELECT count(*) FROM hosting_push_runs WHERE tenant_id=$1 AND state='waiting'"
const countInFlight = "SELECT count(*) FROM hosting_push_runs WHERE tenant_id=$1 AND state='in_flight'"
const countRuns = "SELECT count(*) FROM hosting_push_runs WHERE tenant_id=$1"
const countHistory = "SELECT count(*) FROM sandbox_app_releases r JOIN sandbox_apps a ON a.label=r.app_label WHERE a.tenant_id=$1"
const countEvents = "SELECT count(*) FROM hosting_push_events WHERE tenant_id=$1"

func TestPGPushReconcileTipAndRace(t *testing.T) {
	f := newPushFixture(t)
	saved := f.enable(t)
	f.observe(t, sha)
	require.Equal(t, 0, f.count(t, countRuns))
	ref := github.PushRef{TenantKey: f.org, AppID: 22, InstallationID: 601, RepositoryID: 30, Branch: "main"}
	for _, wrong := range []func(*github.PushRef){
		func(r *github.PushRef) { r.Branch = "Main" },
		func(r *github.PushRef) { r.InstallationID++ },
		func(r *github.PushRef) { r.RepositoryID++ },
		func(r *github.PushRef) { r.AppID++ },
		func(r *github.PushRef) { r.TenantKey = "another" },
	} {
		other := ref
		wrong(&other)
		f.WakePush(t.Context(), other, uuid.NewString())
	}
	var at time.Time
	require.NoError(t, f.DB.Get(&at, "SELECT next_check_at FROM hosting_push_sources WHERE tenant_id=$1", f.tenant))
	require.Greater(t, time.Until(at), 45*time.Second)
	delivery := uuid.NewString()
	f.WakePush(t.Context(), ref, delivery)
	require.NoError(t, f.DB.Get(&at, "SELECT next_check_at FROM hosting_push_sources WHERE tenant_id=$1", f.tenant))
	require.Less(t, time.Until(at), 6*time.Second)
	_, err := f.DB.Exec("UPDATE hosting_push_sources SET next_check_at=now() WHERE tenant_id=$1", f.tenant)
	require.NoError(t, err)
	type outcome struct {
		check pushCheck
		err   error
	}
	done := make(chan outcome, 2)
	for range 2 {
		go func() { c, e := f.duePush(t.Context(), f.DB, f.tenant); done <- outcome{c, e} }()
	}
	a, b := <-done, <-done
	if a.err != nil {
		a, b = b, a
	}
	require.NoError(t, a.err)
	require.ErrorIs(t, b.err, sql.ErrNoRows)
	require.Equal(t, delivery, a.check.src.Delivery)
	// Replica A lost its session while calling GitHub. Even if it acquires
	// another connection it cannot apply an answer older than B's check.
	tip := strings.Repeat("b", 40)
	f.observe(t, tip)
	f.remote.setTip(strings.Repeat("c", 40))
	require.NoError(t, f.checkPush(t.Context(), f.DB, a.check))
	f.observe(t, tip)
	require.Equal(t, 1, f.count(t, countRuns))
	require.Equal(t, 1, f.count(t, countWaiting))
	f.observe(t, "")
	f.observe(t, "")
	require.Zero(t, f.count(t, countWaiting))
	require.Equal(t, 1, f.count(t, countEvents+" AND transition='branch_deleted'"))
	f.observe(t, tip)
	require.Equal(t, 1, f.count(t, countWaiting))
	f.observe(t, sha)
	require.Zero(t, f.count(t, countWaiting))
	require.Equal(t, 1, f.count(t, countHistory))
	// Check in progress while the user replaces their approval.
	old := f.forceCheck(t)
	_, err = f.PutPushSettings(f.ctx, f.tenant, f.id, pushChange(saved))
	require.NoError(t, err)
	f.remote.setTip(tip)
	require.NoError(t, f.checkPush(t.Context(), f.DB, old))
	require.Zero(t, f.count(t, countWaiting))
}

func TestPGPushSweepRechecksPolicy(t *testing.T) {
	f := newPushFixture(t)
	f.enable(t)
	f.remote.private = true
	tip := strings.Repeat("b", 40)
	f.observe(t, tip)
	require.Empty(t, f.count(t, countWaiting))
	require.Equal(t, 1, f.count(t, countEvents+" AND reason='private_repo_denied'"))
	f.platform.Exec(t, "UPDATE everstack.organizations SET plan_tier='pro' WHERE id=$1", f.org)
	f.observe(t, tip)
	require.Equal(t, 1, f.count(t, countWaiting))
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "off")
	f.observe(t, strings.Repeat("c", 40))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM hosting_push_rules WHERE tenant_id=$1 AND enabled AND revision=1"))
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "shadow")
	f.platform.Exec(t, "DELETE FROM everstack.organization_members WHERE organization_id=$1 AND user_id=$2", f.org, f.user)
	f.observe(t, tip)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM hosting_push_rules WHERE tenant_id=$1 AND NOT enabled AND revision=2"))
	require.Zero(t, f.count(t, countWaiting))
	require.Equal(t, 1, f.count(t, countEvents+" AND transition='revoked'"))
	_, err := f.duePush(t.Context(), f.DB, f.tenant)
	require.True(t, errors.Is(err, sql.ErrNoRows))
}

func TestPGPushElectedSweep(t *testing.T) {
	f := newPushFixture(t)
	f.enable(t)
	tip := strings.Repeat("e", 40)
	f.remote.setTip(tip)
	before := len(f.remote.requests)
	// No webhook. Start two real loops at the same due time with independent
	// advisory lock sessions. One leader must find and admit the new tip.
	_, err := f.DB.Exec("UPDATE hosting_push_sources SET next_check_at=now() WHERE tenant_id=$1", f.tenant)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	var replicas sync.WaitGroup
	defer func() { cancel(); replicas.Wait() }()
	for range 2 {
		replicas.Go(func() { f.runPushReconciler(ctx) })
	}
	require.Eventually(t, func() bool {
		var pending bool
		return f.DB.Get(&pending, "SELECT pending_release IS NOT NULL FROM sandbox_apps WHERE tenant_id=$1 AND sandbox_id=$2", f.tenant, f.id) == nil && pending
	}, 15*time.Second, 50*time.Millisecond)
	cancel()
	replicas.Wait()
	require.Equal(t, 1, f.count(t, countInFlight+" AND sha=repeat('e',40)"))
	require.Equal(t, 1, f.count(t, countEvents+" AND transition='waiting' AND trigger_kind='timer'"))
	require.Equal(t, 1, f.count(t, countEvents+" AND transition='admitted'"))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM hosting_push_sources WHERE tenant_id=$1
 AND next_check_at-last_check_at BETWEEN interval '59 seconds' AND interval '61 seconds'`))
	require.Len(t, f.remote.requests, before+2)
	// Cancellation during history pruning can close the leader's connection.
	// Wait for PostgreSQL to finish releasing its session lock. This statement
	// releases its own lock at commit, so the next replica must win normally.
	handoff, stop := context.WithTimeout(t.Context(), 2*time.Second)
	defer stop()
	_, err = f.DB.ExecContext(handoff, "SELECT pg_advisory_xact_lock(hashtext($1))", pushLeaderLock)
	require.NoError(t, err)
	lead := f.keepLead(t.Context(), nil, pushLeaderLock)
	require.NotNil(t, lead)
	defer releaseLead(lead, pushLeaderLock)
	require.Nil(t, f.keepLead(t.Context(), nil, pushLeaderLock))
}
