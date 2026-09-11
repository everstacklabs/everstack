package openaiapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	executorpkg "github.com/everstacklabs/everstack/internal/agents/openaiapi/executor"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
)

func openIsolatedHADB(t *testing.T, dsn string) *sqlx.DB {
	t.Helper()
	schema := "openai_ha_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	admin, err := sqlx.Connect("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = admin.Exec(`CREATE SCHEMA ` + schema); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		admin.Close()
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sqlx.Connect("pgx", u.String())
	if err != nil {
		_, _ = admin.Exec(`DROP SCHEMA ` + schema + ` CASCADE`)
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(); _, _ = admin.Exec(`DROP SCHEMA ` + schema + ` CASCADE`); admin.Close() })
	return db
}

type replicaExecutorBackend struct {
	mu                       sync.Mutex
	owner                    executorpkg.Ownership
	instance                 *sandbox.Instance
	executorStarts, destroys int
	files                    map[string][]byte
}

func (b *replicaExecutorBackend) Provision(context.Context, executorpkg.Ownership, string, sandbox.SandboxConfig) (*sandbox.Instance, error) {
	return b.instance, nil
}
func (b *replicaExecutorBackend) VerifyOwnership(_ context.Context, o executorpkg.Ownership, id string) error {
	if o != b.owner || id != b.instance.ID {
		return errors.New("foreign sandbox")
	}
	return nil
}
func (b *replicaExecutorBackend) Exec(ctx context.Context, o executorpkg.Ownership, id string, c executorpkg.Command) (*sandbox.ExecResult, error) {
	if err := b.VerifyOwnership(ctx, o, id); err != nil {
		return nil, err
	}
	if len(c.Argv) > 1 && c.Argv[1] == "--version" {
		return &sandbox.ExecResult{Stdout: "codex-cli " + executorpkg.ExecutorVersion, ExitCode: 0}, nil
	}
	b.mu.Lock()
	b.executorStarts++
	b.mu.Unlock()
	<-ctx.Done()
	return nil, ctx.Err()
}
func (b *replicaExecutorBackend) ReadFile(ctx context.Context, o executorpkg.Ownership, id, name string) ([]byte, error) {
	if err := b.VerifyOwnership(ctx, o, id); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.files[name]...), nil
}
func (b *replicaExecutorBackend) WriteFile(ctx context.Context, o executorpkg.Ownership, id, name string, data []byte) error {
	if err := b.VerifyOwnership(ctx, o, id); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.files[name] = append([]byte(nil), data...)
	return nil
}
func (b *replicaExecutorBackend) ListFiles(context.Context, executorpkg.Ownership, string, string) ([]sandbox.FileInfo, error) {
	return nil, nil
}
func (b *replicaExecutorBackend) Destroy(ctx context.Context, o executorpkg.Ownership, id, _ string) error {
	if err := b.VerifyOwnership(ctx, o, id); err != nil {
		return err
	}
	b.mu.Lock()
	b.destroys++
	b.mu.Unlock()
	return nil
}

type replicaArtifactBridge struct{ input, exported []byte }

func (b *replicaArtifactBridge) ResolveInput(_ context.Context, r executorpkg.InputRequest) (*executorpkg.InputFile, error) {
	return &executorpkg.InputFile{ReferenceID: r.ReferenceID, Filename: "input.txt", Content: b.input}, nil
}
func (b *replicaArtifactBridge) Export(_ context.Context, r executorpkg.ExportRequest) (*executorpkg.Artifact, error) {
	b.exported = append([]byte(nil), r.Content...)
	return &executorpkg.Artifact{ObjectID: "output", Filename: r.Filename}, nil
}

type adminRecoveryAuthorizer struct{}

func (adminRecoveryAuthorizer) AuthorizeRecovery(_ context.Context, o Ownership) (Ownership, error) {
	o.Role = "admin"
	return o, nil
}

func TestPostgresStoreDurabilityAndOwnership(t *testing.T) {
	dsn := os.Getenv("EVS_OPENAI_AGENTS_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set EVS_OPENAI_AGENTS_TEST_POSTGRES_DSN for disposable Postgres integration")
	}
	db, err := sqlx.Connect("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	migration, err := os.ReadFile("../../database/migrations/sql/postgres/openai_agents_api_20260911000000/up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(string(migration)); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`TRUNCATE openai_agent_input_intents,openai_agent_events,openai_agent_sessions,openai_agent_connections CASCADE`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(`DROP TABLE IF EXISTS openai_agent_input_intents,openai_agent_events,openai_agent_sessions,openai_agent_connections CASCADE`)
	})
	store, _ := NewPostgresStore(db)
	ctx := context.Background()
	owner := Ownership{OrganizationID: "org-a", InstanceID: "instance-a", PrincipalID: "user-a", Role: "admin"}
	conn, err := store.CreateConnection(ctx, owner, Connection{ID: "conn-a", Name: "primary", Provider: Provider, AllowedModels: []string{"gpt-6"}}, "ciphertext-app", "")
	if err != nil {
		t.Fatal(err)
	}
	if conn.credentialRef != "ciphertext-app" {
		t.Fatal("credential ciphertext was not retained internally")
	}
	request := Session{ID: "local-a", Provider: Provider, ConnectionID: conn.ID, Model: "gpt-6", Environment: EnvironmentSpec{Type: "none"}, IdempotencyKey: "create-once"}
	const workers = 8
	var wg sync.WaitGroup
	wg.Add(workers)
	created := make(chan bool, workers)
	errs := make(chan error, workers)
	for range workers {
		go func() {
			defer wg.Done()
			_, fresh, e := store.BeginSessionCreate(ctx, owner, request)
			created <- fresh
			errs <- e
		}()
	}
	wg.Wait()
	close(created)
	close(errs)
	freshCount := 0
	for fresh := range created {
		if fresh {
			freshCount++
		}
	}
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	if freshCount != 1 {
		t.Fatalf("fresh creates=%d, want 1", freshCount)
	}
	if _, err = store.CompleteSessionCreate(ctx, owner, "local-a", UpstreamSession{ID: "upstream-a", Status: "idle", Readiness: "ready"}); err != nil {
		t.Fatal(err)
	}
	restarted, _ := NewPostgresStore(db)
	got, err := restarted.GetSession(ctx, owner, "local-a")
	if err != nil || got.UpstreamSessionID != "upstream-a" {
		t.Fatalf("restart recovery got=%+v err=%v", got, err)
	}
	foreign := owner
	foreign.InstanceID = "instance-b"
	if _, err = restarted.GetSession(ctx, foreign, "local-a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign session read=%v", err)
	}
	event := UpstreamEvent{ID: "event-a", Type: "tool.completed", Payload: []byte(`{"status":"failed"}`), Failed: true}
	first, inserted, err := restarted.PutEvent(ctx, owner, "local-a", event)
	if err != nil || !inserted || !first.ToolFailed {
		t.Fatalf("first event=%+v inserted=%v err=%v", first, inserted, err)
	}
	second, inserted, err := restarted.PutEvent(ctx, owner, "local-a", event)
	if err != nil || inserted || second.Cursor != first.Cursor {
		t.Fatalf("duplicate event=%+v inserted=%v err=%v", second, inserted, err)
	}
	if err = restarted.DeleteConnection(ctx, owner, "conn-a"); err != nil {
		t.Fatal(err)
	}
	if _, err = restarted.GetConnection(ctx, owner, "conn-a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted connection read=%v", err)
	}
}

func TestPostgresSessionLeaseHasOneOwnerAndExpires(t *testing.T) {
	dsn := os.Getenv("EVS_OPENAI_AGENTS_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set EVS_OPENAI_AGENTS_TEST_POSTGRES_DSN for disposable Postgres integration")
	}
	db := openIsolatedHADB(t, dsn)
	var err error
	for _, name := range []string{"../../database/migrations/sql/postgres/openai_agents_api_20260911000000/up.sql", "../../database/migrations/sql/postgres/openai_agent_session_leases_20260911170000/up.sql"} {
		migration, readErr := os.ReadFile(name)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if _, err = db.Exec(string(migration)); err != nil {
			t.Fatal(err)
		}
	}
	store, _ := NewPostgresStore(db)
	o := Ownership{OrganizationID: "org", InstanceID: "instance", PrincipalID: "user", Role: "admin"}
	if _, err = store.CreateConnection(context.Background(), o, Connection{ID: "connection", Name: "primary", Provider: Provider}, "ciphertext", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err = store.BeginSessionCreate(context.Background(), o, Session{ID: "session", ConnectionID: "connection", Provider: Provider, Model: "gpt-6", Environment: EnvironmentSpec{Type: "none"}, IdempotencyKey: "create", RequestFingerprint: "fingerprint"}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.CompleteSessionCreate(context.Background(), o, "session", UpstreamSession{ID: "upstream", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	if acquired, err := store.AcquireSessionLease(context.Background(), o, "session", "replica-a", 50*time.Millisecond); err != nil || !acquired {
		t.Fatalf("first acquire=%v err=%v", acquired, err)
	}
	if acquired, err := store.AcquireSessionLease(context.Background(), o, "session", "replica-b", time.Second); err != nil || acquired {
		t.Fatalf("contended acquire=%v err=%v", acquired, err)
	}
	time.Sleep(75 * time.Millisecond)
	if acquired, err := store.AcquireSessionLease(context.Background(), o, "session", "replica-b", time.Second); err != nil || !acquired {
		t.Fatalf("expired takeover=%v err=%v", acquired, err)
	}
	if err = store.MarkCleanup(context.Background(), o, "session", "deleting", ""); err != nil {
		t.Fatal(err)
	}
	if renewed, err := store.RenewSessionLease(context.Background(), o, "session", "replica-b", time.Second); err != nil || renewed {
		t.Fatalf("renew while deleting=%v err=%v", renewed, err)
	}
}

func TestPostgresTwoReplicaRecoveryArtifactsAndDelete(t *testing.T) {
	dsn := os.Getenv("EVS_OPENAI_AGENTS_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set EVS_OPENAI_AGENTS_TEST_POSTGRES_DSN")
	}
	db := openIsolatedHADB(t, dsn)
	var err error
	for _, name := range []string{"../../database/migrations/sql/postgres/openai_agents_api_20260911000000/up.sql", "../../database/migrations/sql/postgres/openai_agent_session_leases_20260911170000/up.sql"} {
		migration, e := os.ReadFile(name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = db.Exec(string(migration)); e != nil {
			t.Fatal(e)
		}
	}
	store1, _ := NewPostgresStore(db)
	store2, _ := NewPostgresStore(db)
	o := Ownership{OrganizationID: "org", InstanceID: "instance", PrincipalID: "user", Role: "admin"}
	conn, err := store1.CreateConnection(context.Background(), o, Connection{ID: "connection", Name: "primary", Provider: Provider}, `encrypted:{"api_key":"app"}`, `encrypted:{"executor_key":"executor"}`)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = store1.BeginSessionCreate(context.Background(), o, Session{ID: "session", ConnectionID: conn.ID, Provider: Provider, Model: "gpt-6", Environment: EnvironmentSpec{Type: "self_hosted"}, IdempotencyKey: "create", RequestFingerprint: "fingerprint"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store1.CompleteSessionCreate(context.Background(), o, "session", UpstreamSession{ID: "upstream", EnvironmentID: "environment", Status: "active", Readiness: "pending"})
	if err != nil {
		t.Fatal(err)
	}
	if err = store1.BindEnvironment(context.Background(), o, "session", "sbx-openai", "pending"); err != nil {
		t.Fatal(err)
	}
	backend := &replicaExecutorBackend{owner: executorpkg.Ownership{OrganizationID: o.OrganizationID, InstanceID: o.InstanceID}, instance: &sandbox.Instance{ID: "sbx-openai", Status: sandbox.StatusRunning}, files: map[string][]byte{executorpkg.WorkspaceDirectory + "/result.txt": []byte("result")}}
	m1, m2 := executorpkg.New(backend), executorpkg.New(backend)
	upstream := &countingRecoveryUpstream{}
	s1, _ := NewService(store1, testCipher{}, upstream, ExecutorAdapter{Service: m1, BackendName: "firecracker"}, nil, Config{LeaseDuration: 300 * time.Millisecond})
	s2, _ := NewService(store2, testCipher{}, upstream, ExecutorAdapter{Service: m2, BackendName: "firecracker"}, nil, Config{LeaseDuration: 300 * time.Millisecond})
	s1.SetRecoveryAuthorizer(adminRecoveryAuthorizer{})
	s2.SetRecoveryAuthorizer(adminRecoveryAuthorizer{})
	if err = s1.StartRecovery(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err = s2.StartRecovery(context.Background()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	backend.mu.Lock()
	starts := backend.executorStarts
	backend.mu.Unlock()
	if starts != 1 {
		t.Fatalf("executor starts=%d, want 1", starts)
	}
	bridge := &replicaArtifactBridge{input: []byte("input")}
	if _, err = m2.AttachInputReference(context.Background(), backend.owner, "session", "sbx-openai", "input-object", "inputs/a.txt", bridge); err != nil {
		t.Fatal(err)
	}
	if _, err = m2.ExportWorkspaceFileReference(context.Background(), backend.owner, "session", "sbx-openai", "result.txt", bridge); err != nil {
		t.Fatal(err)
	}
	if string(bridge.exported) != "result" {
		t.Fatalf("export=%q", bridge.exported)
	}
	closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err = s1.Close(closeCtx); err != nil {
		t.Fatal(err)
	}
	if err = s2.StartRecovery(context.Background()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	backend.mu.Lock()
	starts = backend.executorStarts
	backend.mu.Unlock()
	if starts != 2 {
		t.Fatalf("takeover executor starts=%d, want 2 total", starts)
	}
	if err = s2.DeleteSession(context.Background(), o, "session"); err != nil {
		t.Fatal(err)
	}
	backend.mu.Lock()
	destroys := backend.destroys
	backend.mu.Unlock()
	if destroys != 1 {
		t.Fatalf("destroys=%d, want 1", destroys)
	}
	_ = s2.Close(closeCtx)
}

func TestDeviceBearerRejectsForeignHostInstance(t *testing.T) {
	dsn := os.Getenv("EVS_OPENAI_AGENTS_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set EVS_OPENAI_AGENTS_TEST_POSTGRES_DSN")
	}
	db, err := sqlx.Connect("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err != nil {
		t.Fatal(err)
	}
	tokens, _ := deviceauth.NewTokenManager([]byte("01234567890123456789012345678901"), time.Hour)
	token, _ := tokens.Issue(deviceauth.Identity{UserID: "user-a", OrganizationID: "11111111-1111-1111-1111-111111111111", InstanceID: "instance-a", ClientID: "cli"})
	reached := false
	handler := WithDeviceTokenAuth(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }), tokens, db)
	req := httptest.NewRequest(http.MethodPost, "http://instance-b.test/v1/openai-agents/sessions", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req = req.WithContext(contextkeys.WithRequestInstanceScope(req.Context(), contextkeys.RequestInstanceScope{InstanceID: "instance-b", OrganizationID: "22222222-2222-2222-2222-222222222222"}))
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden || reached {
		t.Fatalf("status=%d reached=%v", rr.Code, reached)
	}
	orgToken, _ := tokens.Issue(deviceauth.Identity{UserID: "user-a", OrganizationID: "11111111-1111-1111-1111-111111111111", ClientID: "cli"})
	reached = false
	req = httptest.NewRequest(http.MethodGet, "http://unscoped.test/v1/openai-agents/sessions", nil)
	req.Header.Set("Authorization", "Bearer "+orgToken)
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden || reached {
		t.Fatalf("org-wide unscoped status=%d reached=%v", rr.Code, reached)
	}
}
