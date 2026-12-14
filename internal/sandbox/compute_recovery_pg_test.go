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
