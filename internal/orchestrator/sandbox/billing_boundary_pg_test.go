package lifecycle

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

type healthBillingProbe struct {
	*fakeBackend
	manager *sandbox.SandboxManager
}

func (p *healthBillingProbe) CloseMissingCompute(ctx context.Context, id, reason string, started, ended time.Time) error {
	return p.manager.CloseMissingCompute(ctx, id, reason, started, ended)
}

func TestPGConfirmedMissingComputeEndsOnFirstObservation(t *testing.T) {
	db := migratedpg.New(t, "missing_compute")
	m := &sandbox.SandboxManager{}
	m.SetDBForTest(db)
	repo := NewRepository(db)
	pgscratch.MustExec(t, db, `
 INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,status,lifecycle_state,desired_state,config,billing_started_at)
 SELECT id, 'session-'||id, 'org', 'docker', 'image', 'running','running','running',
  '{"cpu_limit":1,"memory_mb":1024,"tenant_id":"obsolete","session_id":"old"}'::jsonb, NOW()-INTERVAL '2 hours'
 FROM unnest(ARRAY['lost','route','gone','returned']) AS id`)
	returned := false
	probe := &healthBillingProbe{manager: m, fakeBackend: &fakeBackend{statusFn: func(_ context.Context, id string) (*sandbox.Instance, error) {
		switch id {
		case "route":
			return nil, errors.New("network route not found")
		case "gone":
			return nil, &sandbox.SandboxAbsentError{Err: errors.New("No such container")}
		case "returned":
			if returned {
				return &sandbox.Instance{ID: id}, nil
			}
		}
		return nil, &sandbox.SandboxAbsentError{Err: errors.New("VM not found")}
	}}}
	h := NewHealthSweeper(db, repo, probe)
	h.tick(context.Background())
	var count int
	if err := db.Get(&count, "SELECT count(*) FROM sandbox_usage_records"); err != nil || count != 0 {
		t.Fatalf("first miss closed %d windows: %v", count, err)
	}
	pgscratch.MustExec(t, db, `UPDATE sandbox_health_observations SET missing_since=missing_since - INTERVAL '4 minutes'`)
	returned = true
	h.tick(context.Background())
	for _, id := range []string{"gone", "lost", "route", "returned"} {
		var lifecycle, tenant, session string
		var delta int
		err := db.QueryRow(`SELECT s.lifecycle_state,COALESCE(u.tenant_id,''),COALESCE(u.session_id,''),
   COALESCE((EXTRACT(EPOCH FROM u.period_end-h.missing_since)*1000000)::bigint,-1)
   FROM sandbox_instances s JOIN sandbox_health_observations h ON h.sandbox_id=s.id
   LEFT JOIN sandbox_usage_records u ON u.sandbox_id=s.id WHERE s.id=$1`, id).Scan(&lifecycle, &tenant, &session, &delta)
		if err != nil {
			t.Fatal(err)
		}
		if id == "route" || id == "returned" {
			if lifecycle != StateRunning || tenant != "" {
				t.Errorf("%s: live VM ended: %s, %q", id, lifecycle, tenant)
			}
		} else if lifecycle != StateError || tenant != "org" || session != "session-"+id || delta != 0 {
			t.Errorf("%s: state %q, charge to %q session %q, cutoff delay %dµs", id, lifecycle, tenant, session, delta)
		}
	}
}

func TestTerminatingDoesNotDiscardUnsettledComputeOnRouteError(t *testing.T) {
	row := newRow(StateTerminating, DesireTerminated)
	row.BillingStartedAt.Time = time.Now()
	row.BillingStartedAt.Valid = true
	b := &fakeBackend{destroyFn: func(context.Context, string) error { return errors.New("destroy during terminate: route not found") }}
	got, err := Step(context.Background(), b, row)
	if err == nil || got.LifecycleState != StateTerminating {
		t.Fatalf("terminating lost open window: %s, %v", got.LifecycleState, err)
	}
}

func TestPGTransitionPreservesUnsettledWindow(t *testing.T) {
	db := pgscratch.New(t, "hold_window")
	pgscratch.MustExec(t, db, sandboxInstancesDDL)
	repo := NewRepository(db)
	for _, tc := range []struct{ from, to string }{
		{StateStopping, StateSleeping},
		{StateTerminating, StateTerminated},
		{StateReviving, StateRunning},
	} {
		id := "sbx_" + tc.from
		seedSandbox(t, repo, id, sbxOrgA, tc.from)
		if _, err := db.Exec("UPDATE sandbox_instances SET billing_started_at=NOW()-INTERVAL '1 hour',billing_ended_at=NOW() WHERE id=$1", id); err != nil {
			t.Fatal(err)
		}
		next := newRow(tc.to, tc.to)
		next.ID = id
		if err := repo.ApplyTransition(t.Context(), "", next); err == nil {
			t.Errorf("%s to %s erased a pending window", tc.from, tc.to)
		}
		var pending bool
		if err := db.Get(&pending, "SELECT billing_started_at IS NOT NULL AND billing_ended_at IS NOT NULL AND lifecycle_state=$2 FROM sandbox_instances WHERE id=$1", id, tc.from); err != nil || !pending {
			t.Errorf("%s lost original window: %v", tc.from, err)
		}
	}
}

func TestPGPendingComputeRetriesInItsClaimedState(t *testing.T) {
	db := pgscratch.New(t, "retry_pinned")
	pgscratch.MustExec(t, db, sandboxInstancesDDL)
	repo := NewRepository(db)
	for _, state := range []string{StateStopping, StateTerminating} {
		id := "sbx_" + state
		seedSandbox(t, repo, id, sbxOrgA, state)
		row := newRow(state, DesireTerminated)
		row.ID = id
		row.ReconcileAttempts = 4
		if err := repo.RecordFailure(t.Context(), "", row, sandbox.ErrComputeSettlementPending, 5); err != nil {
			t.Fatal(err)
		}
		if got := loadCommitted(t, repo, id); got.Lifecycle != state {
			t.Errorf("pending settlement moved %s to %s", state, got.Lifecycle)
		}
	}
	row := newRow(StateReviving, DesireRunning)
	row.BillingStartedAt.Valid = true
	row.BillingEndedAt.Valid = true
	next, err := Step(t.Context(), &fakeBackend{}, row)
	if err != nil || next.LifecycleState != StateStopping || next.DesiredState != DesireRunning {
		t.Fatalf("revive skipped pending stop: %s %v", next.LifecycleState, err)
	}
}
