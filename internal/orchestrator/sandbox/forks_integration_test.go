package lifecycle

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	runtimesandbox "github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

func forkTestDB(t *testing.T) *sqlx.DB {
	t.Helper()
	dsn := os.Getenv("EVS_CHECKPOINT_TEST_DSN")
	if dsn == "" {
		t.Skip("EVS_CHECKPOINT_TEST_DSN is required for PostgreSQL concurrency tests")
	}
	admin, err := sqlx.Connect("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "fork_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err = admin.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sqlx.Connect("postgres", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(); admin.Exec(`DROP SCHEMA ` + schema + ` CASCADE`); admin.Close() })
	base, err := os.ReadFile("../../database/migrations/sql/postgres/sandboxes_20260206000000/up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(string(base)); err != nil {
		t.Fatal(err)
	}
	// The lifecycle columns used by admission, on top of the real base schema.
	_, err = db.Exec(`ALTER TABLE sandbox_instances
 ADD COLUMN lifecycle_state TEXT DEFAULT 'running', ADD COLUMN desired_state TEXT DEFAULT 'running',
 ADD COLUMN name TEXT DEFAULT '', ADD COLUMN updated_at TIMESTAMPTZ DEFAULT NOW(),
 ADD COLUMN reconcile_after TIMESTAMPTZ DEFAULT NOW(), ADD COLUMN reconcile_attempts INT DEFAULT 0,
 ADD COLUMN persistent BOOLEAN DEFAULT FALSE, ADD COLUMN short_code TEXT UNIQUE,
 ADD COLUMN labels JSONB DEFAULT '{}', ADD COLUMN auto_archive_after_days INT,
 ADD COLUMN auto_delete_after_days INT, ADD COLUMN auto_stop_minutes INT,
 ADD COLUMN auto_archive_minutes INT, ADD COLUMN auto_delete_minutes INT,
 ADD COLUMN billing_started_at TIMESTAMPTZ, ADD COLUMN billing_ended_at TIMESTAMPTZ,
 ADD COLUMN workspace_incarnation TEXT DEFAULT gen_random_uuid()::text,
 ADD COLUMN workspace_run_id TEXT DEFAULT gen_random_uuid()::text`)
	if err != nil {
		t.Fatal(err)
	}
	migration, err := os.ReadFile("../../database/migrations/sql/postgres/sandbox_checkpoint_operations_20261130170500/up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(string(migration)); err != nil {
		t.Fatal(err)
	}
	migration, err = os.ReadFile("../../database/migrations/sql/postgres/sandbox_recovery_catalog_20261130171000/up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(string(migration)); err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,status,workspace_incarnation,workspace_run_id)
 VALUES ('parent','parent','tenant','instance','firecracker','image','running','incarnation','run')`)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func forkAdmissionFixture(key string) (Row, ForkAdmission) {
	id := uuid.NewString()
	return Row{ID: "child_" + id, SessionID: id, TenantID: "tenant", Backend: "firecracker", Image: "image", Config: []byte(`{}`)}, ForkAdmission{OperationID: id, InstanceID: "instance", IdempotencyKey: key, RequestSHA256: strings.Repeat("a", 64), SourceID: "parent", SourceIncarnation: "incarnation", SourceRunID: "run", ReservedBytes: 1024}
}

func TestForkPostgresAtomicQuotaAndIdempotency(t *testing.T) {
	db := forkTestDB(t)
	repo := NewRepository(db)
	scope := runtimesandbox.TenantScope{}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, key := range []string{"first", "second"} {
		wg.Add(1)
		go func(key string) {
			defer wg.Done()
			row, a := forkAdmissionFixture(key)
			_, err := repo.InsertFork(context.Background(), row, a, 2, scope)
			errs <- err
		}(key)
	}
	wg.Wait()
	close(errs)
	passed, limited := 0, 0
	for err := range errs {
		if err == nil {
			passed++
		} else if errors.Is(err, runtimesandbox.ErrConcurrentSandboxLimit) {
			limited++
		} else {
			t.Fatal(err)
		}
	}
	if passed != 1 || limited != 1 {
		t.Fatalf("last slot race: passed=%d limited=%d", passed, limited)
	}
	var key string
	if err := db.Get(&key, `SELECT idempotency_key FROM sandbox_checkpoint_operations`); err != nil {
		t.Fatal(err)
	}
	before, err := repo.GetFork(context.Background(), "tenant", "instance", key)
	if err != nil {
		t.Fatal(err)
	}
	row, a := forkAdmissionFixture(key)
	after, err := repo.InsertFork(context.Background(), row, a, 2, scope)
	if err != nil || after.ChildID != before.ChildID {
		t.Fatalf("retry allocated another child: %+v %v", after, err)
	}
	a.RequestSHA256 = strings.Repeat("b", 64)
	if _, err := repo.InsertFork(context.Background(), row, a, 2, scope); !errors.Is(err, ErrForkIdempotencyConflict) {
		t.Fatalf("changed request accepted: %v", err)
	}
	if _, err := repo.GetRestore(context.Background(), "tenant", "instance", key); !errors.Is(err, ErrForkIdempotencyConflict) {
		t.Fatalf("cross-operation key was not a conflict: %v", err)
	}
	a.CheckpointID = "different-kind"
	if _, err := repo.InsertFork(context.Background(), row, a, 2, scope); !errors.Is(err, ErrForkIdempotencyConflict) {
		t.Fatalf("cross-operation admission was not a conflict: %v", err)
	}
}

func TestForkPostgresOwnerAndRunIsolation(t *testing.T) {
	db := forkTestDB(t)
	repo := NewRepository(db)
	for _, field := range []string{"tenant", "instance", "incarnation", "run"} {
		row, a := forkAdmissionFixture(field)
		switch field {
		case "tenant":
			row.TenantID = "foreign"
		case "instance":
			a.InstanceID = "foreign"
		case "incarnation":
			a.SourceIncarnation = "old"
		case "run":
			a.SourceRunID = "old"
		}
		if _, err := repo.InsertFork(context.Background(), row, a, 10, runtimesandbox.TenantScope{}); err == nil {
			t.Fatalf("admitted mismatched %s", field)
		}
	}
	var count int
	if err := db.Get(&count, `SELECT count(*) FROM sandbox_checkpoint_operations`); err != nil || count != 0 {
		t.Fatalf("rejected requests left operations: %d %v", count, err)
	}
}

func TestRestorePostgresOutlivesParentAndReservesSlotOnce(t *testing.T) {
	db := forkTestDB(t)
	repo := NewRepository(db)
	ctx := context.Background()
	_, err := db.Exec(`INSERT INTO sandbox_checkpoints(id,tenant_id,instance_id,source_sandbox_id,source_incarnation,source_run_id,manifest,source_config,expires_at) VALUES('point','tenant','instance','parent','incarnation','run','{}','{}',NOW()+INTERVAL '1 hour'); DELETE FROM sandbox_instances WHERE id='parent'`)
	if err != nil {
		t.Fatal(err)
	}
	row, a := forkAdmissionFixture("restore")
	a.CheckpointID = "point"
	a.WorkLimit = 1024
	original, err := repo.InsertFork(ctx, row, a, 1, runtimesandbox.TenantScope{})
	if err != nil {
		t.Fatal(err)
	}
	replay, err := repo.InsertFork(ctx, row, a, 1, runtimesandbox.TenantScope{})
	if err != nil || replay.ChildID != original.ChildID {
		t.Fatalf("restore replay: %+v %v", replay, err)
	}
	row2, a2 := forkAdmissionFixture("other")
	a2.CheckpointID = "point"
	a2.WorkLimit = 4096
	if _, err = repo.InsertFork(ctx, row2, a2, 1, runtimesandbox.TenantScope{}); !errors.Is(err, runtimesandbox.ErrConcurrentSandboxLimit) {
		t.Fatalf("restore skipped compute quota: %v", err)
	}
	for _, field := range []string{"tenant", "instance", "expired"} {
		row, a := forkAdmissionFixture(field)
		a.CheckpointID = "point"
		a.WorkLimit = 4096
		if field == "tenant" {
			row.TenantID = "foreign"
		}
		if field == "instance" {
			a.InstanceID = "foreign"
		}
		if field == "expired" {
			if _, err = db.Exec(`UPDATE sandbox_checkpoints SET expires_at=NOW()-INTERVAL '1 second'`); err != nil {
				t.Fatal(err)
			}
		}
		if _, err = repo.InsertFork(ctx, row, a, 10, runtimesandbox.TenantScope{}); err == nil {
			t.Fatalf("restored %s point", field)
		}
	}
}
