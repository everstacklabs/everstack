package lifecycle

import (
	"context"
	"encoding/json"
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
			return nil, &sandbox.SandboxAbsentError{Err: errors.New("VM not found")}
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

type wakeExecutor struct {
	fakeBackend
	selections, attempts int
	runID                string
	ready                time.Time
}

func (ex *wakeExecutor) SelectReviveRunner(context.Context) (string, error) {
	ex.selections++
	return "runner-b", nil
}
func (ex *wakeExecutor) ExecuteAssignedRevive(_ context.Context, id, snapshotRef, archiveRef, runner, runID string) (*sandbox.Instance, error) {
	if archiveRef != "saved" || runner != "runner-b" || runID != ex.runID {
		return nil, errors.New("incorrect wake assignment")
	}
	ex.attempts++
	if ex.attempts == 1 {
		return nil, sandbox.ErrCreateOutcomeUnknown
	}
	return &sandbox.Instance{ID: id, RunnerNode: runner, AgentTarget: "runner-b:9090", BillingStartedAt: ex.ready, Config: sandbox.InstanceConfig{TenantID: sbxOrgA, OwnerRunID: "confirmed-run", MachineClass: sandbox.LinuxCPUClass, CPULimit: 2, MemoryMB: 2048}}, nil
}

func TestPGAssignedReviveReplayWithConcurrentSleep(t *testing.T) {
	db := pgscratch.New(t, "wake_replay")
	pgscratch.MustExec(t, db, sandboxInstancesDDL)
	// Exercise the actual upgrade and rollback against an existing row.
	seed := NewRepository(db)
	seedSandbox(t, seed, "sbx_wake", sbxOrgA, StateSleeping)
	for _, name := range []string{"down.sql", "up.sql"} {
		s, err := os.ReadFile("../../database/migrations/sql/postgres/sandbox_revive_runner_20261130233000/" + name)
		if err != nil {
			t.Fatal(err)
		}
		pgscratch.MustExec(t, db, string(s))
	}
	const id = "sbx_wake"
	pgscratch.MustExec(t, db, `UPDATE sandbox_instances SET backend='firecracker-agent', config='{"machine_class":"linux-cpu"}', create_runner='old-runner', workspace_archive_ref='saved'`)
	ctx := context.Background()
	if err := seed.SetDesiredState(ctx, id, DesireRunning); err != nil {
		t.Fatal(err)
	}
	_, runID := runIDOf(t, seed, id)
	ex := &wakeExecutor{runID: runID, ready: time.Now().UTC().Truncate(time.Microsecond)}
	var ack Row
	for attempt := 0; attempt < 3; attempt++ {
		repo := NewRepository(db)
		row, err := repo.GetByID(ctx, id)
		if err != nil || row.WorkspaceRunID != runID || row.WorkspaceArchiveRef.String != "saved" || row.BillingStartedAt.Valid || row.LifecycleState != StateReviving {
			t.Fatalf("before pass %d: %+v %v", attempt, row, err)
		}
		next, err := Step(ctx, ex, row)
		if attempt == 1 {
			if !errors.Is(err, sandbox.ErrCreateOutcomeUnknown) {
				t.Fatalf("uncertain dispatch: %v", err)
			}
			if err := repo.RecordFailure(ctx, "", row, err, 1); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if attempt == 2 {
			ack = next
			if err := repo.SetDesiredState(ctx, id, DesireSleeping); err != nil {
				t.Fatal(err)
			}
		}
		if err := repo.ApplyTransition(ctx, "", next); err != nil {
			t.Fatal(err)
		}
	}
	row, err := seed.GetByID(ctx, id)
	if err != nil || ex.selections != 1 || ex.attempts != 2 || row.LifecycleState != StateStopping || row.WorkspaceRunID == runID || row.ReviveRunner != "" || row.CreateRunner != "runner-b" || row.WorkspaceArchiveRef.Valid || !row.BillingStartedAt.Time.Equal(ex.ready) {
		t.Fatalf("committed after replay: %+v, selections %d dispatches %d, %v", row, ex.selections, ex.attempts, err)
	}
	var cfg sandbox.InstanceConfig
	if err := json.Unmarshal(row.Config, &cfg); err != nil || cfg.OwnerRunID != "confirmed-run" || cfg.MemoryMB != 2048 || cfg.CPULimit != 2 || cfg.MachineClass != sandbox.LinuxCPUClass {
		t.Fatalf("metered size after wake: %+v %v", cfg, err)
	}
	if err := seed.ApplyTransition(ctx, "", ack); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale wake ack applied after run rotation: %v", err)
	}
	// A refused stop keeps the original billing window and run identity.
	next := row
	next.LifecycleState, next.Status, next.DesiredState, next.OverrideDesired = StateRunning, StateRunning, DesireRunning, true
	next.BillingStartedAt.Time = ex.ready.Add(time.Hour)
	if err := seed.ApplyTransition(ctx, "", next); err != nil {
		t.Fatal(err)
	}
	after, err := seed.GetByID(ctx, id)
	if err != nil || after.WorkspaceRunID != row.WorkspaceRunID || !after.BillingStartedAt.Time.Equal(ex.ready) {
		t.Fatalf("refused stop reopened the run: %+v %v", after, err)
	}
}
