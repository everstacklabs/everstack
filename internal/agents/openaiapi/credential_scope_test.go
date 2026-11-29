package openaiapi

import (
	"context"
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
