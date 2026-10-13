package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/sandbox/snapshot"
	"github.com/everstacklabs/everstack/internal/storage"
)

// workspaceFakeBackend implements Backend + Snapshotter and records the
// order of side effects so tests can assert "upload before destroy".
type workspaceFakeBackend struct {
	Backend
	log *callLog

	tarball     []byte
	snapshotErr error
	guestGone   bool
	restored    []byte
	created     int
	destroyed   int
}

type callLog struct {
	mu    sync.Mutex
	calls []string
}

func (l *callLog) add(c string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, c)
}

func (l *callLog) index(c string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, v := range l.calls {
		if v == c {
			return i
		}
	}
	return -1
}

func (b *workspaceFakeBackend) Name() string { return "workspace-fake" }

func (b *workspaceFakeBackend) Snapshot(_ context.Context, _ string, _ string, destPath string) error {
	b.log.add("snapshot")
	if b.snapshotErr != nil {
		return b.snapshotErr
	}
	return os.WriteFile(destPath, b.tarball, 0o600)
}

func (b *workspaceFakeBackend) Restore(_ context.Context, _ string, srcPath string, _ string) error {
	b.log.add("restore")
	data, err := os.ReadFile(srcPath)
	if err != nil {
		return err
	}
	b.restored = data
	return nil
}

func (b *workspaceFakeBackend) Create(_ context.Context, id string, _ InstanceConfig) (*Instance, error) {
	b.log.add("create")
	b.created++
	return &Instance{ID: id, ContainerID: "c-" + id}, nil
}

func (b *workspaceFakeBackend) Destroy(context.Context, string) error {
	b.log.add("destroy")
	b.destroyed++
	return nil
}

func (b *workspaceFakeBackend) Status(_ context.Context, id string) (*Instance, error) {
	if b.guestGone {
		return nil, errors.New("sandbox not found")
	}
	return &Instance{ID: id}, nil
}

// fakeWorkspaceStore is a snapshot.Store + snapshot.WorkspaceStore whose
// objects live in memory keyed by tenant/sandbox.
type fakeWorkspaceStore struct {
	snapshot.Disabled
	log *callLog

	mu         sync.Mutex
	objects    map[string][]byte // ref key -> bytes
	generation int
	putErr     error
	getErr     error
	latestErr  error
	deletedBy  []string // "tenant/sandbox"
}

func newFakeWorkspaceStore(log *callLog) *fakeWorkspaceStore {
	return &fakeWorkspaceStore{log: log, objects: map[string][]byte{}}
}

func (s *fakeWorkspaceStore) PutWorkspace(_ context.Context, tenantID, sandboxID, localPath string) (snapshot.WorkspaceRef, error) {
	s.log.add("upload")
	if s.putErr != nil {
		return snapshot.WorkspaceRef{}, s.putErr
	}
	data, err := os.ReadFile(localPath)
	if err != nil {
		return snapshot.WorkspaceRef{}, err
	}
	sum := storage.NewSHA256Checksum(data).Value
	s.mu.Lock()
	s.generation++
	ref := snapshot.WorkspaceRef{
		Key:    fmt.Sprintf("%sg%03d.tar.gz", snapshot.WorkspacePrefix(tenantID, sandboxID), s.generation),
		SHA256: sum, SizeBytes: int64(len(data)),
	}
	s.objects[ref.Key] = data
	s.mu.Unlock()
	return ref, nil
}

func (s *fakeWorkspaceStore) GetWorkspace(_ context.Context, tenantID, sandboxID string, ref snapshot.WorkspaceRef, dst io.Writer) error {
	s.log.add("download")
	if s.getErr != nil {
		return s.getErr
	}
	if !strings.HasPrefix(ref.Key, snapshot.WorkspacePrefix(tenantID, sandboxID)) {
		return snapshot.ErrWorkspaceRefForeign
	}
	s.mu.Lock()
	data, ok := s.objects[ref.Key]
	s.mu.Unlock()
	if !ok {
		return snapshot.ErrSnapshotMissing
	}
	if storage.NewSHA256Checksum(data).Value != ref.SHA256 {
		return snapshot.ErrWorkspaceCorrupt
	}
	_, err := dst.Write(data)
	return err
}

func (s *fakeWorkspaceStore) PruneWorkspaces(_ context.Context, tenantID, sandboxID string, keep snapshot.WorkspaceRef) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.objects {
		if strings.HasPrefix(k, snapshot.WorkspacePrefix(tenantID, sandboxID)) && k != keep.Key {
			delete(s.objects, k)
		}
	}
	return nil
}

func (s *fakeWorkspaceStore) newestKey(tenantID, sandboxID string) string {
	newest := ""
	for k := range s.objects {
		if strings.HasPrefix(k, snapshot.WorkspacePrefix(tenantID, sandboxID)) && k > newest {
			newest = k
		}
	}
	return newest
}

func (s *fakeWorkspaceStore) LatestWorkspace(_ context.Context, tenantID, sandboxID string, dst io.Writer) (snapshot.WorkspaceRef, bool, error) {
	s.log.add("latest")
	if s.latestErr != nil {
		return snapshot.WorkspaceRef{}, false, s.latestErr
	}
	s.mu.Lock()
	k := s.newestKey(tenantID, sandboxID)
	data := s.objects[k]
	s.mu.Unlock()
	if k == "" {
		return snapshot.WorkspaceRef{}, false, nil
	}
	if _, err := dst.Write(data); err != nil {
		return snapshot.WorkspaceRef{}, false, err
	}
	return snapshot.WorkspaceRef{Key: k, SHA256: storage.NewSHA256Checksum(data).Value, SizeBytes: int64(len(data))}, true, nil
}

func (s *fakeWorkspaceStore) HasWorkspace(_ context.Context, tenantID, sandboxID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.newestKey(tenantID, sandboxID) != "", nil
}

func (s *fakeWorkspaceStore) Delete(_ context.Context, tenantID, sandboxID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deletedBy = append(s.deletedBy, tenantID+"/"+sandboxID)
	for k := range s.objects {
		if strings.HasPrefix(k, snapshot.WorkspacePrefix(tenantID, sandboxID)) {
			delete(s.objects, k)
		}
	}
	return nil
}

var _ snapshot.WorkspaceStore = (*fakeWorkspaceStore)(nil)

func newWorkspaceTestManager(t *testing.T, backend Backend) *SandboxManager {
	t.Helper()
	m := &SandboxManager{
		backend:            backend,
		instances:          map[string]*Instance{},
		instancesBySandbox: map[string]*Instance{},
		troopers:           map[string]*Instance{},
	}
	m.globalConfig.DataDir = t.TempDir()
	return m
}

func runningInstance(m *SandboxManager) {
	inst := &Instance{
		ID:     "sbx-1",
		Status: StatusRunning,
		Config: InstanceConfig{TenantID: "tenant-a", SessionID: "sess-1"},
	}
	m.instances["sess-1"] = inst
	m.instancesBySandbox["sbx-1"] = inst
}

func TestExecuteStopUploadsBeforeDestroy(t *testing.T) {
	log := &callLog{}
	backend := &workspaceFakeBackend{log: log, tarball: []byte("workspace-bytes")}
	m := newWorkspaceTestManager(t, backend)
	store := newFakeWorkspaceStore(log)
	setTestWorkspaceStore(m, store)
	runningInstance(m)

	ref, err := m.ExecuteStop(context.Background(), "sbx-1")
	if err != nil {
		t.Fatalf("ExecuteStop: %v", err)
	}
	parsed, ok, perr := snapshot.ParseWorkspaceRef(ref)
	if !ok || perr != nil {
		t.Fatalf("ExecuteStop returned %q, want an object-storage ref (err %v)", ref, perr)
	}
	if !strings.HasPrefix(parsed.Key, "tenants/tenant-a/sandboxes/sbx-1/workspace/") {
		t.Fatalf("ref key %q is not under the tenant's prefix", parsed.Key)
	}
	up, destroy := log.index("upload"), log.index("destroy")
	if up < 0 || destroy < 0 || up > destroy {
		t.Fatalf("call order %v: the upload must complete before the VM is destroyed", log.calls)
	}
	if _, err := os.Stat(filepath.Join(m.dataDir(), "sbx-1", "trooper.tar.gz")); !os.IsNotExist(err) {
		t.Fatalf("local tarball should be removed once the durable copy is verified (stat err %v)", err)
	}
}

func TestExecuteStopUploadFailureKeepsVMRunning(t *testing.T) {
	log := &callLog{}
	backend := &workspaceFakeBackend{log: log, tarball: []byte("workspace-bytes")}
	m := newWorkspaceTestManager(t, backend)
	store := newFakeWorkspaceStore(log)
	store.putErr = errors.New("r2 unavailable")
	setTestWorkspaceStore(m, store)
	runningInstance(m)

	ref, err := m.ExecuteStop(context.Background(), "sbx-1")
	if err == nil {
		t.Fatalf("ExecuteStop succeeded (ref %q) although the upload failed", ref)
	}
	if backend.destroyed != 0 {
		t.Fatalf("VM destroyed %d times after a failed upload; data would be lost", backend.destroyed)
	}
	if errors.Is(err, ErrWorkspaceTooLarge) || errors.Is(err, ErrWorkspaceRestoreFailed) {
		t.Fatalf("upload failure must be a retryable error, got %v", err)
	}
	if got := m.instancesBySandbox["sbx-1"].Status; got != StatusRunning {
		t.Fatalf("in-memory status = %q, want running", got)
	}
}

func TestExecuteStopRefusesOversizedWorkspace(t *testing.T) {
	t.Run("over the configured cap", func(t *testing.T) {
		log := &callLog{}
		backend := &workspaceFakeBackend{log: log, tarball: make([]byte, 4096)}
		m := newWorkspaceTestManager(t, backend)
		setTestWorkspaceStore(m, newFakeWorkspaceStore(log))
		m.SetWorkspaceMaxBytes(1024)
		runningInstance(m)

		_, err := m.ExecuteStop(context.Background(), "sbx-1")
		if !errors.Is(err, ErrWorkspaceTooLarge) {
			t.Fatalf("err = %v, want ErrWorkspaceTooLarge", err)
		}
		we, ok := AsWorkspaceError(err)
		if !ok || !strings.Contains(we.CustomerMessage, "limit") || strings.Contains(we.CustomerMessage, "\u2014") {
			t.Fatalf("customer message = %+v, want a plain size-limit message", we)
		}
		if log.index("upload") >= 0 || backend.destroyed != 0 {
			t.Fatalf("calls %v: an oversized workspace must not be uploaded or have its VM destroyed", log.calls)
		}
	})
	t.Run("transport refuses the archive", func(t *testing.T) {
		log := &callLog{}
		backend := &workspaceFakeBackend{log: log, snapshotErr: errors.New("snapshot: archive 2147483648 bytes exceeds cap 1073741824")}
		m := newWorkspaceTestManager(t, backend)
		setTestWorkspaceStore(m, newFakeWorkspaceStore(log))
		runningInstance(m)

		_, err := m.ExecuteStop(context.Background(), "sbx-1")
		if !errors.Is(err, ErrWorkspaceTooLarge) {
			t.Fatalf("err = %v, want ErrWorkspaceTooLarge", err)
		}
		if backend.destroyed != 0 {
			t.Fatal("VM destroyed after the transport refused an oversized archive")
		}
	})
}

func TestSetWorkspaceMaxBytesClampsToTransportCeiling(t *testing.T) {
	m := &SandboxManager{}
	if got := m.WorkspaceMaxBytes(); got != DefaultWorkspaceMaxBytes {
		t.Fatalf("default = %d, want %d", got, DefaultWorkspaceMaxBytes)
	}
	m.SetWorkspaceMaxBytes(10 << 30)
	if got := m.WorkspaceMaxBytes(); got != WorkspaceSnapshotTransportMaxBytes {
		t.Fatalf("clamped = %d, want %d", got, WorkspaceSnapshotTransportMaxBytes)
	}
	m.SetWorkspaceMaxBytes(256 << 20)
	if got := m.WorkspaceMaxBytes(); got != 256<<20 {
		t.Fatalf("set = %d, want %d", got, 256<<20)
	}
}

// Unconfigured object storage keeps today's behaviour: the local tarball
// path is the ref and the stop proceeds.
func TestExecuteStopUnconfiguredFallsBackToLocalTarball(t *testing.T) {
	log := &callLog{}
	backend := &workspaceFakeBackend{log: log, tarball: []byte("workspace-bytes")}
	m := newWorkspaceTestManager(t, backend)
	runningInstance(m)

	if m.WorkspacePersistenceConfigured() {
		t.Fatal("persistence reported configured with no store")
	}
	ref, err := m.ExecuteStop(context.Background(), "sbx-1")
	if err != nil {
		t.Fatalf("ExecuteStop: %v", err)
	}
	want := filepath.Join(m.dataDir(), "sbx-1", "trooper.tar.gz")
	if ref != want {
		t.Fatalf("ref = %q, want the local tarball path %q", ref, want)
	}
	if data, err := os.ReadFile(ref); err != nil || string(data) != "workspace-bytes" {
		t.Fatalf("local tarball not kept: %v", err)
	}
	if backend.destroyed != 1 {
		t.Fatalf("destroyed = %d, want 1", backend.destroyed)
	}
}

func newReviveManager(t *testing.T, backend Backend) (*SandboxManager, sqlmock.Sqlmock) {
	t.Helper()
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rawDB.Close() })
	cfg, _ := json.Marshal(InstanceConfig{TenantID: "tenant-a", SessionID: "sess-1"})
	mock.ExpectQuery(`SELECT config, image FROM sandbox_instances`).
		WithArgs("sbx-1").
		WillReturnRows(sqlmock.NewRows([]string{"config", "image"}).AddRow(cfg, "img"))
	m := newWorkspaceTestManager(t, backend)
	m.db = sqlx.NewDb(rawDB, "sqlmock")
	m.SetTenantTierResolver(func(string) string { return "enterprise" })
	return m, mock
}

func TestExecuteReviveRestoresVerifiedWorkspace(t *testing.T) {
	log := &callLog{}
	backend := &workspaceFakeBackend{log: log}
	m, _ := newReviveManager(t, backend)
	store := newFakeWorkspaceStore(log)
	setTestWorkspaceStore(m, store)

	src := filepath.Join(t.TempDir(), "w.tar.gz")
	_ = os.WriteFile(src, []byte("saved-workspace"), 0o600)
	ref, err := store.PutWorkspace(context.Background(), "tenant-a", "sbx-1", src)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := m.ExecuteRevive(context.Background(), "sbx-1", "", ref.String()); err != nil {
		t.Fatalf("ExecuteRevive: %v", err)
	}
	if string(backend.restored) != "saved-workspace" {
		t.Fatalf("restored %q, want the saved workspace", backend.restored)
	}
	if dl, create := log.index("download"), log.index("create"); dl < 0 || dl > create {
		t.Fatalf("calls %v: the workspace must be fetched and verified before the VM is created", log.calls)
	}
	if _, err := os.Stat(filepath.Join(m.dataDir(), "sbx-1", "workspace-restore.tar.gz")); !os.IsNotExist(err) {
		t.Fatal("downloaded restore tarball should be removed after the restore")
	}
}

func TestExecuteReviveFailsLoudlyWhenWorkspaceLost(t *testing.T) {
	validRef := snapshot.WorkspaceRef{
		Key:       snapshot.WorkspacePrefix("tenant-a", "sbx-1") + "g001.tar.gz",
		SHA256:    strings.Repeat("a", 64),
		SizeBytes: 10,
	}
	for _, tc := range []struct {
		name        string
		snapshotRef string
		archiveRef  string
		setup       func(*fakeWorkspaceStore)
		noStore     bool
	}{
		{name: "missing object", archiveRef: validRef.String()},
		{name: "checksum mismatch", archiveRef: validRef.String(), setup: func(s *fakeWorkspaceStore) {
			s.objects[validRef.Key] = []byte("not what was uploaded")
		}},
		{name: "ref belongs to another tenant", archiveRef: snapshot.WorkspaceRef{
			Key: snapshot.WorkspacePrefix("tenant-b", "sbx-1") + "g001.tar.gz", SHA256: validRef.SHA256, SizeBytes: 10,
		}.String()},
		{name: "legacy local tarball gone after a gateway restart", snapshotRef: "/tmp/everstack/sandboxes/sbx-1/trooper.tar.gz"},
		{name: "object ref but storage unconfigured", archiveRef: validRef.String(), noStore: true},
		{name: "malformed ref", archiveRef: "objstore:v1:broken"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := &callLog{}
			backend := &workspaceFakeBackend{log: log}
			m, _ := newReviveManager(t, backend)
			if !tc.noStore {
				store := newFakeWorkspaceStore(log)
				if tc.setup != nil {
					tc.setup(store)
				}
				setTestWorkspaceStore(m, store)
			}

			_, err := m.ExecuteRevive(context.Background(), "sbx-1", tc.snapshotRef, tc.archiveRef)
			if !errors.Is(err, ErrWorkspaceRestoreFailed) {
				t.Fatalf("err = %v, want ErrWorkspaceRestoreFailed", err)
			}
			we, ok := AsWorkspaceError(err)
			if !ok || we.CustomerMessage != RestoreFailedCustomerMessage {
				t.Fatalf("workspace error = %+v, want the customer restore-failed message", we)
			}
			if backend.created != 0 {
				t.Fatal("a VM was created even though the saved workspace could not be restored")
			}
		})
	}
}

func TestExecuteReviveTransientDownloadErrorIsRetryable(t *testing.T) {
	log := &callLog{}
	backend := &workspaceFakeBackend{log: log}
	m, _ := newReviveManager(t, backend)
	store := newFakeWorkspaceStore(log)
	store.getErr = errors.New("connection reset by peer")
	setTestWorkspaceStore(m, store)
	ref := snapshot.WorkspaceRef{Key: snapshot.WorkspacePrefix("tenant-a", "sbx-1") + "g001.tar.gz", SHA256: strings.Repeat("a", 64), SizeBytes: 1}

	_, err := m.ExecuteRevive(context.Background(), "sbx-1", "", ref.String())
	if err == nil || errors.Is(err, ErrWorkspaceRestoreFailed) {
		t.Fatalf("err = %v, want a retryable (non restore-failed) error", err)
	}
	if backend.created != 0 {
		t.Fatal("VM created before the workspace download succeeded")
	}
}

func TestExecuteReviveWithNoSavedWorkspaceBootsFresh(t *testing.T) {
	log := &callLog{}
	backend := &workspaceFakeBackend{log: log}
	m, _ := newReviveManager(t, backend)
	setTestWorkspaceStore(m, newFakeWorkspaceStore(log))

	if _, err := m.ExecuteRevive(context.Background(), "sbx-1", "", ""); err != nil {
		t.Fatalf("ExecuteRevive: %v", err)
	}
	if backend.created != 1 || log.index("restore") >= 0 {
		t.Fatalf("calls %v: want a fresh create with no restore", log.calls)
	}
}

func TestExecuteTerminateDeletesStoredWorkspace(t *testing.T) {
	log := &callLog{}
	backend := &workspaceFakeBackend{log: log}
	m := newWorkspaceTestManager(t, backend)
	store := newFakeWorkspaceStore(log)
	setTestWorkspaceStore(m, store)
	runningInstance(m)

	src := filepath.Join(t.TempDir(), "w.tar.gz")
	_ = os.WriteFile(src, []byte("saved"), 0o600)
	if _, err := store.PutWorkspace(context.Background(), "tenant-a", "sbx-1", src); err != nil {
		t.Fatal(err)
	}

	if err := m.ExecuteTerminate(context.Background(), "sbx-1"); err != nil {
		t.Fatalf("ExecuteTerminate: %v", err)
	}
	if len(store.deletedBy) != 1 || store.deletedBy[0] != "tenant-a/sbx-1" {
		t.Fatalf("deletes = %v, want one delete scoped to tenant-a/sbx-1", store.deletedBy)
	}
	if len(store.objects) != 0 {
		t.Fatalf("objects left after terminate: %v", store.objects)
	}
}

// setTestWorkspaceStore wires a store without starting the periodic VM
// snapshot scheduler that SetSnapshotStore launches.
func setTestWorkspaceStore(m *SandboxManager, store snapshot.Store) {
	m.r2SnapshotMu.Lock()
	m.r2Snapshots = store
	m.r2SnapshotMu.Unlock()
}

// The one-off reconcile script writes the same customer message and error
// code as the reconciler; keep them in lockstep.
func TestLostWorkspaceScriptMatchesRestoreFailedOutcome(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "scripts", "db", "sandbox-mark-lost-workspaces.sql"))
	if err != nil {
		t.Fatalf("read script: %v", err)
	}
	script := string(data)
	if !strings.Contains(script, "'"+RestoreFailedCustomerMessage+"'") {
		t.Fatal("script error_reason differs from RestoreFailedCustomerMessage")
	}
	if !strings.Contains(script, "'"+WorkspaceErrorCodeRestoreFailed+": ") {
		t.Fatal("script error does not carry the restore-failed code the recovery checker skips")
	}
}

// Lost write-back: a previous stop attempt uploaded and verified the
// workspace and destroyed the VM, but the row write failed. The retry finds
// the guest gone and must adopt that upload, not report "nothing saved".
func TestExecuteStopRetryAdoptsWorkspaceAfterLostWriteBack(t *testing.T) {
	log := &callLog{}
	backend := &workspaceFakeBackend{log: log, snapshotErr: errors.New("dial unix vsock.sock: connect: no such file"), guestGone: true}
	m := newWorkspaceTestManager(t, backend)
	store := newFakeWorkspaceStore(log)
	setTestWorkspaceStore(m, store)
	runningInstance(m)

	src := filepath.Join(t.TempDir(), "w.tar.gz")
	_ = os.WriteFile(src, []byte("uploaded-by-first-attempt"), 0o600)
	uploaded, err := store.PutWorkspace(context.Background(), "tenant-a", "sbx-1", src)
	if err != nil {
		t.Fatal(err)
	}

	ref, err := m.ExecuteStop(context.Background(), "sbx-1")
	if err != nil {
		t.Fatalf("ExecuteStop: %v", err)
	}
	if ref != uploaded.String() {
		t.Fatalf("ref = %q, want the already-uploaded generation %q", ref, uploaded.String())
	}
}

// The wake-side safety net: a sleeping row with no ref but a verified
// generation in storage restores that generation instead of booting empty.
func TestExecuteReviveAdoptsUnreferencedGeneration(t *testing.T) {
	log := &callLog{}
	backend := &workspaceFakeBackend{log: log}
	m, _ := newReviveManager(t, backend)
	store := newFakeWorkspaceStore(log)
	setTestWorkspaceStore(m, store)

	src := filepath.Join(t.TempDir(), "w.tar.gz")
	_ = os.WriteFile(src, []byte("orphaned-but-verified"), 0o600)
	if _, err := store.PutWorkspace(context.Background(), "tenant-a", "sbx-1", src); err != nil {
		t.Fatal(err)
	}

	if _, err := m.ExecuteRevive(context.Background(), "sbx-1", "", ""); err != nil {
		t.Fatalf("ExecuteRevive: %v", err)
	}
	if string(backend.restored) != "orphaned-but-verified" {
		t.Fatalf("restored %q, want the adopted generation", backend.restored)
	}
}

func TestExecuteReviveUnverifiableUnreferencedGenerationFailsLoudly(t *testing.T) {
	log := &callLog{}
	backend := &workspaceFakeBackend{log: log}
	m, _ := newReviveManager(t, backend)
	store := newFakeWorkspaceStore(log)
	store.latestErr = snapshot.ErrWorkspaceCorrupt
	setTestWorkspaceStore(m, store)

	_, err := m.ExecuteRevive(context.Background(), "sbx-1", "", "")
	if !errors.Is(err, ErrWorkspaceRestoreFailed) {
		t.Fatalf("err = %v, want ErrWorkspaceRestoreFailed", err)
	}
	if backend.created != 0 {
		t.Fatal("VM created although the stored workspace could not be verified")
	}
}

func TestReleaseConsumedWorkspaceDeletesGenerations(t *testing.T) {
	log := &callLog{}
	m := newWorkspaceTestManager(t, &workspaceFakeBackend{log: log})
	store := newFakeWorkspaceStore(log)
	setTestWorkspaceStore(m, store)
	src := filepath.Join(t.TempDir(), "w.tar.gz")
	_ = os.WriteFile(src, []byte("consumed"), 0o600)
	if _, err := store.PutWorkspace(context.Background(), "tenant-a", "sbx-1", src); err != nil {
		t.Fatal(err)
	}
	if err := m.ReleaseConsumedWorkspace(context.Background(), "sbx-1", "tenant-a"); err != nil {
		t.Fatal(err)
	}
	if has, _ := store.HasWorkspace(context.Background(), "tenant-a", "sbx-1"); has {
		t.Fatal("consumed generation still stored after release")
	}
}

// The legacy reaper must never fail or terminate a sandbox while storage
// holds its only workspace copy; it marks the sandbox for attention.
func TestReaperHoldsSandboxWithStoredWorkspace(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	log := &callLog{}
	m := newWorkspaceTestManager(t, &workspaceFakeBackend{log: log})
	m.db = sqlx.NewDb(rawDB, "sqlmock")
	store := newFakeWorkspaceStore(log)
	setTestWorkspaceStore(m, store)

	mock.ExpectQuery(`SELECT tenant_id FROM sandbox_instances`).WithArgs("sbx-empty").
		WillReturnRows(sqlmock.NewRows([]string{"tenant_id"}).AddRow("tenant-a"))
	if m.holdForAttentionIfWorkspaceStored(context.Background(), "sbx-empty") {
		t.Fatal("held a sandbox with nothing stored")
	}

	src := filepath.Join(t.TempDir(), "w.tar.gz")
	_ = os.WriteFile(src, []byte("only-copy"), 0o600)
	if _, err := store.PutWorkspace(context.Background(), "tenant-a", "sbx-1", src); err != nil {
		t.Fatal(err)
	}
	mock.ExpectQuery(`SELECT tenant_id FROM sandbox_instances`).WithArgs("sbx-1").
		WillReturnRows(sqlmock.NewRows([]string{"tenant_id"}).AddRow("tenant-a"))
	mock.ExpectExec(`UPDATE sandbox_instances[\s\S]*lifecycle_state = 'error'`).
		WithArgs("sbx-1", sqlmock.AnyArg(), NeedsAttentionWorkspaceMessage).
		WillReturnResult(sqlmock.NewResult(0, 1))
	if !m.holdForAttentionIfWorkspaceStored(context.Background(), "sbx-1") {
		t.Fatal("sandbox with a stored workspace was not held")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	if stuckTransitionAfter <= 11*time.Minute {
		t.Fatalf("stuck threshold %s must exceed the 6 min lease plus 5 min transfer budget", stuckTransitionAfter)
	}
}
