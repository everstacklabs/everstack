package openaiapi

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/services/encryption"
)

func TestConnectionCredentialsAreBoundToOwnerRowAndField(t *testing.T) {
	cipher, err := encryption.NewCredentialCipher("v1", map[string]string{"v1": strings.Repeat("k", 44)}, "legacy-test-secret", true)
	if err != nil {
		t.Fatal(err)
	}
	o := Ownership{OrganizationID: "org", InstanceID: "instance", PrincipalID: "owner", Role: "owner"}
	store := &restartStore{}
	s, err := NewService(store, cipher, nil, nil, nil, Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())
	c, err := s.CreateConnection(context.Background(), o, CreateConnectionRequest{Name: "connection", APIKey: "application-secret", ExecutorKey: "executor-secret"})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := store.GetConnection(context.Background(), o, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.decryptSecret(o, c.ID, "credential_ref", stored.credentialRef); err != nil || got.APIKey != "application-secret" {
		t.Fatalf("application credential: %v %v", got, err)
	}
	if got, err := s.decryptSecret(o, c.ID, "executor_credential_ref", stored.executorRef); err != nil || got.ExecutorKey != "executor-secret" {
		t.Fatalf("executor credential: %v %v", got, err)
	}
	for _, foreign := range []Ownership{{OrganizationID: "another", InstanceID: o.InstanceID}, {OrganizationID: o.OrganizationID, InstanceID: "another"}} {
		if _, err := s.decryptSecret(foreign, c.ID, "credential_ref", stored.credentialRef); err == nil {
			t.Fatal("cross-owner credential accepted")
		}
	}
	if _, err := s.decryptSecret(o, "another-connection", "credential_ref", stored.credentialRef); err == nil {
		t.Fatal("copied connection credential accepted")
	}
	if _, err := s.decryptSecret(o, c.ID, "executor_credential_ref", stored.credentialRef); err == nil {
		t.Fatal("application credential accepted as executor")
	}
}

type backfillOnConnectionRead struct {
	Store
	afterRead func() error
}

func (s *backfillOnConnectionRead) GetConnection(ctx context.Context, o Ownership, id string) (*Connection, error) {
	c, err := s.Store.GetConnection(ctx, o, id)
	if err == nil && s.afterRead != nil {
		f := s.afterRead
		s.afterRead = nil
		err = f()
	}
	return c, err
}

func TestConnectionMetadataUpdatePreservesConcurrentBackfill(t *testing.T) {
	dsn := os.Getenv("EVS_CREDENTIAL_TEST_DSN")
	if dsn == "" {
		t.Skip("EVS_CREDENTIAL_TEST_DSN is not set")
	}
	db := openIsolatedHADB(t, dsn)
	migration, err := os.ReadFile("../../database/migrations/sql/postgres/openai_agents_api_20260911000000/up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(migration)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE github_apps(id bigint PRIMARY KEY,tenant_id text,app_id bigint,private_key_encrypted text,webhook_secret_encrypted text)`); err != nil {
		t.Fatal(err)
	}
	legacy, _ := encryption.NewService("old-test-secret")
	encodeLegacy := func(secret ConnectionSecret) string {
		t.Helper()
		b, _ := json.Marshal(secret)
		value, err := legacy.Encrypt(string(b))
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	app := encodeLegacy(ConnectionSecret{APIKey: "old-app-key"})
	executor := encodeLegacy(ConnectionSecret{ExecutorKey: "executor-key"})
	o := Ownership{OrganizationID: "org", InstanceID: "instance", PrincipalID: "owner", Role: "owner"}
	postgres, _ := NewPostgresStore(db)
	ctx := context.Background()
	c, err := postgres.CreateConnection(ctx, o, Connection{ID: "connection", Name: "original"}, app, executor)
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := encryption.NewCredentialCipher("v1", map[string]string{"v1": strings.Repeat("p", 44)}, "old-test-secret", true)
	if err != nil {
		t.Fatal(err)
	}
	store := &backfillOnConnectionRead{Store: postgres, afterRead: func() error {
		_, err := encryption.BackfillCredentials(ctx, db, cipher, 100)
		return err
	}}
	s, err := NewService(store, cipher, nil, nil, nil, Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	name := "renamed"
	updated, err := s.UpdateConnection(ctx, o, c.ID, UpdateConnectionRequest{Name: &name})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Name != name || !strings.HasPrefix(updated.credentialRef, "evscred:v1:") || !strings.HasPrefix(updated.executorRef, "evscred:v1:") {
		t.Fatal("metadata update restored stale credentials after backfill")
	}
	newApp := "replacement-app-key"
	replaced, err := s.UpdateConnection(ctx, o, c.ID, UpdateConnectionRequest{APIKey: &newApp})
	if err != nil {
		t.Fatal(err)
	}
	if replaced.executorRef != updated.executorRef {
		t.Fatal("application update changed the untouched executor credential")
	}
	if secret, err := s.decryptSecret(o, c.ID, "credential_ref", replaced.credentialRef); err != nil || secret.APIKey != newApp {
		t.Fatal("explicit credential replacement did not persist")
	}
	empty := ""
	cleared, err := s.UpdateConnection(ctx, o, c.ID, UpdateConnectionRequest{ExecutorKey: &empty})
	if err != nil || cleared.executorRef != "" || cleared.credentialRef != replaced.credentialRef {
		t.Fatal("explicit executor removal changed the application credential or was ignored")
	}

	t.Run("concurrent credential pair updates revalidate", func(t *testing.T) {
		initialExecutor := "distinct-executor-key"
		if _, err := s.UpdateConnection(ctx, o, c.ID, UpdateConnectionRequest{ExecutorKey: &initialExecutor}); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		ready, release := make(chan struct{}, 2), make(chan struct{})
		newUpdatingService := func() *Service {
			barrier := &backfillOnConnectionRead{Store: postgres, afterRead: func() error {
				ready <- struct{}{}
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}}
			service, err := NewService(barrier, cipher, nil, nil, nil, Config{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = service.Close(context.Background()) })
			return service
		}
		a, b := newUpdatingService(), newUpdatingService()
		shared := "same-concurrent-key"
		finished := make(chan error, 2)
		go func() {
			_, err := a.UpdateConnection(ctx, o, c.ID, UpdateConnectionRequest{APIKey: &shared})
			finished <- err
		}()
		go func() {
			_, err := b.UpdateConnection(ctx, o, c.ID, UpdateConnectionRequest{ExecutorKey: &shared})
			finished <- err
		}()
		for i := 0; i < 2; i++ {
			select {
			case <-ready:
			case <-ctx.Done():
				t.Fatal("updates did not both read the original credential pair")
			}
		}
		close(release)
		accepted, rejected := 0, 0
		for i := 0; i < 2; i++ {
			select {
			case err := <-finished:
				if err == nil {
					accepted++
				} else if errors.Is(err, ErrInvalid) {
					rejected++
				} else {
					t.Fatalf("unexpected concurrent-update error: %v", err)
				}
			case <-ctx.Done():
				t.Fatal("concurrent updates stalled")
			}
		}
		if accepted != 1 || rejected != 1 {
			t.Fatal("concurrent updates allowed equal application and executor credentials")
		}
		stored, err := postgres.GetConnection(ctx, o, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		app, err := s.decryptSecret(o, c.ID, "credential_ref", stored.credentialRef)
		if err != nil {
			t.Fatal(err)
		}
		exec, err := s.decryptSecret(o, c.ID, "executor_credential_ref", stored.executorRef)
		if err != nil || app.APIKey == exec.ExecutorKey {
			t.Fatal("stored credential roles are not separated")
		}
	})
}

func TestGetSessionRejectsApplicationKeyInExecutorRole(t *testing.T) {
	o := Ownership{OrganizationID: "org", InstanceID: "instance", PrincipalID: "owner", Role: "owner"}
	base := &restartStore{owner: o, connection: Connection{ID: "connection",
		credentialRef: `encrypted:{"api_key":"same-key"}`,
		executorRef:   `encrypted:{"executor_key":"same-key"}`},
		session: &Session{ID: "session", ConnectionID: "connection", UpstreamSessionID: "upstream", SandboxID: "sandbox", Status: "active", Readiness: "pending", Environment: EnvironmentSpec{Type: "self_hosted"}}}
	store := &leasedRecoveryStore{recoveryStore: &recoveryStore{restartStore: base}, leases: &sharedLeaseState{}}
	environment := &recoveryEnvironment{}
	s, err := NewService(store, testCipher{}, &recoveryUpstream{}, environment, nil, Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())
	if _, err := s.GetSession(context.Background(), o, "session"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("reconciliation accepted application credential as executor: %v", err)
	}
	if environment.got.ExecutorAPIKey != "" {
		t.Fatal("application credential was passed into sandbox reconciliation")
	}
	replacement := "distinct-executor-key"
	if _, err := s.UpdateConnection(context.Background(), o, "connection", UpdateConnectionRequest{ExecutorKey: &replacement}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSession(context.Background(), o, "session"); err != nil {
		t.Fatalf("corrected credentials could not recover session: %v", err)
	}
	if environment.got.ExecutorAPIKey != replacement {
		t.Fatal("rejected credential pair retained ownership and skipped later recovery")
	}
}
