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
