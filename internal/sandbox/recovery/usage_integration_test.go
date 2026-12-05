package recovery

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestStoragePostgresAllowanceIsContinuousAndSharedAcrossAliases(t *testing.T) {
	db := recoveryDB(t)
	r := NewRepository(db)
	now := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	// Two aliases each retain 8 GiB during the same last minute.
	// The 10 GiB pool is shared and idle time earlier in the month is not credit.
	for _, tenant := range []string{"tenant", "alias", "foreign"} {
		_, err := db.Exec(`INSERT INTO sandbox_checkpoints(id,tenant_id,source_sandbox_id,source_incarnation,source_run_id,manifest,source_config,created_at,expires_at)
 VALUES($1,$1,'parent','inc','run','{}','{}',$2,$3)`, tenant, now.Add(-time.Minute), now)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(`INSERT INTO sandbox_recovery_retention_refs(tenant_id,checkpoint_id,sha256,stored_bytes) VALUES($1,$1,'chunk',$2)`, tenant, 8*GiB); err != nil {
			t.Fatal(err)
		}
	}
	usage, _, _, err := r.MonthUsage(context.Background(), Scope{TenantID: "tenant", Aliases: []string{"alias"}}, now, 10*GiB)
	if err != nil {
		t.Fatal(err)
	}
	if usage.RetainedByteSeconds != fmt.Sprint(16*GiB*60) || usage.StorageOverageByteSeconds != fmt.Sprint(6*GiB*60) {
		t.Fatalf("storage allowance was banked, duplicated or crossed tenants: %+v", usage)
	}
}

func TestStoragePostgresDedupGapsAndDeletionIgnoreGCLag(t *testing.T) {
	db := recoveryDB(t)
	r := NewRepository(db)
	now := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	// Two overlapping points share the first 90 seconds. The last point is
	// deleted early, with a 30-second gap before it. No physical GC is run.
	for i, interval := range [][3]int{{-240, -180, 0}, {-210, -150, 0}, {-120, 0, -60}} {
		id := fmt.Sprint(i)
		var deleted any
		if interval[2] != 0 {
			deleted = now.Add(time.Duration(interval[2]) * time.Second)
		}
		_, err := db.Exec(`INSERT INTO sandbox_checkpoints(id,tenant_id,source_sandbox_id,source_incarnation,source_run_id,manifest,source_config,created_at,expires_at,deleted_at)
 VALUES($1,'tenant','parent','inc','run','{}','{}',$2,$3,$4)`, id, now.Add(time.Duration(interval[0])*time.Second), now.Add(time.Duration(interval[1])*time.Second), deleted)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(`INSERT INTO sandbox_recovery_retention_refs(tenant_id,checkpoint_id,sha256,stored_bytes) VALUES('tenant',$1,'shared',100)`, id); err != nil {
			t.Fatal(err)
		}
	}
	usage, _, _, err := r.MonthUsage(context.Background(), Scope{TenantID: "tenant"}, now, 0)
	if err != nil {
		t.Fatal(err)
	}
	if usage.RetainedByteSeconds != "15000" || usage.StorageOverageByteSeconds != "15000" {
		t.Fatalf("charged duplicate bytes, gaps or deletion lag: %+v", usage)
	}
}
