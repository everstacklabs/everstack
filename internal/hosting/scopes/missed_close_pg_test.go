package scopes

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type closedRow struct {
	From      time.Time  `db:"valid_from"`
	Verified  time.Time  `db:"verified_through"`
	Until     *time.Time `db:"valid_until"`
	Uncertain bool       `db:"uncertain"`
}

func (f *fixture) placementRow(placement string) closedRow {
	f.t.Helper()
	var out []closedRow
	require.NoError(f.t, f.db.Select(&out, `SELECT valid_from,verified_through,valid_until,uncertain
 FROM hosting_placement_intervals WHERE placement_id=$1`, placement))
	require.Len(f.t, out, 1)
	return out[0]
}

func (f *fixture) targetRow(sandbox string) closedRow {
	f.t.Helper()
	var out []closedRow
	require.NoError(f.t, f.db.Select(&out, `SELECT valid_from,verified_through,valid_until,uncertain
 FROM hosting_app_target_intervals WHERE sandbox_id=$1 ORDER BY valid_from LIMIT 1`, sandbox))
	require.Len(f.t, out, 1)
	return out[0]
}

// missed runs one machine update with the machine trigger off, as a
// swallowed close error would leave it.
func (f *fixture) missed(update string, args ...any) time.Time {
	f.t.Helper()
	f.exec(`ALTER TABLE sandbox_instances DISABLE TRIGGER hosting_intervals_machine`)
	f.exec(update, args...)
	f.exec(`ALTER TABLE sandbox_instances ENABLE TRIGGER hosting_intervals_machine`)
	var at time.Time
	require.NoError(f.t, f.db.Get(&at, `SELECT now()`))
	return at
}

// requireNoBridge: once a close was missed, no later close may produce
// certain history past the last verified point.
func requireNoBridge(t *testing.T, row closedRow, verified time.Time, missedAt time.Time) {
	t.Helper()
	require.NotNil(t, row.Until)
	require.True(t, row.Uncertain, "a close after a missed close is uncertain")
	require.WithinDuration(t, verified, *row.Until, time.Millisecond)
	require.True(t, row.Until.Before(missedAt), "history must end before the missed event at %s, got %s", missedAt, row.Until)
}

// Security M1: a missed owner or incarnation close followed by any later
// close never records the other owner's or incarnation's time as certain.
func TestMissedCloseThenLaterClose(t *testing.T) {
	for _, tc := range []struct {
		name string
		// miss is the machine change whose close is lost.
		miss string
		// later is the next event that closes the interval.
		later func(f *fixture, placement string)
		// reconciled advances verified_through before the miss.
		reconciled bool
	}{
		{name: "owner then placement delete", miss: `UPDATE sandbox_instances SET instance_id='someone-else' WHERE id='m'`,
			later: func(f *fixture, p string) { f.exec(`DELETE FROM hosting_placements WHERE placement_id=$1`, p) }},
		{name: "owner then component cascade", miss: `UPDATE sandbox_instances SET instance_id='someone-else' WHERE id='m'`,
			later: func(f *fixture, _ string) { f.exec(`DELETE FROM hosting_components WHERE id='aweb'`) }, reconciled: true},
		{name: "owner then project cascade", miss: `UPDATE sandbox_instances SET instance_id='someone-else' WHERE id='m'`,
			later: func(f *fixture, _ string) { f.exec(`DELETE FROM hosting_projects WHERE id='ap'`) }},
		{name: "owner then termination", miss: `UPDATE sandbox_instances SET instance_id='someone-else' WHERE id='m'`,
			later: func(f *fixture, _ string) {
				f.exec(`UPDATE sandbox_instances SET desired_state='terminated' WHERE id='m'`)
			}, reconciled: true},
		{name: "owner then hard delete", miss: `UPDATE sandbox_instances SET instance_id='someone-else' WHERE id='m'`,
			later: func(f *fixture, _ string) { f.exec(`DELETE FROM sandbox_instances WHERE id='m'`) }},
		{name: "incarnation then placement delete", miss: `UPDATE sandbox_instances SET workspace_incarnation='inc-2' WHERE id='m'`,
			later: func(f *fixture, p string) { f.exec(`DELETE FROM hosting_placements WHERE placement_id=$1`, p) }, reconciled: true},
		{name: "incarnation then owner change", miss: `UPDATE sandbox_instances SET workspace_incarnation='inc-2' WHERE id='m'`,
			later: func(f *fixture, _ string) {
				f.exec(`UPDATE sandbox_instances SET instance_id='someone-else' WHERE id='m'`)
			}},
		{name: "incarnation then hard delete", miss: `UPDATE sandbox_instances SET workspace_incarnation='inc-2' WHERE id='m'`,
			later: func(f *fixture, _ string) { f.exec(`DELETE FROM sandbox_instances WHERE id='m'`) }, reconciled: true},
		{name: "destroyed then placement delete", miss: `UPDATE sandbox_instances SET destroyed_at=now() WHERE id='m'`,
			later: func(f *fixture, p string) { f.exec(`DELETE FROM hosting_placements WHERE placement_id=$1`, p) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, "missed")
			f.stack(tenantA, "a")
			f.machine("m", tenantA)
			f.app("m", tenantA, "web-a")
			f.release("r1", "web-a")
			f.promote("web-a", "r1", "m")
			p := f.place(tenantA, "ap", "aprod", "aweb", "app", "m")
			if tc.reconciled {
				time.Sleep(20 * time.Millisecond)
				_, err := f.service(tenantA).Reconcile(t.Context(), tenantA)
				require.NoError(t, err)
			}
			verified := f.placementRow(p).Verified
			targetVerified := f.targetRow("m").Verified
			if tc.reconciled {
				require.True(t, verified.After(f.placementRow(p).From))
			}
			missedAt := f.missed(tc.miss)
			time.Sleep(30 * time.Millisecond)
			tc.later(f, p)
			requireNoBridge(t, f.placementRow(p), verified, missedAt)
			// The target pool on the same machine follows the same rule, on
			// whichever event closed it.
			if tc.name != "owner then placement delete" && tc.name != "incarnation then placement delete" &&
				tc.name != "destroyed then placement delete" && tc.name != "owner then component cascade" && tc.name != "owner then project cascade" {
				requireNoBridge(t, f.targetRow("m"), targetVerified, missedAt)
			}
		})
	}
}

// A promotion after a missed owner change closes the old pool at its last
// verified point, not at the promotion.
func TestMissedCloseThenPromotion(t *testing.T) {
	f := newFixture(t, "missed_promote")
	f.machine("m", tenantA)
	f.machine("n", tenantA)
	f.app("m", tenantA, "web-a")
	f.release("r1", "web-a")
	f.release("r2", "web-a")
	f.promote("web-a", "r1", "n")
	verified := f.targetRow("n").Verified
	missedAt := f.missed(`UPDATE sandbox_instances SET instance_id='someone-else' WHERE id='n'`)
	time.Sleep(30 * time.Millisecond)
	f.promote("web-a", "r2", "m")
	requireNoBridge(t, f.targetRow("n"), verified, missedAt)
}

// Without a missed close, every close is observed and certain, including a
// hard delete, whose cascades then find nothing open.
func TestLiveClosesStayCertain(t *testing.T) {
	f := newFixture(t, "live_close")
	f.stack(tenantA, "a")
	f.machine("m", tenantA)
	f.machine("k", tenantA)
	f.app("m", tenantA, "web-a")
	f.release("r1", "web-a")
	f.promote("web-a", "r1", "m")
	p := f.place(tenantA, "ap", "aprod", "aweb", "app", "m")
	f.component(tenantA, "ap", "aweb2", "app", "web2")
	q := f.place(tenantA, "ap", "aprod", "aweb2", "app", "k")
	time.Sleep(20 * time.Millisecond)
	f.exec(`DELETE FROM hosting_placements WHERE placement_id=$1`, q)
	f.exec(`DELETE FROM sandbox_instances WHERE id='m'`)
	for _, row := range []closedRow{f.placementRow(p), f.placementRow(q), f.targetRow("m")} {
		require.NotNil(t, row.Until)
		require.False(t, row.Uncertain)
		require.True(t, row.Until.After(row.From))
	}
	f.consistent(tenantA)
}

// Security L2: a trigger's wait on the machine lock gives up within its own
// lock_timeout, well before a statement timeout, and the write commits
// without history instead of failing.
func TestTriggerLockWaitNeverFailsTheWrite(t *testing.T) {
	f := newFixture(t, "lock_wait")
	f.stack(tenantA, "a")
	f.machine("m", tenantA)
	holder := f.db.MustBegin()
	defer holder.Rollback()
	holder.MustExec(`SELECT pg_advisory_xact_lock($1,hashtext('m'))`, LockClass)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	tx, err := f.db.BeginTxx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `SET LOCAL statement_timeout='2s'`)
	require.NoError(t, err)
	id := uuid.NewString()
	start := time.Now()
	_, err = tx.ExecContext(ctx, `INSERT INTO hosting_placements(tenant_id,project_id,environment_id,component_id,kind,sandbox_id,incarnation,placement_id)
 VALUES($1,'ap','aprod','aweb','app','m','inc-1',$2)`, tenantA, id)
	require.NoError(t, err)
	require.Less(t, time.Since(start), 1500*time.Millisecond)
	// The caller's own lock_timeout is untouched after the trigger returns.
	var lt string
	require.NoError(t, tx.GetContext(ctx, &lt, `SHOW lock_timeout`))
	require.Equal(t, "0", lt)
	require.NoError(t, tx.Commit())
	require.Empty(t, f.intervals(id))

	require.NoError(t, holder.Rollback())
	pass, err := f.service(tenantA).Reconcile(t.Context(), tenantA)
	require.NoError(t, err)
	require.Equal(t, map[string]int{CauseOpenMissed: 1}, pass.Causes)
	f.consistent(tenantA)
}

// Security recheck R1: a placement or target close that was missed is not
// rescued by a later machine event. The machine is still live for the same
// tenant and incarnation, but the row is gone, so the interval closes at its
// last verified point, uncertain, never at the machine event.
func TestMissedParentCloseThenMachineEvent(t *testing.T) {
	events := map[string]string{
		"destroy":        `UPDATE sandbox_instances SET destroyed_at=now() WHERE id='m'`,
		"re-incarnate":   `UPDATE sandbox_instances SET workspace_incarnation='inc-2' WHERE id='m'`,
		"hard delete":    `DELETE FROM sandbox_instances WHERE id='m'`,
		"owner change":   `UPDATE sandbox_instances SET instance_id='someone-else' WHERE id='m'`,
		"terminate":      `UPDATE sandbox_instances SET desired_state='terminated' WHERE id='m'`,
		"lifecycle stop": `UPDATE sandbox_instances SET lifecycle_state='terminated' WHERE id='m'`,
	}
	for name, event := range events {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "missed_parent")
			f.stack(tenantA, "a")
			f.machine("m", tenantA)
			f.app("m", tenantA, "web-a")
			f.release("r1", "web-a")
			f.promote("web-a", "r1", "m")
			p := f.place(tenantA, "ap", "aprod", "aweb", "app", "m")
			placementVerified := f.placementRow(p).Verified
			targetVerified := f.targetRow("m").Verified

			// Both row closes are lost, as a timed-out close would leave them.
			f.exec(`ALTER TABLE hosting_placements DISABLE TRIGGER hosting_intervals_placement`)
			f.exec(`ALTER TABLE sandbox_app_targets DISABLE TRIGGER hosting_intervals_target`)
			f.exec(`DELETE FROM hosting_components WHERE id='aweb'`)
			f.unpublish("m", tenantA)
			f.exec(`ALTER TABLE hosting_placements ENABLE TRIGGER hosting_intervals_placement`)
			f.exec(`ALTER TABLE sandbox_app_targets ENABLE TRIGGER hosting_intervals_target`)
			var removedAt time.Time
			require.NoError(t, f.db.Get(&removedAt, `SELECT now()`))
			time.Sleep(30 * time.Millisecond)

			f.exec(event)
			requireNoBridge(t, f.placementRow(p), placementVerified, removedAt)
			requireNoBridge(t, f.targetRow("m"), targetVerified, removedAt)
		})
	}
}

// The retention sweep can use the partial valid_until indexes.
func TestSweepUsesExpiryIndexes(t *testing.T) {
	f := newFixture(t, "sweep_index")
	tx := f.db.MustBegin()
	defer tx.Rollback()
	tx.MustExec(`SET LOCAL enable_seqscan=off`)
	for table, index := range map[string]string{
		"hosting_placement_intervals":  "hosting_intervals_expiry",
		"hosting_app_target_intervals": "hosting_targets_expiry",
	} {
		var plan []string
		require.NoError(t, tx.Select(&plan, `EXPLAIN DELETE FROM `+table+` WHERE ctid IN (
 SELECT ctid FROM `+table+` WHERE valid_until<now()-make_interval(days=>90) LIMIT 1000 FOR UPDATE SKIP LOCKED)`))
		require.Contains(t, strings.Join(plan, "\n"), index, table)
	}
}
