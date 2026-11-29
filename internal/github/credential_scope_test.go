package github

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/services/encryption"
)

func TestGitHubAppCredentialScope(t *testing.T) {
	t.Setenv("EVS_CREDENTIAL_MASTER_KEY", strings.Repeat("g", 44))
	t.Setenv("EVS_CREDENTIAL_KEY_ID", "v1")
	t.Setenv("EVS_CREDENTIAL_PREVIOUS_KEYS", "")
	t.Setenv("EVS_CREDENTIAL_LEGACY_SECRET", "github-legacy-test-secret")
	t.Setenv("EVS_CREDENTIAL_ALLOW_LEGACY_READ", "true")
	t.Setenv("EVS_CREDENTIAL_WRITE_ENVELOPES", "true")
	s := NewStore(nil)
	s.SetSharedGateway(true)
	c, err := s.encryptionService()
	if err != nil {
		t.Fatal(err)
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	seal := func(column, value string) string {
		t.Helper()
		sealed, err := c.EncryptFor("org-a", encryption.Reference("github_apps", "42", column), value)
		if err != nil {
			t.Fatal(err)
		}
		return sealed
	}
	rec := AppRecord{TenantID: "org-a", AppID: 42,
		PrivateKeyEncrypted:    seal("private_key_encrypted", keyPEM),
		WebhookSecretEncrypted: seal("webhook_secret_encrypted", "webhook-test-secret")}
	app, err := s.buildAppClient(&rec)
	if err != nil || app.WebhookSecret() != "webhook-test-secret" {
		t.Fatalf("stored credentials could not be loaded: %v", err)
	}
	for _, mutate := range []func(*AppRecord){
		func(r *AppRecord) { r.TenantID = "org-b" },
		func(r *AppRecord) { r.AppID = 43 },
		func(r *AppRecord) {
			r.PrivateKeyEncrypted, r.WebhookSecretEncrypted = r.WebhookSecretEncrypted, r.PrivateKeyEncrypted
		},
	} {
		copied := rec
		mutate(&copied)
		if _, err := s.buildAppClient(&copied); !errors.Is(err, encryption.ErrCredential) {
			t.Fatal("copied credential did not fail authentication")
		}
	}
}
