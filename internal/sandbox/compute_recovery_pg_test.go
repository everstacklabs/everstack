package sandbox

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
)

type teardownBackend struct {
	recoveryBackend
	ambiguous bool
	cancel    context.CancelFunc
}

func (b *teardownBackend) Destroy(ctx context.Context, id string) error {
	b.destroys++
	if b.ambiguous {
		return errors.New("destroy timed out")
	}
	if b.cancel != nil {
		b.cancel()
	}
	return nil
}
func (b *teardownBackend) Status(context.Context, string) (*Instance, error) {
	if b.ambiguous {
		return nil, errors.New("gateway unavailable")
	}
	return nil, &SandboxAbsentError{Err: errors.New("No such container")}
}

func newTeardownManager(t *testing.T, b Backend, state string) *SandboxManager {
	t.Helper()
	t.Setenv("EVS_SANDBOX_RECONCILER_ENABLED", "false")
	m := newWorkspaceTestManager(t, b)
	m.db = migratedpg.New(t, "charge_retry")
	m.globalConfig.Pricing = SandboxPricingConfig{Enabled: true, CPUPerHourUSD: 1}
	if _, err := m.db.Exec(`INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,status,lifecycle_state,desired_state,config,billing_started_at)
  VALUES('sbx-1','sess-1','tenant-a','docker','img',$1,$1,'terminated','{"cpu_limit":1,"tenant_id":"tenant-a","session_id":"sess-1"}',NOW()-INTERVAL '1 hour')`, state); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestPGReaperNeverHidesLiveComputeOnAmbiguousDestroy(t *testing.T) {
	b := &teardownBackend{ambiguous: true}
	m := newTeardownManager(t, b, LifecycleFailed)
	r := &Reaper{manager: m}
	r.sweep()
	var open bool
	if err := m.db.Get(&open, `SELECT billing_started_at IS NOT NULL AND billing_ended_at IS NULL AND destroyed_at IS NULL
 AND lifecycle_state='terminating' FROM sandbox_instances WHERE id='sbx-1'`); err != nil || !open {
		t.Fatalf("ambiguous destroy hid an open allocation: %v, %v", open, err)
	}
}

func TestPGReaperRetriesOnlyUnsettledTermination(t *testing.T) {
	b := &teardownBackend{}
	m := newTeardownManager(t, b, LifecycleFailed)
	pgscratch.MustExec(t, m.db, `ALTER TABLE billing_usage_records ADD CONSTRAINT reject_usage CHECK(false)`)
	r := &Reaper{manager: m}
	r.sweep()
	var first time.Time
	if err := m.db.Get(&first, `SELECT billing_ended_at FROM sandbox_instances WHERE id='sbx-1' AND destroyed_at IS NULL AND lifecycle_state='terminating'`); err != nil {
		t.Fatalf("lost retryable billing window: %v", err)
	}
	pgscratch.MustExec(t, m.db, `ALTER TABLE billing_usage_records DROP CONSTRAINT reject_usage`)
	if err := m.TerminateSandbox(context.Background(), "sbx-1"); err != nil {
		t.Fatal(err)
	}
	r.sweep()
	if b.destroys != 1 {
		t.Fatalf("live claim should not be taken over: %d destroys", b.destroys)
	}
	pgscratch.MustExec(t, m.db, `UPDATE sandbox_instances SET updated_at=NOW()-INTERVAL '30 minutes' WHERE id='sbx-1'`)
	r.sweep()
	r.sweep()
	var settled bool
	if err := m.db.Get(&settled, `SELECT (SELECT count(*)=1 AND MAX(period_end)=$1 FROM sandbox_usage_records)
 AND (SELECT count(*)=1 AND MAX(period_end)=$1 FROM billing_usage_records)
 AND lifecycle_state='terminated' AND billing_started_at IS NULL AND destroyed_at IS NOT NULL
 FROM sandbox_instances WHERE id='sbx-1'`, first); err != nil || !settled {
		t.Fatalf("retry lost stop boundary or duplicated receipt: %v, %v", settled, err)
	}
}

func TestPGReconcilerTeardownUsesDurableWindow(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		b := &teardownBackend{}
		if cancelled {
			b.cancel = cancel
		}
		m := newTeardownManager(t, b, LifecycleTerminating)
		runningInstance(m)
		if cancelled {
			if err := m.db.Get(&m.instancesBySandbox["sbx-1"].BillingStartedAt, "SELECT billing_started_at FROM sandbox_instances WHERE id='sbx-1'"); err != nil {
				t.Fatal(err)
			}
		}
		err := m.ExecuteTerminate(ctx, "sbx-1")
		cancel()
		if err != nil {
			t.Errorf("cancelled=%t: %v", cancelled, err)
		}
		var matches bool
		if err := m.db.Get(&matches, `SELECT (SELECT count(*)=1 AND MIN(duration_seconds) BETWEEN 3600 AND 3610 FROM sandbox_usage_records)
   AND billing_started_at IS NULL FROM sandbox_instances WHERE id='sbx-1'`); err != nil || !matches {
			t.Errorf("cancelled=%t: missing durable charge: %v", cancelled, err)
		}
	}
}

func TestPGReaperSkipsChangedAllocationAndFreshLease(t *testing.T) {
	b := &teardownBackend{}
	m := newTeardownManager(t, b, LifecycleFailed)
	for _, change := range []string{
		"reconcile_locked_at=NOW()",
		"lifecycle_state='running', status='running', billing_started_at=NOW(), updated_at=NOW()",
	} {
		var cand cleanupCandidate
		if err := m.db.Get(&cand, "SELECT id,lifecycle_state,updated_at,reconcile_locked_at FROM sandbox_instances WHERE id='sbx-1'"); err != nil {
			t.Fatal(err)
		}
		pgscratch.MustExec(t, m.db, "UPDATE sandbox_instances SET "+change+" WHERE id='sbx-1'")
		if err := m.terminateSandbox(t.Context(), cand.ID, &cand); err != nil {
			t.Fatal(err)
		}
		if b.destroys != 0 {
			t.Fatal("destroyed an allocation that changed after the scan")
		}
	}
}

func TestPGTeardownDoesNotTouchRevivedSandbox(t *testing.T) {
	b := &teardownBackend{}
	m := newTeardownManager(t, b, LifecycleRunning)
	runningInstance(m)
	if err := m.ExecuteTerminate(t.Context(), "sbx-1"); err == nil || b.destroys != 0 {
		t.Fatalf("destroyed a revived sandbox: %v", err)
	}
}

type inventoryBackend struct{ teardownBackend }

func (b *inventoryBackend) List(context.Context) ([]*Instance, error) {
	return []*Instance{{ID: "sbx-1", Config: InstanceConfig{SessionID: "sess-1", TenantID: "tenant-a"}}}, nil
}

func TestPGDirectCleanupRecoversAllocationOutsideRouteCache(t *testing.T) {
	b := &inventoryBackend{}
	m := newTeardownManager(t, b, LifecycleRunning)
	for _, path := range []string{"session", "reason", "prefix", "shutdown", "reprovision"} {
		pgscratch.MustExec(t, m.db, `UPDATE sandbox_instances SET lifecycle_state='running',status='running',destroyed_at=NULL,
    desired_state='running',billing_started_at=clock_timestamp()-INTERVAL '1 hour',billing_ended_at=NULL,
    workspace_run_id=gen_random_uuid()::text WHERE id='sbx-1'`, `DELETE FROM billing_usage_records`, `DELETE FROM sandbox_usage_records`)
		runningInstance(m)
		var err error
		switch path {
		case "session":
			err = m.Destroy(t.Context(), "sess-1")
		case "reason":
			err = m.DestroyWithReason(t.Context(), "sess-1", "test")
		case "prefix":
			delete(m.instances, "sess-1")
			delete(m.instancesBySandbox, "sbx-1")
			err = m.DestroyBySessionPrefix(t.Context(), "sess-")
		case "shutdown":
			err = m.destroyAndMeterForShutdown(t.Context(), m.instances["sess-1"], "shutdown")
		case "reprovision":
			err = m.BackendDestroy(t.Context(), "sbx-1")
		}
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		var ok bool
		if err := m.db.Get(&ok, `SELECT (SELECT count(*)=1 AND max(tenant_id)='tenant-a' AND max(duration_seconds) BETWEEN 3600 AND 3610 FROM sandbox_usage_records)
   AND (SELECT count(*)=1 FROM billing_usage_records) AND lifecycle_state='terminated' AND billing_started_at IS NULL FROM sandbox_instances WHERE id='sbx-1'`); err != nil || !ok {
			t.Errorf("%s: lost durable allocation: %v", path, err)
		}
	}
}

func TestPGStaleDirectCleanupLeavesReplacementAlone(t *testing.T) {
	b := &teardownBackend{}
	m := newTeardownManager(t, b, LifecycleRunning)
	runningInstance(m)
	m.instances["sess-1"].BillingStartedAt = time.Now().Add(-24 * time.Hour)
	if err := m.Destroy(t.Context(), "sess-1"); err == nil || b.destroys != 0 {
		t.Fatalf("stale cleanup reached backend: %d destroys, %v", b.destroys, err)
	}
}

func TestPGStartupWriteCannotReopenOrRepriceClosingWindow(t *testing.T) {
	m := newTeardownManager(t, &teardownBackend{}, LifecycleStopping)
	var start time.Time
	if err := m.db.Get(&start, `UPDATE sandbox_instances SET billing_ended_at=NOW() WHERE id='sbx-1' RETURNING billing_started_at`); err != nil {
		t.Fatal(err)
	}
	runningInstance(m)
	inst := m.instancesBySandbox["sbx-1"]
	inst.Backend = "docker"
	inst.Config.Image = "img"
	inst.Config.CPULimit = 8
	inst.BillingStartedAt = start
	m.persistInstance(inst)
	inst.BillingStartedAt = start.Add(time.Minute)
	m.persistInstance(inst)
	var ok bool
	if err := m.db.Get(&ok, `SELECT billing_started_at=$1 AND billing_ended_at IS NOT NULL AND (config->>'cpu_limit')::int=1
   FROM sandbox_instances WHERE id='sbx-1'`, start); err != nil || !ok {
		t.Fatalf("restored cache displaced a pinned window: %v", err)
	}
}

func TestPGRestoreOfAlreadySettledStartIsIgnored(t *testing.T) {
	m := newTeardownManager(t, &teardownBackend{}, LifecycleRunning)
	runningInstance(m)
	inst := m.instances["sess-1"]
	inst.Config.Image = "img"
	inst.Backend = "docker"
	if err := m.db.Get(&inst.BillingStartedAt, "SELECT billing_started_at FROM sandbox_instances WHERE id='sbx-1'"); err != nil {
		t.Fatal(err)
	}
	if err := m.Destroy(t.Context(), "sess-1"); err != nil {
		t.Fatal(err)
	}
	// A late cache write bearing the same start must not turn on live accrual,
	// including between the ledger commit and a subsequent lifecycle update.
	m.persistInstance(inst)
	var ok bool
	if err := m.db.Get(&ok, `SELECT billing_started_at IS NULL AND destroyed_at IS NOT NULL AND lifecycle_state='terminated'
   AND NOT EXISTS(SELECT 1 FROM sandbox_workspace_purges) FROM sandbox_instances WHERE id='sbx-1'`); err != nil || !ok {
		t.Fatalf("closed allocation became live again: %v", err)
	}
}

func TestPGReaperClosesMissingComputeBeforeHoldingWorkspace(t *testing.T) {
	b := &teardownBackend{ambiguous: true}
	m := newTeardownManager(t, b, LifecycleStopping)
	pgscratch.MustExec(t, m.db, `UPDATE sandbox_instances SET workspace_archive_ref='objstore:v1:k#sha256=a&size=1',
    updated_at=NOW()-INTERVAL '30 minutes' WHERE id='sbx-1'`)
	setTestWorkspaceStore(m, newFakeWorkspaceStore(&callLog{}))
	r := &Reaper{manager: m}
	r.sweep()
	if got := stateOf(t, m, "sbx-1"); got != LifecycleStopping {
		t.Errorf("unreachable backend parked a billable run: %s", got)
	}
	b.ambiguous = false
	r.sweep()
	var ok bool
	if err := m.db.Get(&ok, `SELECT (SELECT count(*)=1 FROM sandbox_usage_records)
  AND (SELECT count(*)=1 FROM billing_usage_records)
  AND billing_started_at IS NULL AND lifecycle_state='error' AND workspace_archive_ref IS NOT NULL
  FROM sandbox_instances WHERE id='sbx-1'`); err != nil || !ok {
		t.Fatalf("missing VM with a preserved workspace left open: %v", err)
	}
}
