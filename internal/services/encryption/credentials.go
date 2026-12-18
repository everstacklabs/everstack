package encryption

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"

	storagecredentials "github.com/everstacklabs/everstack/internal/storage/credentials"
)

const credentialPrefix = "evscred:v1:"

var ErrCredential = errors.New("credential encryption is unavailable or ciphertext is invalid")

// CredentialCipher uses an independent, versioned keyring for stored secrets.
// Scope is supplied by the trusted row owner and identity, never the ciphertext.
type CredentialCipher struct {
	activeKeyID string
	envelope    *storagecredentials.EnvelopeCipher
	legacy      *Service
	allowLegacy bool
	writeLegacy bool
}

type credentialEnvelope struct {
	KeyID      string `json:"kid"`
	Ciphertext []byte `json:"ct"`
}

// Reference encodes a composite identity without ambiguous delimiters.
func Reference(parts ...string) string {
	b, _ := json.Marshal(parts)
	return string(b)
}

// LoadCredentialCipher reads the dedicated keyring directly from the environment.
// A managed gateway must have an independent keyring. Envelope writes are a
// separate cutover, enabled only after all replicas can read the new format.
func LoadCredentialCipher(managed bool, hashSecret string) (*CredentialCipher, error) {
	key := strings.TrimSpace(os.Getenv("EVS_CREDENTIAL_MASTER_KEY"))
	id := strings.TrimSpace(os.Getenv("EVS_CREDENTIAL_KEY_ID"))
	if id == "" {
		id = "v1"
	}
	allowLegacy := true
	if raw, ok := os.LookupEnv("EVS_CREDENTIAL_ALLOW_LEGACY_READ"); ok {
		var err error
		allowLegacy, err = strconv.ParseBool(raw)
		if err != nil {
			return nil, ErrCredential
		}
	}
	legacySecret := hashSecret
	if override, ok := os.LookupEnv("EVS_CREDENTIAL_LEGACY_SECRET"); ok {
		legacySecret = override
	}
	if key == "" && (managed || !allowLegacy || os.Getenv("EVS_CREDENTIAL_PREVIOUS_KEYS") != "") {
		return nil, ErrCredential
	}
	keys := map[string]string{}
	if raw := os.Getenv("EVS_CREDENTIAL_PREVIOUS_KEYS"); raw != "" {
		if json.Unmarshal([]byte(raw), &keys) != nil || keys == nil {
			return nil, ErrCredential
		}
	}
	if previous, ok := keys[id]; ok && previous != key {
		return nil, ErrCredential
	}
	if key != "" {
		keys[id] = key
	}
	for _, secret := range keys {
		if secret == hashSecret {
			return nil, ErrCredential
		}
	}
	c, err := NewCredentialCipher(id, keys, legacySecret, allowLegacy)
	if err != nil {
		return nil, err
	}
	writeEnvelopes := false
	if raw, ok := os.LookupEnv("EVS_CREDENTIAL_WRITE_ENVELOPES"); ok {
		writeEnvelopes, err = strconv.ParseBool(raw)
		if err != nil {
			return nil, ErrCredential
		}
	}
	if (writeEnvelopes && !c.HasKeyring()) || (!writeEnvelopes && c.legacy == nil) {
		return nil, ErrCredential
	}
	c.writeLegacy = !writeEnvelopes
	return c, nil
}

func NewCredentialCipher(id string, keys map[string]string, legacySecret string, allowLegacy bool) (*CredentialCipher, error) {
	if strings.TrimSpace(id) != id || id == "" || len(id) > 128 {
		return nil, ErrCredential
	}
	c := &CredentialCipher{allowLegacy: allowLegacy, activeKeyID: id}
	if allowLegacy {
		var err error
		c.legacy, err = NewService(legacySecret)
		if err != nil {
			return nil, ErrCredential
		}
	}
	if len(keys) == 0 {
		if c.legacy == nil {
			return nil, ErrCredential
		}
		return c, nil
	}
	domained := make(map[string]string, len(keys))
	for keyID, secret := range keys {
		if strings.TrimSpace(keyID) != keyID || keyID == "" || len(keyID) > 128 ||
			strings.TrimSpace(secret) != secret || len(secret) < 32 || secret == legacySecret ||
			strings.Contains(secret, "change-me-in-production") || strings.Contains(secret, "<random-") {
			return nil, ErrCredential
		}
		domained[keyID] = "everstack/credentials/v1\x00" + secret
	}
	var err error
	c.envelope, err = storagecredentials.NewEnvelopeCipher(id, domained)
	if err != nil {
		return nil, ErrCredential
	}
	return c, nil
}

func (c *CredentialCipher) EncryptFor(tenant, reference, plaintext string) (string, error) {
	if c == nil || strings.TrimSpace(tenant) == "" || strings.TrimSpace(reference) == "" {
		return "", ErrCredential
	}
	if plaintext == "" {
		return "", nil
	}
	if c.envelope == nil || c.writeLegacy {
		return c.legacy.Encrypt(plaintext)
	}
	sealed, keyID, err := c.envelope.Seal(tenant, reference, []byte(plaintext))
	if err != nil {
		return "", ErrCredential
	}
	b, _ := json.Marshal(credentialEnvelope{KeyID: keyID, Ciphertext: sealed})
	return credentialPrefix + base64.RawURLEncoding.EncodeToString(b), nil
}

// EncryptNewFor seals a new credential type that older gateways never read.
// Its first write can bind the record to its owner even while legacy-compatible
// credential types are still in their rolling-upgrade window.
func (c *CredentialCipher) EncryptNewFor(tenant, reference, plaintext string) (string, error) {
	if !c.HasKeyring() {
		return c.EncryptFor(tenant, reference, plaintext)
	}
	writer := *c
	writer.writeLegacy = false
	return writer.EncryptFor(tenant, reference, plaintext)
}

func (c *CredentialCipher) DecryptFor(tenant, reference, ciphertext string) (string, error) {
	plain, _, err := c.decryptFor(tenant, reference, ciphertext)
	return plain, err
}

// decryptFor returns the authenticated envelope key ID, or an empty ID for legacy values.
func (c *CredentialCipher) decryptFor(tenant, reference, ciphertext string) (string, string, error) {
	if c == nil || strings.TrimSpace(tenant) == "" || strings.TrimSpace(reference) == "" {
		return "", "", ErrCredential
	}
	if ciphertext == "" {
		return "", "", nil
	}
	if strings.HasPrefix(ciphertext, credentialPrefix) {
		if c.envelope == nil {
			return "", "", ErrCredential
		}
		b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(ciphertext, credentialPrefix))
		if err != nil {
			return "", "", ErrCredential
		}
		var e credentialEnvelope
		if json.Unmarshal(b, &e) != nil || e.KeyID == "" {
			return "", "", ErrCredential
		}
		plain, err := c.envelope.Open(tenant, reference, e.KeyID, e.Ciphertext)
		if err != nil {
			return "", "", ErrCredential
		}
		return string(plain), e.KeyID, nil
	}
	// A malformed/newer envelope must not fall through to the legacy reader.
	if strings.Contains(ciphertext, ":") || !c.allowLegacy || c.legacy == nil {
		return "", "", ErrCredential
	}
	plain, err := c.legacy.Decrypt(ciphertext)
	if err != nil {
		return "", "", ErrCredential
	}
	return plain, "", nil
}

func (c *CredentialCipher) HasKeyring() bool { return c != nil && c.envelope != nil }

func (c *CredentialCipher) WritesEnvelopes() bool { return c.HasKeyring() && !c.writeLegacy }

// Legacy wrappers let existing local integrations implement scoped encryption
// while retaining their on-disk format until an independent keyring is configured.
func (s *Service) EncryptFor(_, _ string, plaintext string) (string, error) {
	return s.Encrypt(plaintext)
}
func (s *Service) DecryptFor(_, _ string, ciphertext string) (string, error) {
	return s.Decrypt(ciphertext)
}

// RewrapFor verifies before deciding whether a row already uses the current key.
func (c *CredentialCipher) RewrapFor(tenant, reference, ciphertext string) (string, bool, error) {
	plain, keyID, err := c.decryptFor(tenant, reference, ciphertext)
	if err != nil {
		return "", false, err
	}
	if ciphertext == "" {
		return "", false, nil
	}
	if keyID != "" && keyID == c.activeKeyID {
		return ciphertext, false, nil
	}
	updated, err := c.EncryptFor(tenant, reference, plain)
	return updated, err == nil, err
}
