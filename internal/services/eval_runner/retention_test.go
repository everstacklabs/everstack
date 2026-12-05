package eval_runner

import (
	"errors"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/retention"
)

func TestProtectedEvaluationCannotReachDatabaseOrExecutor(t *testing.T) {
	ctx := retention.WithPolicy(t.Context(), true)
	if err := (&Scheduler{}).executeSchedule(ctx, scheduleRow{TenantID: "tenant"}, time.Now()); !errors.Is(err, retention.ErrContentPersistence) {
		t.Fatalf("scheduler: %v", err)
	}
	r := &Runner{}
	run := evalRunRow{TenantID: "tenant"}
	if err := r.processRun(ctx, run, 1); !errors.Is(err, retention.ErrContentPersistence) {
		t.Fatalf("run: %v", err)
	}
	if err := r.writeItemResult(ctx, run, "item", 1, evalItemResult{}); !errors.Is(err, retention.ErrContentPersistence) {
		t.Fatalf("result: %v", err)
	}
}
