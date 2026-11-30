package recovery

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox/snapshot"
	"github.com/everstacklabs/everstack/internal/storage"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

func recoveryDB(t *testing.T) *sqlx.DB {
	t.Helper()
	dsn := os.Getenv("EVS_CHECKPOINT_TEST_DSN")
	if dsn == "" {
		t.Skip("EVS_CHECKPOINT_TEST_DSN required for real PostgreSQL tests")
	}
	admin, err := sqlx.Connect("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "recovery_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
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
	for _, name := range []string{"sandboxes_20260206000000", "sandbox_checkpoint_operations_20261130170500", "sandbox_recovery_catalog_20261130171000"} {
		b, err := os.ReadFile("../../database/migrations/sql/postgres/" + name + "/up.sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(string(b)); err != nil {
			t.Fatal(err)
		}
	}
	_, err = db.Exec(`ALTER TABLE sandbox_instances ADD COLUMN lifecycle_state TEXT DEFAULT 'running', ADD COLUMN workspace_incarnation TEXT DEFAULT 'incarnation', ADD COLUMN workspace_run_id TEXT DEFAULT 'run';
 INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,status) VALUES('parent','parent','tenant','instance','firecracker','image','running')`)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func admission(key string) CaptureAdmission {
	a, _ := ProposedAllowance("free")
	return CaptureAdmission{Scope: Scope{TenantID: "tenant", InstanceID: "instance", OrganizationID: "org"}, IdempotencyKey: key, RequestSHA256: strings.Repeat("a", 64), SourceID: "parent", Incarnation: "incarnation", RunID: "run", BackendRunID: "backend-run", ScanBytes: 1024, Retention: time.Hour, Allowance: a, SourceConfig: []byte(`{}`)}
}

func TestCapturePostgresAtomicBudgetOwnershipAndReplay(t *testing.T) {
	db := recoveryDB(t)
	repo := NewRepository(db)
	ctx := context.Background()
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, key := range []string{"one", "two"} {
		wg.Add(1)
		go func(key string) { defer wg.Done(); _, err := repo.AdmitCapture(ctx, admission(key)); results <- err }(key)
	}
	wg.Wait()
	close(results)
	passed, denied := 0, 0
	for err := range results {
		if err == nil {
			passed++
		} else if errors.Is(err, ErrBudget) {
			denied++
		} else {
			t.Fatal(err)
		}
	}
	if passed != 1 || denied != 1 {
		t.Fatalf("last reservation race: passed=%d denied=%d", passed, denied)
	}
	var key string
	if err := db.Get(&key, `SELECT idempotency_key FROM sandbox_checkpoint_operations`); err != nil {
		t.Fatal(err)
	}
	a := admission(key)
	first, err := repo.AdmitCapture(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	again, err := repo.AdmitCapture(ctx, a)
	if err != nil || again.ID != first.ID {
		t.Fatalf("retry changed operation: %+v %v", again, err)
	}
	a.RequestSHA256 = strings.Repeat("b", 64)
	if _, err = repo.AdmitCapture(ctx, a); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed intent admitted: %v", err)
	}
	for _, field := range []string{"tenant", "instance", "incarnation", "run"} {
		a := admission(field)
		switch field {
		case "tenant":
			a.Scope.TenantID = "foreign"
		case "instance":
			a.Scope.InstanceID = "foreign"
		case "incarnation":
			a.Incarnation = "old"
		case "run":
			a.RunID = "old"
		}
		if _, err := repo.AdmitCapture(ctx, a); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%s guard: %v", field, err)
		}
	}
}

type checkpointBlob struct {
	storage.BlobPlane
	mu      sync.Mutex
	objects map[string][]byte
}

func (b *checkpointBlob) Get(_ context.Context, _ string, key string) (*storage.ObjectReader, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	data, ok := b.objects[key]
	if !ok {
		return nil, storage.NewOperationError("get", storage.ErrorNotFound, false, "", 404)
	}
	return &storage.ObjectReader{ObjectInfo: storage.ObjectInfo{Key: key, SizeBytes: int64(len(data))}, Body: io.NopCloser(bytes.NewReader(append([]byte{}, data...)))}, nil
}
func (b *checkpointBlob) PutIfAbsent(_ context.Context, _ string, key string, body io.Reader, _ storage.PutOptions) (storage.ObjectInfo, error) {
	data, err := io.ReadAll(body)
	if err != nil {
		return storage.ObjectInfo{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.objects[key]; ok {
		return storage.ObjectInfo{}, storage.NewOperationError("put", storage.ErrorAlreadyExists, false, "", 409)
	}
	b.objects[key] = data
	return storage.ObjectInfo{Key: key, SizeBytes: int64(len(data)), Checksum: storage.NewSHA256Checksum(data)}, nil
}
func (b *checkpointBlob) Delete(_ context.Context, _ string, key string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.objects, key)
	return nil
}

type exportSource struct {
	data  string
	calls int
	err   error
}

func (s *exportSource) ExportFilesystem(_ context.Context, _, _, _ string, _ int64, w io.Writer) error {
	s.calls++
	if s.err != nil {
		return s.err
	}
	_, err := io.WriteString(w, s.data)
	return err
}

func TestCapturePostgresWorkerDedupRecoveryGCAndFencing(t *testing.T) {
	db := recoveryDB(t)
	repo := NewRepository(db)
	ctx := context.Background()
	scope := admission("").Scope
	blob := &checkpointBlob{objects: map[string][]byte{}}
	store := snapshot.NewFromObjectStore(blob, "test")
	runner := &exportSource{data: "files and installed tools"}
	worker := Worker{Repo: repo, Store: store, Runner: runner}
	op, err := repo.AdmitCapture(ctx, admission("one"))
	if err != nil {
		t.Fatal(err)
	}
	old, err := repo.Claim(ctx, "old")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE sandbox_checkpoint_operations SET lease_expires_at=NOW()-INTERVAL '1 second' WHERE id=$1`, op.ID); err != nil {
		t.Fatal(err)
	}
	current, err := repo.Claim(ctx, "old")
	if err != nil {
		t.Fatal(err)
	}
	c := snapshot.CheckpointChunk{SHA256: strings.Repeat("a", 64), EncodedSHA256: strings.Repeat("b", 64), LogicalBytes: 1, StoredBytes: 1}
	if _, err = repo.ClaimChunk(ctx, old, c); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale chunk claim accepted: %v", err)
	}
	if err = repo.Fail(ctx, old, 0); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale failure accepted: %v", err)
	}
	// Emulate a crash after immutable manifest publication and before catalog commit.
	m, err := store.PutFilesystemCheckpoint(ctx, op.ID, snapshot.CheckpointOwner{TenantID: "tenant", SandboxID: "parent", Incarnation: "incarnation", RunID: "run"}, strings.NewReader(runner.data), 1024, 1024, func(ctx context.Context, c snapshot.CheckpointChunk) (bool, error) {
		return repo.ClaimChunk(ctx, current, c)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = worker.Process(ctx, current); err != nil {
		t.Fatal(err)
	}
	if runner.calls != 0 {
		t.Fatal("crash recovery recaptured a different point in time")
	}
	if _, err = repo.Get(ctx, Scope{TenantID: "foreign", InstanceID: "instance"}, op.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("foreign checkpoint visible")
	}
	// A repeated image may reuse chunks with zero additional retained capacity.
	a := admission("two")
	a.Allowance.RetainedBytes = m.StoredBytes
	second, err := repo.AdmitCapture(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	active, err := repo.Claim(ctx, "worker")
	if err != nil {
		t.Fatal(err)
	}
	if active.ReservedBytes != 0 {
		t.Fatal("expected a zero new-byte reservation")
	}
	if err = worker.Process(ctx, active); err != nil {
		t.Fatal(err)
	}
	if err = repo.Delete(ctx, scope, op.ID); err != nil {
		t.Fatal(err)
	}
	if err = repo.Collect(ctx, store); err != nil {
		t.Fatal(err)
	}
	var restored bytes.Buffer
	if err = store.RestoreFilesystemCheckpoint(ctx, "tenant", second.ID, &restored); err != nil || restored.String() != runner.data {
		t.Fatalf("GC removed shared chunk: %v", err)
	}
	var charged int64
	if err = db.Get(&charged, `SELECT COALESCE(SUM(quantity),0) FROM sandbox_recovery_usage WHERE meter='materialized_bytes'`); err != nil || charged != int64(len(runner.data)) {
		t.Fatalf("duplicate work meter: %d %v", charged, err)
	}
	if err = repo.Delete(ctx, scope, second.ID); err != nil {
		t.Fatal(err)
	}
	if err = repo.Collect(ctx, store); err != nil {
		t.Fatal(err)
	}
	if len(blob.objects) != 0 {
		t.Fatalf("unreferenced objects leaked: %d", len(blob.objects))
	}
}

func TestCapturePostgresFailureHasNoSuccessfulWorkMeter(t *testing.T) {
	db := recoveryDB(t)
	repo := NewRepository(db)
	ctx := context.Background()
	op, err := repo.AdmitCapture(ctx, admission("fail"))
	if err != nil {
		t.Fatal(err)
	}
	claim, err := repo.Claim(ctx, "worker")
	if err != nil {
		t.Fatal(err)
	}
	w := Worker{Repo: repo, Store: snapshot.NewFromObjectStore(&checkpointBlob{objects: map[string][]byte{}}, "test"), Runner: &exportSource{err: errors.New("disk unavailable")}}
	if err = w.Process(ctx, claim); err == nil {
		t.Fatal("failed export succeeded")
	}
	op, err = repo.GetOperation(ctx, admission("").Scope, op.ID)
	if err != nil || op.State != "failed" || op.ReservedBytes != 0 {
		t.Fatalf("reservation not released: %+v %v", op, err)
	}
	var n int
	if err = db.Get(&n, `SELECT COUNT(*) FROM sandbox_recovery_usage`); err != nil || n != 0 {
		t.Fatalf("failed work metered: %d %v", n, err)
	}
}

func TestCheckpointPostgresRestorePinAndStorageMeter(t *testing.T) {
	db := recoveryDB(t)
	repo := NewRepository(db)
	ctx := context.Background()
	scope := admission("").Scope
	blob := &checkpointBlob{objects: map[string][]byte{}}
	store := snapshot.NewFromObjectStore(blob, "test")
	worker := Worker{Repo: repo, Store: store, Runner: &exportSource{data: "restorable filesystem"}}
	op, err := repo.AdmitCapture(ctx, admission("capture"))
	if err != nil {
		t.Fatal(err)
	}
	claim, err := repo.Claim(ctx, "worker")
	if err != nil {
		t.Fatal(err)
	}
	if err = worker.Process(ctx, claim); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	if _, err = db.Exec(`UPDATE sandbox_checkpoints SET created_at=$1`, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	usage, _, _, err := repo.MonthUsage(ctx, scope, now, GiB)
	if err != nil {
		t.Fatal(err)
	}
	var size int64
	if err = db.Get(&size, `SELECT stored_bytes FROM sandbox_checkpoint_chunks`); err != nil {
		t.Fatal(err)
	}
	if usage.RetainedByteSeconds != fmt.Sprint(size*60) {
		t.Fatalf("wrong unique storage integral: %+v size=%d", usage, size)
	}
	_, err = db.Exec(`INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,status,lifecycle_state) VALUES('child','child','tenant','instance','firecracker','image','pending','pending')`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO sandbox_checkpoint_operations(id,tenant_id,instance_id,idempotency_key,request_sha256,kind,source_sandbox_id,source_incarnation,source_run_id,child_sandbox_id,checkpoint_id) VALUES('restore','tenant','instance','restore',repeat('b',64),'restore','parent','incarnation','run','child',$1)`, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.Delete(ctx, scope, op.ID); err != nil {
		t.Fatal(err)
	}
	if err = repo.Collect(ctx, store); err != nil {
		t.Fatal(err)
	}
	if err = store.RestoreFilesystemCheckpoint(ctx, "tenant", op.ID, io.Discard); err != nil {
		t.Fatalf("GC removed pending restore's point: %v", err)
	}
	if _, err = db.Exec(`UPDATE sandbox_instances SET lifecycle_state='running' WHERE id='child'`); err != nil {
		t.Fatal(err)
	}
	if err = repo.Collect(ctx, store); err != nil {
		t.Fatal(err)
	}
	if len(blob.objects) != 0 {
		t.Fatal("completed restore retained unnecessary objects")
	}
	if err = repo.Collect(ctx, store); err != nil {
		t.Fatal(err)
	}
	var intervals int
	if err = db.Get(&intervals, `SELECT COUNT(*) FROM sandbox_recovery_storage_intervals`); err != nil || intervals != 1 {
		t.Fatalf("GC lost or repeated storage interval: %d %v", intervals, err)
	}
}

func TestCapturePostgresRechecksRunAndWorkBudget(t *testing.T) {
	for _, scenario := range []string{"changed run", "work budget"} {
		t.Run(scenario, func(t *testing.T) {
			db := recoveryDB(t)
			repo := NewRepository(db)
			ctx := context.Background()
			a := admission(scenario)
			if scenario == "work budget" {
				a.Allowance.WorkBytes = 1
			}
			if _, err := repo.AdmitCapture(ctx, a); err != nil {
				t.Fatal(err)
			}
			op, err := repo.Claim(ctx, "worker")
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "changed run" {
				if _, err = db.Exec(`UPDATE sandbox_instances SET workspace_run_id='new-run' WHERE id='parent'`); err != nil {
					t.Fatal(err)
				}
			}
			runner := &exportSource{data: "new files"}
			w := Worker{Repo: repo, Store: snapshot.NewFromObjectStore(&checkpointBlob{objects: map[string][]byte{}}, "test"), Runner: runner}
			if err = w.Process(ctx, op); err == nil {
				t.Fatal("unprotected capture committed")
			}
			if scenario == "changed run" && runner.calls != 0 {
				t.Fatal("captured a different source run")
			}
			var n int
			if err = db.Get(&n, `SELECT COUNT(*) FROM sandbox_checkpoints`); err != nil || n != 0 {
				t.Fatalf("failed capture published catalog: %d %v", n, err)
			}
			if err = db.Get(&n, `SELECT COUNT(*) FROM sandbox_recovery_usage`); err != nil || n != 0 {
				t.Fatalf("failed work was metered: %d %v", n, err)
			}
		})
	}
}
