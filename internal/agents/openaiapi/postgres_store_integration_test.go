package openaiapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
)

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
