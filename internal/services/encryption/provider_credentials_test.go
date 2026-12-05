package encryption

import (
	"strings"
	"testing"
)

func configureProviderTestKeyring(t *testing.T) {
	t.Helper()
	t.Setenv("EVS_CREDENTIAL_MASTER_KEY", strings.Repeat("p", 40))
	t.Setenv("EVS_CREDENTIAL_KEY_ID", "provider-v1")
	t.Setenv("EVS_CREDENTIAL_PREVIOUS_KEYS", "{}")
	t.Setenv("EVS_CREDENTIAL_LEGACY_SECRET", "legacy-provider-test")
	t.Setenv("EVS_CREDENTIAL_ALLOW_LEGACY_READ", "true")
	t.Setenv("EVS_CREDENTIAL_WRITE_ENVELOPES", "true")
	t.Setenv("EVS_PROVIDER_CREDENTIAL_WRITE_ENVELOPES", "false")
	t.Setenv("EVS_PROVIDER_CREDENTIAL_ALLOW_PLAINTEXT", "true")
}

func TestProviderCredentialReadersPrecedeWriters(t *testing.T) {
	configureProviderTestKeyring(t)
	reader, err := LoadProviderCredentialCipher("hash-secret")
	if err != nil {
		t.Fatal(err)
	}
	owner, _ := ProviderOwner(nil)
	ref := ProviderConfigurationReference("openai")
	stored, err := reader.EncryptFor(owner, ref, "provider-secret")
	if err != nil || stored != "provider-secret" {
		t.Fatal("reader rollout changed legacy writes", err)
	}
	if _, _, err := reader.RewrapFor(owner, ref, stored); err == nil {
		t.Fatal("reader-only backfill accepted")
	}
	t.Setenv("EVS_PROVIDER_CREDENTIAL_WRITE_ENVELOPES", "true")
	writer, err := LoadProviderCredentialCipher("hash-secret")
	if err != nil {
		t.Fatal(err)
	}
	stored, changed, err := writer.RewrapFor(owner, ref, stored)
	if err != nil || !changed || !strings.HasPrefix(stored, credentialPrefix) {
		t.Fatal("provider key not enveloped", err)
	}
	if plain, err := reader.DecryptFor(owner, ref, stored); err != nil || plain != "provider-secret" {
		t.Fatal("compatible reader could not read new writer", err)
	}
	if again, changed, err := writer.RewrapFor(owner, ref, stored); err != nil || changed || again != stored {
		t.Fatal("backfill not idempotent", err)
	}
	t.Setenv("EVS_CREDENTIAL_WRITE_ENVELOPES", "false")
	if _, err := LoadProviderCredentialCipher("hash-secret"); err == nil {
		t.Fatal("provider writes enabled before base keyring writes")
	}
}

func TestProviderCredentialScopeAndPlaintextRetirement(t *testing.T) {
	configureProviderTestKeyring(t)
	t.Setenv("EVS_PROVIDER_CREDENTIAL_WRITE_ENVELOPES", "true")
	c, err := LoadProviderCredentialCipher("hash-secret")
	if err != nil {
		t.Fatal(err)
	}
	org := "org-a"
	owner, _ := ProviderOwner(&org)
	platform, _ := ProviderOwner(nil)
	ref := ProviderPoolReference("config-a", "manual")
	stored, err := c.EncryptFor(owner, ref, "provider-secret")
	if err != nil {
		t.Fatal(err)
	}
	for _, scope := range [][2]string{{platform, ref}, {owner, ProviderPoolReference("config-b", "manual")}, {owner, ProviderPoolReference("config-a", "other")}, {owner, ProviderConfigurationReference("openai")}} {
		if _, err := c.DecryptFor(scope[0], scope[1], stored); err == nil {
			t.Fatal("copied provider credential accepted")
		}
	}
	for _, malformed := range []string{"evscred:v2:unknown", "evscred:v1:broken"} {
		if _, err := c.DecryptFor(owner, ref, malformed); err == nil {
			t.Fatal("malformed envelope treated as plaintext")
		}
	}
	t.Setenv("EVS_PROVIDER_CREDENTIAL_ALLOW_PLAINTEXT", "false")
	c, err = LoadProviderCredentialCipher("hash-secret")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.DecryptFor(owner, ref, "old-plaintext"); err == nil {
		t.Fatal("retired plaintext read accepted")
	}
	if plain, err := c.DecryptFor(owner, ref, stored); err != nil || plain != "provider-secret" {
		t.Fatal("envelope rejected after retirement", err)
	}
}

func TestProviderCredentialsWithoutKeyringRemainCompatible(t *testing.T) {
	t.Setenv("EVS_CREDENTIAL_MASTER_KEY", "")
	t.Setenv("EVS_CREDENTIAL_PREVIOUS_KEYS", "")
	t.Setenv("EVS_PROVIDER_CREDENTIAL_WRITE_ENVELOPES", "false")
	t.Setenv("EVS_PROVIDER_CREDENTIAL_ALLOW_PLAINTEXT", "true")
	c, err := LoadProviderCredentialCipher("")
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := c.DecryptFor("owner", "record", "legacy-key"); err != nil || plain != "legacy-key" {
		t.Fatal("self-hosted compatibility changed", err)
	}
	if _, err := c.DecryptFor("owner", "record", "evscred:v1:unknown"); err == nil {
		t.Fatal("envelope forwarded without its keyring")
	}
	t.Setenv("EVS_PROVIDER_CREDENTIAL_WRITE_ENVELOPES", "true")
	if _, err := LoadProviderCredentialCipher(""); err == nil {
		t.Fatal("envelope writes enabled without a keyring")
	}
}

func TestProviderCredentialScopeMatchesPostgresUUIDNormalization(t *testing.T) {
	configureProviderTestKeyring(t)
	t.Setenv("EVS_PROVIDER_CREDENTIAL_WRITE_ENVELOPES", "true")
	c, err := LoadProviderCredentialCipher("hash-secret")
	if err != nil {
		t.Fatal(err)
	}
	upper := "AAAAAAAA-AAAA-AAAA-AAAA-AAAAAAAAAAAA"
	lower := strings.ToLower(upper)
	owner, _ := ProviderOwner(&upper)
	canonical, _ := ProviderOwner(&lower)
	stored, err := c.EncryptFor(owner, ProviderPoolReference(upper, "key"), "provider-secret")
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := c.DecryptFor(canonical, ProviderPoolReference(lower, "key"), stored); err != nil || plain != "provider-secret" {
		t.Fatal("database UUID normalization invalidated credential", err)
	}
}
