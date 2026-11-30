package lifecycle

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

func TestPGHealthSweepCoversFleetAcrossLeaderRestarts(t *testing.T) {
	db := pgscratch.New(t, "fleet_health")
	migration, err := os.ReadFile("../../database/migrations/sql/postgres/sandbox_fleet_20261130230000/up.sql")
	if err != nil {
		t.Fatal(err)
	}
	pgscratch.MustExec(t, db, sandboxInstancesDDL, "ALTER TABLE sandbox_instances DROP COLUMN create_runner, DROP COLUMN create_fingerprint", string(migration), `INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,lifecycle_state)
	SELECT 'sbx_'||i,i,'t','firecracker','img','running' FROM generate_series(1,451) i`)
	repo := NewRepository(db)
	var mu sync.Mutex
	seen := map[string]int{}
	probe := &fakeBackend{statusFn: func(ctx context.Context, id string) (*sandbox.Instance, error) {
		mu.Lock()
		seen[id]++
		mu.Unlock()
		if id == "sbx_99" {
			return nil, errors.New("VM not found")
		}
		return &sandbox.Instance{ID: id}, nil
	}}
	for i := 0; i < 6; i++ {
		h := NewHealthSweeper(db, repo, probe)
		h.ConfirmAfter = 0
		h.tick(context.Background())
	}
	if len(seen) != 451 {
		t.Fatalf("only %d unique probes", len(seen))
	}
	got := loadCommitted(t, repo, "sbx_99")
	if got.Lifecycle != StateError || seen["sbx_99"] != 2 {
		t.Fatalf("last-page missing VM: %s after %d probes", got.Lifecycle, seen["sbx_99"])
	}
	for id, count := range seen {
		if count < 2 {
			t.Fatalf("%s checked %d times", id, count)
		}
	}
}

func TestPGCreateReplayAtQuotaAndOwnership(t *testing.T) {
	db := pgscratch.New(t, "fleet_retry")
	pgscratch.MustExec(t, db, sandboxInstancesDDL)
	repo := NewRepository(db)
	ctx := context.Background()
	row := pendingRow("sbx_retry", sbxOrgA)
	row.CreateFingerprint = "original"
	for i := 0; i < 2; i++ {
		got, err := repo.InsertPendingWithLimit(ctx, row, 1, sbxScopeA)
		if err != nil || got.ID != row.ID {
			t.Fatalf("retry %d: %v", i, err)
		}
	}
	conflict := row
	conflict.CreateFingerprint = "different"
	for _, tc := range []Row{conflict, pendingRow(row.ID, sbxOrgB)} {
		for _, limit := range []int{1, sandbox.UnlimitedSandboxLimit} {
			got, err := repo.InsertPendingWithLimit(ctx, tc, limit, sandbox.SingleTenantScope(tc.TenantID))
			if !errors.Is(err, ErrIdentityConflict) || got.ID != "" {
				t.Fatalf("collision leaked row or succeeded: %q %v", got.ID, err)
			}
		}
	}
}

type placementExecutor struct{ fakeBackend }

func (*placementExecutor) SelectCreateRunner(context.Context) (string, error) { return "runner-a", nil }

func TestPGAssignedCreateStaysOnOwnerAfterLostResponse(t *testing.T) {
	db := pgscratch.New(t, "fleet_assignment")
	pgscratch.MustExec(t, db, sandboxInstancesDDL)
	repo := NewRepository(db)
	row := pendingRow("sbx_assigned", sbxOrgA)
	row.Config = []byte(`{"machine_class":"linux-cpu"}`)
	row.Backend = "firecracker-agent"
	ctx := context.Background()
	row, err := repo.InsertPending(ctx, row)
	if err != nil {
		t.Fatal(err)
	}
	ex := &placementExecutor{}
	creating, err := Step(ctx, ex, row)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.ApplyTransition(ctx, "", creating); err != nil {
		t.Fatal(err)
	}
	var calls int
	ex.createFn = func(ctx context.Context, id string, cfg sandbox.InstanceConfig) (*sandbox.Instance, error) {
		calls++
		if cfg.AllocationID != row.Incarnation || cfg.CreateRunner != "runner-a" {
			t.Fatalf("lost durable assignment: %+v", cfg)
		}
		if calls == 1 {
			return nil, sandbox.ErrCreateOutcomeUnknown
		}
		return &sandbox.Instance{ID: id, AgentTarget: "runner-a:9090", BillingStartedAt: time.Now()}, nil
	}
	for i := 0; i < 2; i++ {
		read, err := repo.GetByID(ctx, row.ID)
		if err != nil || read.LifecycleState != StateCreating {
			t.Fatalf("fresh read: %s %v", read.LifecycleState, err)
		}
		next, err := Step(ctx, ex, read)
		if i == 0 {
			if !errors.Is(err, sandbox.ErrCreateOutcomeUnknown) {
				t.Fatal(err)
			}
			if err := repo.RecordFailure(ctx, "", read, err, 1); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err != nil || next.LifecycleState != StateRunning {
			t.Fatalf("replay: %s %v", next.LifecycleState, err)
		}
		if err := repo.ApplyTransition(ctx, "", next); err != nil {
			t.Fatal(err)
		}
	}
	got, err := repo.GetByID(ctx, row.ID)
	if err != nil || !got.BillingStartedAt.Valid || got.AgentTarget.String != "runner-a:9090" {
		t.Fatalf("missing owner or billing start: %v", err)
	}
}
