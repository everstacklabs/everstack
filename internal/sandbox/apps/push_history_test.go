package apps

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestPGPushHistoryRetainsReleases(t *testing.T) {
	f := newPushFixture(t)
	g := f.runtime()
	ctx := t.Context()
	f.enable(t)
	rollback := f.admit(t, strings.Repeat("b", 40))
	f.process(ctx, f.claimPush(t))
	live := f.admit(t, strings.Repeat("c", 40))
	f.process(ctx, f.claimPush(t))
	require.Equal(t, "retired", f.releaseState(t, rollback))
	require.Equal(t, "live", f.releaseState(t, live))
	g.failBuild = true
	failed := f.admit(t, strings.Repeat("d", 40))
	f.process(ctx, f.claimPush(t))
	require.Equal(t, "failed", f.releaseState(t, failed))
	g.failBuild = false
	pending := f.admit(t, strings.Repeat("e", 40))
	f.observe(t, strings.Repeat("f", 40))
	_, err := f.DB.Exec(`UPDATE hosting_push_runs SET created_at=now()-interval '100 days' WHERE tenant_id=$1`, f.tenant)
	require.NoError(t, err)
	_, err = f.DB.Exec(`UPDATE hosting_push_events SET occurred_at=occurred_at-interval '100 days' WHERE tenant_id=$1`, f.tenant)
	require.NoError(t, err)
	const keptEvents = countEvents + " AND sha IN (repeat('b',40),repeat('c',40),repeat('e',40))"
	before := f.count(t, keptEvents)
	require.Equal(t, 3, f.count(t, keptEvents+" AND transition='waiting' AND release_id IS NULL"))
	require.NoError(t, f.prunePushHistory(ctx, f.DB, f.tenant))
	require.Equal(t, 2, f.count(t, countRuns+" AND state='served'"))
	require.Equal(t, 1, f.count(t, countInFlight))
	require.Equal(t, 1, f.count(t, countWaiting))
	require.Zero(t, f.count(t, countRuns+" AND state='failed'"))
	require.Zero(t, f.count(t, countEvents+" AND sha=repeat('d',40)"))
	require.Equal(t, before, f.count(t, keptEvents), "retain the entire run, including events before admission")
	require.Equal(t, 1, f.count(t, countEvents+" AND transition='enabled'"), "direct rollback link without a run")
	require.Equal(t, live, f.status(t).Active)
	require.Equal(t, pending, f.status(t).Pending)

	// Release history can drop an old rollback target. A placement cascade
	// can drop a run independently of the active release and its audit trail.
	_, err = f.DB.Exec(`DELETE FROM sandbox_app_releases l USING sandbox_apps a
 WHERE a.tenant_id=$1 AND a.label=l.app_label AND l.id=$2 AND l.state='retired'`, f.tenant, rollback)
	require.NoError(t, err)
	_, err = f.DB.Exec(`DELETE FROM hosting_push_runs WHERE tenant_id=$1 AND release_id=$2`, f.tenant, live)
	require.NoError(t, err)
	require.NoError(t, f.prunePushHistory(ctx, f.DB, f.tenant))
	require.Zero(t, f.count(t, countRuns+" AND state='served'"))
	require.Zero(t, f.count(t, countEvents+" AND sha=repeat('b',40)"))
	require.Equal(t, 1, f.count(t, countEvents+" AND sha=repeat('c',40) AND transition='waiting'"))
	require.Equal(t, 1, f.count(t, countEvents+" AND sha=repeat('c',40) AND transition='served'"))
	f.process(ctx, f.claimPush(t))
	require.Equal(t, pushSuperseded, f.lastEvent(t, pending).Reason)
	require.Equal(t, live, f.status(t).Active)
}

func TestPGPushHistoryCutoffsAndDeduplication(t *testing.T) {
	f := newPushFixture(t)
	g := f.runtime()
	f.enable(t)
	for _, letter := range []string{"a", "b", "c", "e"} {
		f.observe(t, strings.Repeat(letter, 40))
	}
	g.failBuild = true
	tip := strings.Repeat("d", 40)
	f.observe(t, tip)
	// Put the desired run first in both the primary and age indexes. A
	// streaming delete that updates its rule too early can skip A and B.
	for _, stmt := range []string{
		"UPDATE hosting_push_runs SET run_id=$2 WHERE tenant_id=$1 AND state='waiting'",
		"UPDATE hosting_push_events SET run_id=$2 WHERE tenant_id=$1 AND sha=repeat('d',40)",
		"UPDATE hosting_push_rules SET desired_run_id=$2 WHERE tenant_id=$1",
	} {
		_, err := f.DB.Exec(stmt, f.tenant, "00000000-0000-0000-0000-000000000001")
		require.NoError(t, err)
	}
	require.NoError(t, f.admitNextPush(t.Context(), f.DB, f.tenant))
	j := f.claimPush(t)
	f.process(t.Context(), j)
	require.Equal(t, "failed", f.releaseState(t, j.Key))
	// C waited for months but finished today. E finished 29 days ago.
	// A and D expired as runs, but their events are under 90 days old.
	_, err := f.DB.Exec(`UPDATE hosting_push_runs SET created_at=now()-
 CASE left(sha,1) WHEN 'e' THEN interval '29 days' WHEN 'd' THEN interval '120 days'
 ELSE interval '100 days' END WHERE tenant_id=$1`, f.tenant)
	require.NoError(t, err)
	_, err = f.DB.Exec(`UPDATE hosting_push_events SET occurred_at=occurred_at-
 CASE left(sha,1) WHEN 'a' THEN interval '89 days' WHEN 'b' THEN interval '91 days'
 WHEN 'd' THEN interval '31 days' WHEN 'e' THEN interval '29 days' ELSE interval '0 days' END
 WHERE tenant_id=$1 AND run_id IS NOT NULL`, f.tenant)
	require.NoError(t, err)
	require.Equal(t, 5, f.count(t, countRuns))
	require.NoError(t, f.prunePushHistory(t.Context(), f.DB, f.tenant))
	var remaining []string
	require.NoError(t, f.DB.Select(&remaining, `SELECT left(u.sha,1)||':'||u.state
 FROM hosting_push_runs u WHERE u.tenant_id=$1 ORDER BY u.sha`, f.tenant))
	require.Equal(t, []string{"c:superseded", "e:superseded"}, remaining)
	require.Equal(t, 2, f.count(t, countEvents+" AND sha=repeat('a',40)"))
	require.Zero(t, f.count(t, countEvents+" AND sha=repeat('b',40)"))
	require.Equal(t, 1, f.count(t, countEvents+" AND sha=repeat('d',40) AND transition='failed'"))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM hosting_push_rules WHERE tenant_id=$1
 AND desired_run_id IS NULL AND last_tip=repeat('d',40)`))
	f.observe(t, tip)
	require.Zero(t, f.count(t, countWaiting), "pruning must not retry a failed tip")
}

func TestPGPushHistoryBatchesAndIsolation(t *testing.T) {
	f := newPushFixture(t)
	ctx := t.Context()
	sibling := uuid.NewString()
	other := f.addInstance(t, f.org, sibling, "other")
	saved := f.enable(t)
	initial, err := f.GetPushSettings(other, sibling, "other")
	require.NoError(t, err)
	change := pushChange(initial)
	change.Branch = "sibling"
	_, err = f.PutPushSettings(other, sibling, "other", change)
	require.NoError(t, err)
	off := false
	_, err = f.PutPushSettings(f.ctx, f.tenant, f.id, PushChange{Enabled: &off, Revision: &saved.Revision})
	require.NoError(t, err)

	// Each old run has one expired event. The sibling is also eligible.
	for tenant, n := range map[string]int{f.tenant: pushHistoryBatch + 2, sibling: 2} {
		_, err = f.DB.Exec(`WITH old AS (
 INSERT INTO hosting_push_runs (tenant_id,rule_id,rule_revision,sha,state,expected_active_id,created_at)
 SELECT r.tenant_id,r.rule_id,r.revision,repeat('b',40),'failed',r.approved_release_id,now()-interval '100 days'
 FROM hosting_push_rules r CROSS JOIN generate_series(1,$2::int) WHERE r.tenant_id=$1
 RETURNING run_id,rule_id
)
 INSERT INTO hosting_push_events (tenant_id,project_id,environment_id,placement_id,sandbox_id,incarnation,app_label,
 actor_id,approver_id,trigger_kind,branch,rule_id,rule_revision,run_id,transition,occurred_at)
 SELECT r.tenant_id,r.project_id,r.environment_id,r.placement_id,r.sandbox_id,r.incarnation,r.app_label,
 'github_push',r.enabled_by,'reconciler','main',r.rule_id,r.revision,o.run_id,'failed',now()-interval '100 days'
 FROM old o JOIN hosting_push_rules r ON r.tenant_id=$1 AND r.rule_id=o.rule_id`, tenant, n)
		require.NoError(t, err)
	}
	snapshot := f.snapshot(t, sibling)
	const expiredEvents = countEvents + " AND transition='failed'"
	assertRemaining := func(n int) {
		t.Helper()
		require.Equal(t, n, f.count(t, countRuns))
		require.Equal(t, n, f.count(t, expiredEvents))
		require.Equal(t, snapshot, f.snapshot(t, sibling))
		t.Logf("remaining expired runs and events per table: %d, sibling unchanged", n)
	}
	assertRemaining(pushHistoryBatch + 2)
	locked, err := f.DB.Beginx()
	require.NoError(t, err)
	defer locked.Rollback()
	_, err = locked.Exec(`SELECT u.run_id FROM hosting_push_runs u
 JOIN hosting_push_events e ON e.tenant_id=$1 AND e.run_id=u.run_id
 WHERE u.tenant_id=$1 ORDER BY u.run_id LIMIT 1 FOR UPDATE OF u,e`, f.tenant)
	require.NoError(t, err)
	require.NoError(t, f.prunePushHistory(ctx, f.DB, f.tenant))
	assertRemaining(2)
	require.NoError(t, f.prunePushHistory(ctx, f.DB, f.tenant))
	assertRemaining(1)
	require.NoError(t, locked.Rollback())

	// The elected loop must also collect a tenant with no enabled rules.
	// Unlisted instances cannot be collected, even by a direct call.
	f.CanaryTenant = f.tenant
	require.NoError(t, f.prunePushHistory(ctx, f.DB, sibling))
	assertRemaining(1)
	run, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.runPushReconciler(run)
	}()
	defer func() { cancel(); <-done }()
	require.Eventually(t, func() bool {
		var n int
		return f.DB.Get(&n, expiredEvents, f.tenant) == nil && n == 0
	}, 10*time.Second, 50*time.Millisecond)
	assertRemaining(0)
	require.Equal(t, 1, f.count(t, countEvents+" AND transition='disabled'"))
}
