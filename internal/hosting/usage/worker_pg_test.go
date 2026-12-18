package usage

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func TestGatesOffAndBoundedQueue(t *testing.T) {
	// Any database call on this handle would panic.
	db := &sqlx.DB{}
	instances := projects.Instances{"one": {}}
	l := New(db, instances, nil, nil)
	delete(instances, "one")
	instances["two"] = struct{}{}
	event := apps.BuildEvent{ReleaseEvent: apps.ReleaseEvent{Tenant: "two", Placement: uuid.NewString(), Label: "label", Origin: "guest", ReleaseID: "rel"}, AttemptID: uuid.NewString(), Machine: "guest"}
	ctx := t.Context()
	start := time.Now().UTC()
	proof := sandbox.AllocationProof{InstanceID: "two", MeterTenantID: "alias", SandboxID: "guest", Incarnation: "inc", Start: start, End: start.Add(time.Second)}
	for _, off := range []*Ledger{nil, New(db, nil, nil, nil), l} {
		off.BuildStarted(ctx, event)
		off.BuildFinished(ctx, event, "succeeded", time.Second)
		off.ObserveAllocation(proof)
		require.NoError(t, off.ChangeTx(ctx, nil, start, projects.MembershipChange{Tenant: "two", Kind: projects.MembershipPlaced}))
		won, err := off.Sweep(ctx, "two")
		require.NoError(t, err)
		require.False(t, won)
		_, err = off.Read(ctx, "two", Query{})
		require.ErrorIs(t, err, projects.ErrNotFound)
	}
	proof.InstanceID = "one"
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range queueSize / 4 {
				l.ObserveAllocation(proof)
			}
		})
	}
	wg.Wait()
	_, dropped := l.Counters()
	require.EqualValues(t, queueSize, dropped)
	page, lost := l.queues["one"].page()
	require.Len(t, page, pageSize)
	require.Equal(t, dropped, lost)
}

func TestPGOneElectedWorkerAndAtomicRetry(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	at := time.Date(2026, time.December, 2, 3, 4, 0, 0, time.UTC)
	f.clock(at.Add(-time.Minute))
	f.machine(t, "one", "guest", at)
	f.place(t, "one", "guest", "atomic")
	f.exec(t, `UPDATE sandbox_instances SET billing_started_at=NULL WHERE id='guest'`)
	proof := sandbox.AllocationProof{InstanceID: "one", MeterTenantID: "legacy", SandboxID: "guest", Incarnation: "inc-guest",
		Start: at, End: at.Add(time.Second), Resources: sandbox.AllocationResources{Class: "linux-cpu", CPU: 1, MemoryMiB: 1024, HourlyUSD: "0.0666"}}
	f.ledger.ObserveAllocation(proof)
	block, err := f.db.BeginTxx(ctx, nil)
	require.NoError(t, err)
	defer block.Rollback()
	var took bool
	var ts time.Time
	require.NoError(t, block.QueryRowContext(ctx, electionSQL, "one").Scan(&took, &ts))
	require.True(t, took)
	won, err := f.ledger.Sweep(ctx, "one")
	require.NoError(t, err)
	require.False(t, won)
	f.sweep(t, "two", at)
	require.True(t, f.ledger.queues["one"].pending())
	require.NoError(t, block.Rollback())
	f.exec(t, `ALTER TABLE hosting_usage_entries ADD CONSTRAINT simulated_failure CHECK(false) NOT VALID`)
	_, _, err = f.ledger.sweep(ctx, "one", at.Add(2*time.Second))
	require.ErrorContains(t, err, "simulated_failure")
	require.True(t, f.ledger.queues["one"].pending())
	require.Zero(t, f.count(t, `SELECT count(*) FROM hosting_usage_periods WHERE tenant_id='one'`))
	require.Zero(t, f.count(t, `SELECT count(*) FROM hosting_usage_allocations`))
	f.exec(t, `ALTER TABLE hosting_usage_entries DROP CONSTRAINT simulated_failure`)
	other := New(f.db, f.store.Instances, f.cache, nil)
	other.ObserveAllocation(proof)
	exec := func(l *Ledger) error {
		_, _, err := l.sweep(ctx, "one", at.Add(2*time.Second))
		return err
	}
	results := make(chan error, 2)
	go func() { results <- exec(f.ledger) }()
	go func() { results <- exec(other) }()
	for range 2 {
		require.NoError(t, <-results)
	}
	for _, l := range []*Ledger{f.ledger, other} {
		require.NoError(t, exec(l))
		require.False(t, l.queues["one"].pending())
	}
	require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM hosting_usage_allocations`))
	require.EqualValues(t, 1, f.total(t, "one", "compute"))
	require.Zero(t, f.total(t, "two", "compute"))
}

func (f *fixture) machinePage(t *testing.T, at time.Time, n int) projects.Project {
	t.Helper()
	p, err := f.store.Create(t.Context(), "one", "actor", "page", "Page")
	require.NoError(t, err)
	f.exec(t, `INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,lifecycle_state,
		workspace_incarnation,billing_started_at,billing_terms,config)
	SELECT 's-'||i,'s-'||i,'legacy','one','firecracker','test','running','inc-'||i,$1,$2,
		'{"cpu_limit":1,"memory_mb":1024,"disk_mb":20480}'::jsonb FROM generate_series(1,$3::int)i`, at, terms, n)
	f.exec(t, `INSERT INTO hosting_components(id,tenant_id,project_id,kind,slug,name)
		SELECT id,'one',$1,'sandbox',id,id FROM sandbox_instances WHERE instance_id='one'`, p.ID)
	f.exec(t, `INSERT INTO hosting_placements(tenant_id,project_id,environment_id,component_id,kind,sandbox_id,incarnation)
		SELECT 'one',$1,$2,id,'sandbox',id,workspace_incarnation FROM sandbox_instances WHERE instance_id='one'`, p.ID, p.ProductionID)
	return p
}

func TestPGWorkerCursorAndShutdown(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	at := time.Now().UTC().Truncate(time.Microsecond)
	n := pageSize + 7
	p := f.machinePage(t, at, n)
	for _, cutoff := range []time.Time{at, at.Add(time.Second)} {
		for i := range 2 {
			won, more, err := f.ledger.sweep(ctx, "one", cutoff.Add(time.Duration(i)*time.Millisecond))
			require.NoError(t, err)
			require.True(t, won)
			require.Equal(t, i == 0, more)
			if i == 0 && cutoff == at {
				require.EqualValues(t, pageSize, f.count(t, `SELECT count(*) FROM hosting_usage_bindings`))
			}
		}
	}
	require.EqualValues(t, n, f.total(t, "one", "compute"))
	require.EqualValues(t, n, f.count(t, `SELECT count(*) FROM hosting_usage_bindings WHERE tenant_id='one' AND valid_until IS NULL`))
	report, err := f.ledger.read(reader(t, "one", "owner"), "one", Query{ProjectID: p.ID}, at.Add(time.Second))
	require.NoError(t, err)
	active := 0
	for _, row := range report.Rows {
		if row.Metric == "copies.current" && row.Quantity == "1" {
			active++
		}
	}
	require.Equal(t, n, active)

	// Another tenant can drain on a canceled worker even when it has no
	// periodic batch scheduled. Its start never reaches an open sweep.
	f.clock(at.Add(-time.Minute))
	f.machine(t, "two", "fast", at)
	f.place(t, "two", "fast", "short")
	f.exec(t, `UPDATE sandbox_instances SET billing_started_at=NULL WHERE id='fast'`)
	drain := New(f.db, projects.Instances{"two": {}}, nil, nil)
	drain.ObserveAllocation(sandbox.AllocationProof{InstanceID: "two", MeterTenantID: "legacy", SandboxID: "fast", Incarnation: "inc-fast",
		Start: at, End: at.Add(time.Microsecond), Resources: sandbox.AllocationResources{CPU: 1, MemoryMiB: 1024, Class: "linux-cpu"}})
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	drain.Run(canceled, func(err error) { t.Error(err) })
	require.False(t, drain.queues["two"].pending())
	require.EqualValues(t, 1, f.total(t, "two", "compute"))
}

type blockedChange struct {
	l        *Ledger
	ready    chan struct{}
	release  chan struct{}
	boundary time.Time
}

func (h blockedChange) ChangeTx(ctx context.Context, tx *sqlx.Tx, _ time.Time, c projects.MembershipChange) error {
	if err := h.l.ChangeTx(ctx, tx, h.boundary, c); err != nil {
		return err
	}
	close(h.ready)
	select {
	case <-h.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestPGConcurrentRemovalReassignmentAndDelete(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	at := time.Date(2026, time.December, 11, 0, 0, 0, 0, time.UTC)
	f.clock(at)
	f.machine(t, "one", "guest", at)
	for i := range 2 {
		p, placed := f.place(t, "one", "guest", fmt.Sprintf("project-%d", i))
		f.sweep(t, "one", at.Add(2*time.Second))
		hook := blockedChange{f.ledger, make(chan struct{}), make(chan struct{}), at.Add(5 * time.Second)}
		f.store.Membership = []projects.MembershipHook{hook}
		result := make(chan error, 1)
		go func() {
			removal := projects.Removal{Revision: placed.Revision}
			if i == 0 {
				_, err := f.store.Remove(ctx, "one", p.ID, p.ProductionID, placed.ComponentID, removal)
				result <- err
			} else {
				result <- f.store.Delete(ctx, "one", p.ID, removal)
			}
		}()
		select {
		case <-hook.ready:
		case err := <-result:
			t.Fatalf("writer did not reach hook: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		// The collector gives up quickly rather than holding up this writer.
		_, _, err := f.ledger.sweep(ctx, "one", at.Add(6*time.Second))
		close(hook.release)
		require.ErrorContains(t, err, "lock timeout")
		require.NoError(t, <-result)
		f.sweep(t, "one", at.Add(6*time.Second))
		require.EqualValues(t, 5*(i+1), f.total(t, "one", "compute"))
		require.Zero(t, f.count(t, `SELECT count(*) FROM hosting_usage_bindings WHERE valid_until IS NULL`))
		at = at.Add(7 * time.Second)
		f.clock(at)
	}
}

func TestPGMembershipSavepointDoesNotBlockRemoval(t *testing.T) {
	f := newFixture(t)
	at := time.Date(2027, time.March, 9, 6, 0, 0, 0, time.UTC)
	hook := f.clock(at)
	f.machine(t, "one", "guest", at)
	p, placement := f.place(t, "one", "guest", "protected")
	f.sweep(t, "one", at.Add(time.Minute))
	// Contention in the opposite direction. An elected worker holds a
	// ledger row while the project writer tries to close this membership.
	tx, err := f.db.BeginTxx(t.Context(), nil)
	require.NoError(t, err)
	defer tx.Rollback()
	_, err = tx.ExecContext(t.Context(), `SELECT 1 FROM hosting_usage_bindings WHERE tenant_id='one' FOR UPDATE`)
	require.NoError(t, err)
	hook.at = at.Add(90 * time.Second)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	_, err = f.store.Remove(ctx, "one", p.ID, p.ProductionID, placement.ComponentID, projects.Removal{Revision: placement.Revision})
	require.NoError(t, err)
	require.NoError(t, tx.Rollback())
	require.EqualValues(t, 1, f.ledger.Stats().Failures)
	require.Zero(t, f.count(t, `SELECT count(*) FROM hosting_placements WHERE tenant_id='one'`))
	f.sweep(t, "one", at.Add(2*time.Minute))
	require.EqualValues(t, 60, f.total(t, "one", "compute"))
	require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM hosting_usage_bindings WHERE tenant_id='one' AND uncertain AND valid_until=$1`, at.Add(time.Minute)))
	r, err := f.ledger.read(reader(t, "one", "member"), "one", Query{ProjectID: p.ID}, at.Add(2*time.Minute))
	require.NoError(t, err)
	require.Contains(t, r.Gaps, "membership_gap")
}

func TestPGElectedWorkersResumePagedMidnightCutoff(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	boundary := time.Date(2028, time.March, 1, 0, 0, 0, 0, time.UTC)
	start := boundary.Add(-time.Minute)
	n := pageSize + 7
	p := f.machinePage(t, start, n)
	// The allocated machines have no prior positive duration.
	// Their first proof is enough to establish the tail to midnight.
	f.sweep(t, "one", start)
	f.sweep(t, "one", start)
	other := New(f.db, f.store.Instances, f.cache, f.ledger.machines)
	f.ledger.ObserveAllocation(sandbox.AllocationProof{InstanceID: "one", MeterTenantID: "legacy", SandboxID: "unplaced",
		Incarnation: "none", Start: boundary, End: boundary.Add(time.Second)})
	at := boundary.Add(10 * time.Second)
	won, more, err := f.ledger.sweep(ctx, "one", at)
	require.NoError(t, err)
	require.True(t, won && more)
	require.True(t, f.ledger.queues["one"].pending())
	require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM hosting_usage_periods WHERE tenant_id='one'
		AND month='2028-02-01' AND closing_cursor IS NOT NULL AND closed_at IS NULL AND price_version IS NULL`))
	require.EqualValues(t, pageSize*60, f.total(t, "one", "compute"))
	won, more, err = other.sweep(ctx, "one", at)
	require.NoError(t, err)
	require.True(t, won && more)
	f.sweep(t, "one", at)
	require.False(t, f.ledger.queues["one"].pending())
	require.EqualValues(t, n*70, f.total(t, "one", "compute"))
	require.Zero(t, f.count(t, `SELECT count(*) FROM hosting_usage_entries WHERE tenant_id='one' AND posted_month<>usage_month`))
	r, err := other.read(reader(t, "one", "owner"), "one", Query{ProjectID: p.ID, Month: "2028-02"}, at)
	require.NoError(t, err)
	require.True(t, r.Closed)
	require.Equal(t, f.cache.ForMonth(at.Add(-time.Hour)) != nil, r.Pricing != nil)
	require.Equal(t, boundary, *r.AsOf)
	require.NotContains(t, r.Gaps, "collection_interrupted")
	require.NotContains(t, r.Gaps, "catching_up")
}
