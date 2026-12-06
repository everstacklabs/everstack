package encryption

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const legacyTestSecret = "old-public-test-secret"

func testKeyring(t *testing.T, id string, keys map[string]string, legacy bool) *CredentialCipher {
	t.Helper()
	c, err := NewCredentialCipher(id, keys, legacyTestSecret, legacy)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCredentialScopeAndRotation(t *testing.T) {
	keys := map[string]string{"old": strings.Repeat("a", 44), "new": strings.Repeat("b", 44)}
	old := testKeyring(t, "old", keys, true)
	current := testKeyring(t, "new", keys, true)
	ref := Reference("github_apps", "123", "private_key_encrypted")
	sealed, err := old.EncryptFor("tenant-a", ref, "private-test-key")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(sealed, credentialPrefix) || strings.Contains(sealed, "private-test-key") {
		t.Fatal("not an encrypted envelope")
	}
	if got, err := current.DecryptFor("tenant-a", ref, sealed); err != nil || got != "private-test-key" {
		t.Fatalf("old key read: %q %v", got, err)
	}
	for _, scope := range [][2]string{{"tenant-b", ref}, {"tenant-a", Reference("github_apps", "124", "private_key_encrypted")}, {"tenant-a", Reference("github_apps", "123", "webhook_secret_encrypted")}} {
		if _, err := current.DecryptFor(scope[0], scope[1], sealed); !errors.Is(err, ErrCredential) {
			t.Fatalf("copied ciphertext accepted in %v", scope)
		}
	}
	newOnly := testKeyring(t, "new", map[string]string{"new": keys["new"]}, false)
	if _, err := newOnly.DecryptFor("tenant-a", ref, sealed); err == nil {
		t.Fatal("removed key accepted")
	}
	fresh, _ := current.EncryptFor("tenant-a", ref, "private-test-key")
	if _, err := newOnly.DecryptFor("tenant-a", ref, fresh); err != nil {
		t.Fatal("write did not use current key")
	}
	if _, err := old.EncryptFor("", ref, "secret"); err == nil {
		t.Fatal("empty scope accepted")
	}
}

func TestCredentialLegacyAndMalformedEnvelope(t *testing.T) {
	legacy, _ := NewService(legacyTestSecret)
	old, _ := legacy.Encrypt("legacy-test-credential")
	c := testKeyring(t, "v1", map[string]string{"v1": strings.Repeat("c", 44)}, true)
	if got, err := c.DecryptFor("tenant", "reference", old); err != nil || got != "legacy-test-credential" {
		t.Fatalf("legacy read: %q %v", got, err)
	}
	strict := testKeyring(t, "v1", map[string]string{"v1": strings.Repeat("c", 44)}, false)
	if _, err := strict.DecryptFor("tenant", "reference", old); err == nil {
		t.Fatal("legacy accepted after cutover")
	}
	sealed, _ := c.EncryptFor("tenant", "reference", "secret")
	b, _ := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(sealed, credentialPrefix))
	var e credentialEnvelope
	_ = json.Unmarshal(b, &e)
	e.Ciphertext[len(e.Ciphertext)-1] ^= 1
	b, _ = json.Marshal(e)
	tampered := credentialPrefix + base64.RawURLEncoding.EncodeToString(b)
	for _, bad := range []string{tampered, credentialPrefix + "bad!", "evscred:v2:" + old, credentialPrefix + base64.RawURLEncoding.EncodeToString([]byte(`{"kid":"unknown","ct":""}`))} {
		if _, err := c.DecryptFor("tenant", "reference", bad); !errors.Is(err, ErrCredential) {
			t.Fatal("malformed envelope accepted or leaked details")
		}
	}
}

func TestLoadCredentialCipherFailClosed(t *testing.T) {
	for _, key := range []string{"EVS_CREDENTIAL_MASTER_KEY", "EVS_CREDENTIAL_KEY_ID", "EVS_CREDENTIAL_PREVIOUS_KEYS"} {
		t.Setenv(key, "")
	}
	t.Setenv("EVS_CREDENTIAL_LEGACY_SECRET", legacyTestSecret)
	t.Setenv("EVS_CREDENTIAL_ALLOW_LEGACY_READ", "true")
	t.Setenv("EVS_CREDENTIAL_WRITE_ENVELOPES", "false")
	if _, err := LoadCredentialCipher(true, legacyTestSecret); err == nil {
		t.Fatal("managed gateway accepted missing encryption key")
	}
	if c, err := LoadCredentialCipher(false, legacyTestSecret); err != nil || c.HasKeyring() {
		t.Fatal("self-hosted legacy compatibility failed")
	}
	t.Setenv("EVS_CREDENTIAL_MASTER_KEY", strings.Repeat("d", 44))
	if c, err := LoadCredentialCipher(true, legacyTestSecret); err != nil || !c.HasKeyring() {
		t.Fatal("configured keyring rejected")
	}
	t.Setenv("EVS_CREDENTIAL_PREVIOUS_KEYS", `{"v1":"conflicting-old-key"}`)
	if _, err := LoadCredentialCipher(true, legacyTestSecret); err == nil {
		t.Fatal("conflicting key ID accepted")
	}
	t.Setenv("EVS_CREDENTIAL_PREVIOUS_KEYS", "")
	t.Setenv("EVS_CREDENTIAL_MASTER_KEY", legacyTestSecret)
	if _, err := LoadCredentialCipher(true, legacyTestSecret); err == nil {
		t.Fatal("hash secret reused for encryption")
	}
}

func TestCredentialKeyIDValidation(t *testing.T) {
	keys := map[string]string{"v1": strings.Repeat("e", 44)}
	for _, id := range []string{"", " v1", "v1 ", "missing"} {
		if _, err := NewCredentialCipher(id, keys, legacyTestSecret, true); !errors.Is(err, ErrCredential) {
			t.Fatalf("invalid active key ID %q accepted", id)
		}
	}
}

func TestCredentialKeyCannotReuseCurrentHashWithLegacyOverride(t *testing.T) {
	currentHash := strings.Repeat("h", 44)
	t.Setenv("EVS_CREDENTIAL_LEGACY_SECRET", strings.Repeat("l", 44))
	t.Setenv("EVS_CREDENTIAL_ALLOW_LEGACY_READ", "true")
	t.Setenv("EVS_CREDENTIAL_KEY_ID", "v1")
	t.Setenv("EVS_CREDENTIAL_PREVIOUS_KEYS", "")
	t.Setenv("EVS_CREDENTIAL_MASTER_KEY", currentHash)
	if _, err := LoadCredentialCipher(true, currentHash); !errors.Is(err, ErrCredential) {
		t.Fatal("legacy override allowed current hash secret as encryption key")
	}
	t.Setenv("EVS_CREDENTIAL_MASTER_KEY", strings.Repeat("m", 44))
	b, _ := json.Marshal(map[string]string{"previous": currentHash})
	t.Setenv("EVS_CREDENTIAL_PREVIOUS_KEYS", string(b))
	if _, err := LoadCredentialCipher(true, currentHash); !errors.Is(err, ErrCredential) {
		t.Fatal("previous encryption key reused current hash secret")
	}
}

func TestCredentialReaderRolloutBeforeEnvelopeWrites(t *testing.T) {
	t.Setenv("EVS_CREDENTIAL_MASTER_KEY", strings.Repeat("w", 44))
	t.Setenv("EVS_CREDENTIAL_KEY_ID", "v1")
	t.Setenv("EVS_CREDENTIAL_PREVIOUS_KEYS", "")
	t.Setenv("EVS_CREDENTIAL_LEGACY_SECRET", legacyTestSecret)
	t.Setenv("EVS_CREDENTIAL_ALLOW_LEGACY_READ", "true")
	t.Setenv("EVS_CREDENTIAL_WRITE_ENVELOPES", "false")
	reader, err := LoadCredentialCipher(true, legacyTestSecret)
	if err != nil {
		t.Fatal(err)
	}
	legacy, _ := NewService(legacyTestSecret)
	value, err := reader.EncryptFor("tenant", "ref", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := legacy.Decrypt(value); err != nil || plain != "secret" {
		t.Fatal("reader rollout broke an old replica")
	}
	if _, err := BackfillCredentials(context.Background(), nil, reader, 100); !errors.Is(err, ErrCredential) {
		t.Fatal("backfill allowed before envelope-write cutover")
	}
	t.Setenv("EVS_CREDENTIAL_WRITE_ENVELOPES", "true")
	writer, err := LoadCredentialCipher(true, legacyTestSecret)
	if err != nil {
		t.Fatal(err)
	}
	value, err = writer.EncryptFor("tenant", "ref", "secret")
	if err != nil || !strings.HasPrefix(value, credentialPrefix) {
		t.Fatal("cutover did not write an envelope")
	}
	if plain, err := reader.DecryptFor("tenant", "ref", value); err != nil || plain != "secret" {
		t.Fatal("previous rollout cannot read the cutover write")
	}
	if _, err := writer.DecryptFor("tenant", "ref", value); err != nil {
		t.Fatal(err)
	}
}

func TestNewCredentialTypeBindsOwnerDuringLegacyWrites(t *testing.T) {
	c := testKeyring(t, "v1", map[string]string{"v1": strings.Repeat("t", 44)}, true)
	c.writeLegacy = true
	sealed, err := c.EncryptNewFor("org", "record", "test-value")
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := c.DecryptFor("org", "record", sealed); err != nil || plain != "test-value" {
		t.Fatal("round trip", err)
	}
	if _, err := c.DecryptFor("other", "record", sealed); err == nil {
		t.Fatal("wrong org decrypted new credential")
	}
	if c.WritesEnvelopes() {
		t.Fatal("changed the write mode for existing credentials")
	}
}
