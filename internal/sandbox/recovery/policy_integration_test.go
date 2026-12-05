package recovery

import (
	"context"
	"testing"
	"time"
)

func TestPolicyPostgresCrashReplaysOccurrenceAndStaleResultCannotAdvance(t *testing.T) {
	db := recoveryDB(t)
	r := NewRepository(db)
	ctx := context.Background()
	s := admission("unused").Scope
	p := BackupPolicy{Enabled: true, Interval: 24 * time.Hour, Retention: time.Hour, MaxRecoveryPoints: 3, MaxStoredBytes: GiB, MaxWorkBytes: GiB}
	if err := r.PutPolicy(ctx, s, "parent", "basic", p); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE sandbox_backup_policies SET next_capture_at=NOW()-INTERVAL '1 minute'`); err != nil {
		t.Fatal(err)
	}
	first, err := r.ClaimPolicies(ctx)
	if err != nil || len(first) != 1 {
		t.Fatalf("first claim: %+v %v", first, err)
	}
	if duplicate, err := r.ClaimPolicies(ctx); err != nil || len(duplicate) != 0 {
		t.Fatalf("live schedule lease duplicated: %+v %v", duplicate, err)
	}
	if _, err := db.Exec(`UPDATE sandbox_backup_policies SET claim_until=NOW()-INTERVAL '1 second'`); err != nil {
		t.Fatal(err)
	}
	retry, err := r.ClaimPolicies(ctx)
	if err != nil || len(retry) != 1 || !retry[0].Due.Equal(first[0].Due) {
		t.Fatalf("crash skipped an occurrence: %+v %v", retry, err)
	}
	if err := r.RecordPolicyResult(ctx, retry[0], "scheduled_capture_skipped"); err != nil {
		t.Fatal(err)
	}
	if due, err := r.ClaimPolicies(ctx); err != nil || len(due) != 0 {
		t.Fatalf("finished occurrence still due: %+v %v", due, err)
	}
	// A result from the expired lease cannot clear a newer failure or move time.
	var before, after time.Time
	if err := db.Get(&before, `SELECT next_capture_at FROM sandbox_backup_policies`); err != nil {
		t.Fatal(err)
	}
	if err := r.RecordPolicyResult(ctx, first[0], ""); err != nil {
		t.Fatal(err)
	}
	_, code, err := r.GetPolicy(ctx, s, "parent")
	if err != nil || code != "scheduled_capture_skipped" {
		t.Fatalf("stale result overwrote policy: %s %v", code, err)
	}
	if err := db.Get(&after, `SELECT next_capture_at FROM sandbox_backup_policies`); err != nil || !after.Equal(before) {
		t.Fatalf("stale result moved next occurrence: %v %v", after, err)
	}
	p.Enabled = false
	if err := r.PutPolicy(ctx, s, "parent", "basic", p); err != nil {
		t.Fatal(err)
	}
	if err := r.RecordPolicyResult(ctx, retry[0], "late error"); err != nil {
		t.Fatal(err)
	}
	if due, err := r.ClaimPolicies(ctx); err != nil || len(due) != 0 {
		t.Fatalf("stale result reenabled disabled policy: %+v %v", due, err)
	}
	// Admission success alone must not hide a later worker failure.
	_, err = db.Exec(`INSERT INTO sandbox_checkpoint_operations(id,tenant_id,instance_id,idempotency_key,request_sha256,kind,source_sandbox_id,source_incarnation,source_run_id,state)
 VALUES('scheduled','tenant','instance','schedule:parent:1',repeat('a',64),'capture','parent','inc','run','failed')`)
	if err != nil {
		t.Fatal(err)
	}
	_, code, err = r.GetPolicy(ctx, s, "parent")
	if err != nil || code != "scheduled_capture_failed" {
		t.Fatalf("worker failure hidden from policy: %s %v", code, err)
	}
}
