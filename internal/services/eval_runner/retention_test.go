package eval_runner

import (
	"context"
	"errors"
	"testing"
	"time"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/retention"
)

func TestProtectedEvaluationCannotReachDatabaseOrExecutor(t *testing.T) {
	ctx := retention.WithPolicy(t.Context(), true)
	if err := (&Scheduler{}).executeSchedule(ctx, scheduleRow{TenantID: "tenant"}, time.Now()); !errors.Is(err, retention.ErrContentPersistence) {
		t.Fatalf("scheduler: %v", err)
	}
	r := &Runner{}
	r.tick(ctx)
	run := evalRunRow{TenantID: "tenant"}
	if err := r.processRun(ctx, run, 1); !errors.Is(err, retention.ErrContentPersistence) {
		t.Fatalf("run: %v", err)
	}
	if err := r.writeItemResult(ctx, run, "item", 1, evalItemResult{}); !errors.Is(err, retention.ErrContentPersistence) {
		t.Fatalf("result: %v", err)
	}
}

func TestPGRetentionChecksEachTenantBeforeLease(t *testing.T) {
	h := newLeaseHarness(t)
	db := h.openDB(t)
	defer db.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	protected := h.insertRun(ctx, t, db, "pending", 1)
	unresolved := h.insertRun(ctx, t, db, "pending", 1)
	ordinary := h.insertRun(ctx, t, db, "pending", 1)
	retention.SetResolver(func(ctx context.Context) (bool, error) {
		switch contextkeys.ExtractTenantID(ctx) {
		case protected.TenantID:
			return true, nil
		case ordinary.TenantID:
			return false, nil
		default:
			return false, errors.New("unresolved")
		}
	})
	t.Cleanup(func() { retention.SetResolver(nil) })
	r := newLeaseTestRunner(db, "worker-policy")
	r.claimBatch = 1
	claims, err := r.claimRuns(ctx)
	if err != nil || len(claims) != 1 || claims[0].ID != ordinary.ID {
		t.Fatalf("wanted only the eligible tenant, got %+v, %v", claims, err)
	}
	var unclaimed int
	if err := db.GetContext(ctx, &unclaimed, `SELECT COUNT(*) FROM eval_runs WHERE id IN ($1,$2) AND lease_epoch=0 AND lease_owner IS NULL AND status='pending'`, protected.ID, unresolved.ID); err != nil || unclaimed != 2 {
		t.Fatalf("protected or unresolved lease modified: untouched=%d, %v", unclaimed, err)
	}
}

func TestLiveRuleResolvesRetentionWithRuleOwner(t *testing.T) {
	retention.SetResolver(func(ctx context.Context) (bool, error) {
		return contextkeys.ExtractTenantID(ctx) != "eligible", nil
	})
	t.Cleanup(func() { retention.SetResolver(nil) })
	r := &Runner{}
	if _, err := r.ExecuteSamplingRule(t.Context(), "protected", "test"); !errors.Is(err, retention.ErrContentPersistence) {
		t.Fatalf("protected: %v", err)
	}
	if _, err := r.ExecuteSamplingRule(t.Context(), "eligible", "test"); !errors.Is(err, ErrTrafficUnavailable) {
		t.Fatalf("expected tenant check to pass before store check: %v", err)
	}
}
