package openaiapi

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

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
}
