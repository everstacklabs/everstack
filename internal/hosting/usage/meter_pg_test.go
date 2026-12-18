package usage

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

// Exercise the real writer savepoint, with deterministic historical cuts
// rather than sleeps around subsecond or month boundaries.
type timedMembership struct {
	l  *Ledger
	at time.Time
}

func (m *timedMembership) ChangeTx(ctx context.Context, tx *sqlx.Tx, _ time.Time, c projects.MembershipChange) error {
	return m.l.ChangeTx(ctx, tx, m.at, c)
}

func (f *fixture) clock(at time.Time) *timedMembership {
	m := &timedMembership{l: f.ledger, at: at}
	f.store.Membership = []projects.MembershipHook{m}
	return m
}

func (f *fixture) total(t *testing.T, tenant, metric string) int64 {
	t.Helper()
	return f.count(t, `SELECT COALESCE(sum(quantity),0) FROM hosting_usage_entries WHERE tenant_id=$1 AND metric=$2`, tenant, metric)
}

func TestPGShortCloseUsesPinAndLeavesSettlementAlone(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	start := time.Date(2026, time.December, 8, 5, 30, 0, 1473000, time.UTC)
	end := start.Add(5500 * time.Millisecond)
	f.clock(start.Add(-time.Minute))
	f.machine(t, "one", "short", start)
	p, _ := f.place(t, "one", "short", "brief")
	// The actual size is Small but the saved billing ceiling is lower.
	f.exec(t, `UPDATE sandbox_instances SET config=config||'{"metered":{"cpu_limit":0.25,"memory_mb":512}}'::jsonb WHERE id='short'`)
	m := &sandbox.SandboxManager{}
	m.SetDBForTest(f.db)
	sandbox.SetAllocationObserver(m, f.ledger)
	require.Zero(t, f.count(t, `SELECT count(*) FROM hosting_usage_allocations`))
	before, err := m.TenantComputeSnapshot(ctx, f.db, []string{"legacy"}, end)
	require.NoError(t, err)
	require.EqualValues(t, 6, before.ActiveSeconds)
	for range 2 {
		require.NoError(t, m.CloseMissingCompute(ctx, "short", "gone", start, end))
	}
	after, err := m.TenantComputeSnapshot(ctx, f.db, []string{"legacy"}, end.Add(time.Hour))
	require.NoError(t, err)
	require.Equal(t, before.TotalMicros, after.TotalMicros)
	require.Equal(t, before.Seconds, after.Seconds)
	require.Zero(t, after.ActiveSeconds)
	require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM sandbox_usage_records WHERE tenant_id='legacy'`))
	require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM billing_usage_records WHERE tenant_id='legacy' AND metric_type='sandbox.compute_seconds'`))
	// The hook made no synchronous database writes. Replaying a proof must
	// not create a second contribution or require a live machine.
	pending, _ := f.ledger.queues["one"].page()
	require.Len(t, pending, 1)
	require.Equal(t, "one", pending[0].InstanceID)
	require.Equal(t, "legacy", pending[0].MeterTenantID)
	require.Equal(t, "inc-short", pending[0].Incarnation)
	f.ledger.ObserveAllocation(pending[0])
	f.sweep(t, "one", end.Add(time.Second))
	f.ledger.ObserveAllocation(pending[0])
	f.sweep(t, "one", end.Add(time.Minute))
	require.Equal(t, after.TotalMicros, f.total(t, "one", "compute.sandbox_charge"))
	require.Equal(t, after.Seconds, f.total(t, "one", "compute"))
	require.EqualValues(t, 6000, f.total(t, "one", "compute.cpu"))
	require.EqualValues(t, 6144, f.total(t, "one", "compute.memory"))
	require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM hosting_usage_allocations WHERE usage_record_id IS NOT NULL`))
	require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM billing_usage_records`))
	r, err := f.ledger.read(reader(t, "one", "member"), "one", Query{ProjectID: p.ID}, end.Add(time.Minute))
	require.NoError(t, err)
	require.Equal(t, "0", metric(t, r, "copies.current").Quantity)
	require.Equal(t, "1", metric(t, r, "copies.peak").Quantity)
	require.Equal(t, "small", metric(t, r, "compute").Dimension)
	require.Equal(t, "measured", metric(t, r, "compute.sandbox_charge").Quality)
	require.Nil(t, metric(t, r, "compute.sandbox_charge").EstimateMicros)
}

func TestPGMoveDeletionAndIncarnation(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	start := time.Date(2026, time.December, 11, 0, 0, 0, 987000000, time.UTC)
	membership := f.clock(start)
	f.machine(t, "one", "move", start)
	first, a := f.place(t, "one", "move", "east")
	membership.at = start.Add(1200 * time.Millisecond)
	_, err := f.store.Remove(ctx, "one", first.ID, first.ProductionID, a.ComponentID, projects.Removal{Revision: a.Revision})
	require.NoError(t, err)
	second, b := f.place(t, "one", "move", "west")
	f.sweep(t, "one", start.Add(5300*time.Millisecond))
	require.EqualValues(t, 2, f.count(t, `SELECT sum(quantity) FROM hosting_usage_entries WHERE tenant_id='one' AND project_id=$1 AND metric='compute'`, first.ID))
	require.EqualValues(t, 4, f.count(t, `SELECT sum(quantity) FROM hosting_usage_entries WHERE tenant_id='one' AND project_id=$1 AND metric='compute'`, second.ID))
	require.EqualValues(t, 111, f.total(t, "one", "compute.sandbox_charge"))
	membership.at = start.Add(5400 * time.Millisecond)
	require.NoError(t, f.store.Delete(ctx, "one", second.ID, projects.Removal{Revision: b.Revision}))
	f.sweep(t, "one", start.Add(8800*time.Millisecond))
	require.EqualValues(t, 6, f.total(t, "one", "compute"))
	// A recycled ID and the same raw billing alias must not carry authority
	// over the earlier incarnation, even when the instance slug is reused.
	f.exec(t, `UPDATE sandbox_instances SET workspace_incarnation='replacement',instance_id='two',
		billing_started_at=$1 WHERE id='move'`, start.Add(9*time.Second))
	membership.at = start.Add(9 * time.Second)
	p, _ := f.place(t, "two", "move", "west")
	for _, tenant := range []string{"one", "two"} {
		f.sweep(t, tenant, start.Add(11*time.Second))
	}
	require.EqualValues(t, 6, f.total(t, "one", "compute"))
	require.EqualValues(t, 2, f.total(t, "two", "compute"))
	_, err = f.ledger.read(reader(t, "one", "owner"), "one", Query{ProjectID: second.ID}, start)
	require.ErrorIs(t, err, projects.ErrNotFound)
	_, err = f.ledger.read(reader(t, "two", "owner"), "two", Query{ProjectID: first.ID}, start)
	require.ErrorIs(t, err, projects.ErrNotFound)
	_, err = f.ledger.read(reader(t, "two", "owner"), "two", Query{ProjectID: p.ID, ComponentID: a.ComponentID}, start)
	require.ErrorIs(t, err, projects.ErrNotFound)
	r, err := f.ledger.read(reader(t, "one", "member"), "one", Query{ProjectID: first.ID}, start)
	require.NoError(t, err)
	require.Empty(t, r.Rows)
	r, err = f.ledger.read(reader(t, "one", "owner"), "one", Query{ProjectID: first.ID, ComponentID: a.ComponentID}, start)
	require.NoError(t, err)
	require.Equal(t, "2", metric(t, r, "compute").Quantity)
	require.EqualValues(t, 0, f.count(t, `SELECT count(*) FROM hosting_usage_bindings WHERE tenant_id='one' AND valid_until IS NULL`))
}

func TestPGReplicaPromotionUnpublishAndSleep(t *testing.T) {
	f := newFixture(t)
	start := time.Date(2026, time.December, 11, 0, 0, 0, 0, time.UTC)
	membership := f.clock(start)
	for _, id := range []string{"web", "peer", "asleep", "pending"} {
		f.machine(t, "one", id, start)
	}
	f.exec(t, `UPDATE sandbox_instances SET billing_started_at=NULL,lifecycle_state='sleeping' WHERE id='asleep'`)
	f.exec(t, `INSERT INTO sandbox_apps(sandbox_id,tenant_id,incarnation,run_id,label,port,health_path,keep_running,published,revision)
		VALUES('web','one','inc-web','run-web','web-app',3000,'/',true,false,1)`)
	p, _ := f.place(t, "one", "web", "replicas")
	f.exec(t, `INSERT INTO sandbox_app_releases(id,app_label,spec,state) VALUES
		('serving','web-app','{}','live'),
		('building','web-app','{"Machines":[{"ID":"pending","Incarnation":"inc-pending"}]}','building');
		UPDATE sandbox_apps SET published=true,active_release='serving',pending_release='building';
		INSERT INTO sandbox_app_targets(sandbox_id,release_id,incarnation,position,wanted) VALUES
		('web','serving','inc-web',0,true),('peer','serving','inc-peer',1,false),('asleep','serving','inc-asleep',2,true)`)
	notify := func(kind projects.MembershipKind) {
		tx, err := f.db.BeginTxx(t.Context(), nil)
		require.NoError(t, err)
		defer tx.Rollback()
		f.store.AppMembershipTx(t.Context(), tx, "one", "web-app", kind)
		require.NoError(t, tx.Commit())
	}
	membership.at = start.Add(2 * time.Second)
	notify(projects.MembershipPromoted)
	notify(projects.MembershipPromoted)
	f.sweep(t, "one", start.Add(6*time.Second))
	require.EqualValues(t, 10, f.total(t, "one", "compute"))
	require.EqualValues(t, 3, f.count(t, `SELECT count(*) FROM hosting_usage_bindings WHERE valid_until IS NULL`))
	f.exec(t, `UPDATE sandbox_apps SET published=false,active_release=NULL,pending_release=NULL`)
	membership.at = start.Add(7 * time.Second)
	notify(projects.MembershipUnpublished)
	f.sweep(t, "one", start.Add(10*time.Second))
	require.EqualValues(t, 15, f.total(t, "one", "compute"))
	require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM hosting_usage_bindings WHERE valid_until IS NULL`))
	r, err := f.ledger.read(reader(t, "one", "owner"), "one", Query{ProjectID: p.ID}, start)
	require.NoError(t, err)
	require.Equal(t, "2", metric(t, r, "copies.peak").Quantity)
	require.Equal(t, "1", metric(t, r, "copies.current").Quantity)
}

func TestPGSleepingAndFirstDeployKeepVerifiedOwnership(t *testing.T) {
	f := newFixture(t)
	at := time.Date(2027, time.March, 5, 1, 0, 0, 0, time.UTC)
	f.clock(at)
	f.machine(t, "one", "new", at)
	f.machine(t, "one", "idle", at)
	f.exec(t, `UPDATE sandbox_instances SET billing_started_at=NULL,lifecycle_state='sleeping' WHERE id='idle'`)
	p, _ := f.place(t, "one", "new", "first")
	idle, _ := f.place(t, "one", "idle", "sleep")
	f.sweep(t, "one", at.Add(time.Second))
	f.exec(t, `INSERT INTO sandbox_apps(sandbox_id,tenant_id,incarnation,run_id,label,port,health_path,keep_running,published,revision)
		VALUES('new','one','inc-new','run-new','new-app',3000,'/',true,false,1)`)
	f.sweep(t, "one", at.Add(30*time.Second))
	f.sweep(t, "one", at.Add(60*time.Second))
	read := func(id string) Report {
		r, err := f.ledger.read(reader(t, "one", "member"), "one", Query{ProjectID: id}, at)
		require.NoError(t, err)
		return r
	}
	r := read(p.ID)
	require.NotContains(t, r.Gaps, "membership_gap")
	require.Equal(t, "60", metric(t, r, "compute").Quantity)
	require.Equal(t, "app", metric(t, r, "compute").Kind)
	require.Equal(t, "1", metric(t, r, "copies.current").Quantity)
	require.Equal(t, "1", metric(t, r, "copies.peak").Quantity)
	require.Len(t, r.Scopes, 2)
	r = read(idle.ID)
	require.Equal(t, "0", metric(t, r, "copies.current").Quantity)
	require.Equal(t, "0", metric(t, r, "copies.peak").Quantity)
	require.Len(t, r.Rows, 2)
}

func TestPGPinnedStopSurvivesSettlementFailureAndConcurrentRetry(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	start := time.Date(2027, time.March, 1, 12, 0, 0, 0, time.UTC)
	end := start.Add(16250 * time.Millisecond)
	f.clock(start)
	f.machine(t, "one", "pinned", start)
	p, _ := f.place(t, "one", "pinned", "outbox")
	m := &sandbox.SandboxManager{}
	m.SetDBForTest(f.db)
	sandbox.SetAllocationObserver(m, f.ledger)
	before, err := m.TenantComputeSnapshot(ctx, f.db, []string{"legacy"}, end)
	require.NoError(t, err)
	f.exec(t, `ALTER TABLE billing_usage_records ADD CONSTRAINT test_meter_failure CHECK (false)`)
	require.Error(t, m.CloseMissingCompute(ctx, "pinned", "gone", start, end))
	require.Zero(t, f.count(t, `SELECT count(*) FROM sandbox_usage_records`))
	require.Zero(t, f.count(t, `SELECT count(*) FROM billing_usage_records`))
	require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM sandbox_instances WHERE id='pinned' AND billing_ended_at=$1`, end))
	read := func() Report {
		r, err := f.ledger.read(reader(t, "one", "owner"), "one", Query{ProjectID: p.ID}, start)
		require.NoError(t, err)
		return r
	}
	f.sweep(t, "one", start.Add(30*time.Second))
	require.Equal(t, before.TotalMicros, f.total(t, "one", "compute.sandbox_charge"))
	require.EqualValues(t, 17, f.total(t, "one", "compute"))
	require.Equal(t, "estimated", metric(t, read(), "compute.sandbox_charge").Quality)
	require.Equal(t, "0", metric(t, read(), "copies.current").Quantity)
	f.exec(t, `ALTER TABLE billing_usage_records DROP CONSTRAINT test_meter_failure`)
	result := make(chan error, 2)
	for _, after := range []time.Duration{50 * time.Second, 75 * time.Second} {
		go func() { result <- m.CloseMissingCompute(ctx, "pinned", "retry", start, start.Add(after)) }()
	}
	for range 2 {
		require.NoError(t, <-result)
	}
	for range 2 {
		f.sweep(t, "one", start.Add(90*time.Second))
	}
	after, err := m.TenantComputeSnapshot(ctx, f.db, []string{"legacy"}, start.Add(90*time.Second))
	require.NoError(t, err)
	require.Equal(t, before.Seconds, after.Seconds)
	require.Equal(t, before.TotalMicros, after.TotalMicros)
	require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM sandbox_usage_records WHERE duration_seconds=17 AND period_end=$1`, end))
	require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM billing_usage_records WHERE quantity=17`))
	require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM hosting_usage_allocations WHERE tenant_id='one' AND settled_at IS NOT NULL`))
	require.Equal(t, "measured", metric(t, read(), "compute.sandbox_charge").Quality)
	require.Equal(t, after.Seconds, f.total(t, "one", "compute"))
	require.Equal(t, after.TotalMicros, f.total(t, "one", "compute.sandbox_charge"))
}

// At boot the gateway listens before prices and machine visibility exist,
// so a run that recovery settles then is queued and recorded once the
// ledger is attached, never dropped.
func TestPGSettlementBeforeAttachIsRecorded(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t)
	start := time.Date(2027, time.March, 3, 10, 0, 0, 0, time.UTC)
	end := start.Add(5500 * time.Millisecond)
	f.clock(start.Add(-time.Minute))
	f.machine(t, "one", "boot", start)
	f.place(t, "one", "boot", "boot")
	f.ledger.prices, f.ledger.machines = nil, nil
	require.False(t, f.ledger.EnabledFor("one"), "no reads before the ledger is attached")
	m := &sandbox.SandboxManager{}
	sandbox.SetAllocationObserver(m, f.ledger)
	m.SetDBForTest(f.db)
	require.NoError(t, m.CloseMissingCompute(ctx, "boot", "gone", start, end))
	f.ledger.Attach(f.cache, everyMachine{})
	require.True(t, f.ledger.EnabledFor("one"))
	f.sweep(t, "one", end.Add(time.Second))
	require.EqualValues(t, 6, f.total(t, "one", "compute"))
	require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM hosting_usage_allocations WHERE usage_record_id IS NOT NULL`))
	require.Zero(t, f.ledger.Stats().DroppedProofs)
}

// A settlement for an instance outside the usage list runs the same
// statements as with no observer, and hands the ledger nothing. The one
// difference left: the manager does not know a run's instance until the pin
// returns it, so the pin's RETURNING list carries two more columns of the
// same row whenever an observer is installed.
func TestPGUnlistedSettlementRunsMastersStatements(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t)
	start := time.Date(2027, time.March, 3, 10, 0, 0, 0, time.UTC)
	end := start.Add(5500 * time.Millisecond)
	f.clock(start.Add(-time.Minute))
	f.machine(t, "two", "plain", start)
	f.machine(t, "two", "watched", start)
	log := &queryLog{}
	traced := pgscratch.Reopen(t, f.db, log)
	settle := func(id string, observer sandbox.AllocationObserver) []string {
		m := &sandbox.SandboxManager{}
		if observer != nil {
			sandbox.SetAllocationObserver(m, observer)
		}
		m.SetDBForTest(traced)
		log.record(func() { require.NoError(t, m.CloseMissingCompute(ctx, id, "gone", start, end)) })
		return slices.Clone(log.sql)
	}
	master := settle("plain", nil)
	listed := New(f.db, projects.Instances{"one": {}}, nil, nil)
	got := settle("watched", listed)
	require.Len(t, got, len(master))
	widened := 0
	for i := range master {
		if got[i] != master[i] {
			require.Truef(t, strings.HasPrefix(master[i], "UPDATE sandbox_instances SET billing_ended_at"), "statement %d differs: %s", i, got[i])
			require.Equal(t, master[i]+", COALESCE(NULLIF(instance_id,''),tenant_id) AS instance_id, workspace_incarnation", got[i])
			widened++
		}
	}
	require.Equal(t, 1, widened)
	require.Equal(t, f.count(t, `SELECT count(*) FROM sandbox_usage_records WHERE sandbox_id='plain'`),
		f.count(t, `SELECT count(*) FROM sandbox_usage_records WHERE sandbox_id='watched'`))
	pending, lost := listed.queues["one"].page()
	require.Empty(t, pending)
	require.Zero(t, lost)
	require.Zero(t, listed.Stats().DroppedProofs)
}
