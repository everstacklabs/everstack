package encryption

import (
	"os"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// ProviderCredentialCipher keeps provider plaintext compatibility separate from
// the legacy AES format used by GitHub and agent connections. Runtime models
// contain plaintext; only the repository boundary reads and writes envelopes.
type ProviderCredentialCipher struct {
	keyring        *CredentialCipher
	writeEnvelopes bool
	allowPlaintext bool
}

// LoadProviderCredentialCipher defaults to compatible readers and plaintext
// writes. Its separate write switch prevents a phase-one keyring rollout from
// enabling provider envelopes before every provider reader is upgraded.
func LoadProviderCredentialCipher(hashSecret string) (*ProviderCredentialCipher, error) {
	write, err := providerBool("EVS_PROVIDER_CREDENTIAL_WRITE_ENVELOPES", false)
	if err != nil {
		return nil, err
	}
	allow, err := providerBool("EVS_PROVIDER_CREDENTIAL_ALLOW_PLAINTEXT", true)
	if err != nil {
		return nil, err
	}
	if !write && !allow {
		return nil, ErrCredential
	}
	c := &ProviderCredentialCipher{writeEnvelopes: write, allowPlaintext: allow}
	if os.Getenv("EVS_CREDENTIAL_MASTER_KEY") == "" {
		if write || !allow || os.Getenv("EVS_CREDENTIAL_PREVIOUS_KEYS") != "" {
			return nil, ErrCredential
		}
		return c, nil
	}
	c.keyring, err = LoadCredentialCipher(false, hashSecret)
	if err != nil || (write && !c.keyring.WritesEnvelopes()) {
		return nil, ErrCredential
	}
	return c, nil
}

func providerBool(name string, fallback bool) (bool, error) {
	raw, ok := os.LookupEnv(name)
	if !ok {
		return fallback, nil
	}
	b, err := strconv.ParseBool(raw)
	if err != nil {
		return false, ErrCredential
	}
	return b, nil
}

// ProviderOwner distinguishes platform-owned configurations from every tenant.
// The repository supplies ownership from its trusted query, never the envelope.
func ProviderOwner(organizationID *string) (string, error) {
	if organizationID == nil {
		return Reference("provider-owner", "platform"), nil
	}
	if strings.TrimSpace(*organizationID) == "" {
		return "", ErrCredential
	}
	return Reference("provider-owner", "organization", canonicalProviderID(*organizationID)), nil
}

// Provider configuration upserts preserve the existing row ID. Their unique
// owner/name pair is the stable record identity across those upserts.
func ProviderConfigurationReference(provider string) string {
	return Reference("provider_configurations", provider, "api_key_encrypted")
}

// Pool upserts likewise preserve IDs on a config/name conflict. Renames update
// the name and its newly scoped ciphertext in the same SQL statement.
func ProviderPoolReference(configID, name string) string {
	return Reference("provider_api_keys", canonicalProviderID(configID), name, "key_encrypted")
}

// PostgreSQL normalizes UUID inputs before storing them. AAD must use the same
// identity when a caller supplies an equivalent uppercase or compact UUID.
func canonicalProviderID(value string) string {
	if id, err := uuid.Parse(strings.TrimSpace(value)); err == nil {
		return id.String()
	}
	return value
}

func (c *ProviderCredentialCipher) EncryptFor(owner, reference, plaintext string) (string, error) {
	if c == nil || owner == "" || reference == "" || strings.HasPrefix(plaintext, "evscred:") {
		return "", ErrCredential
	}
	if !c.writeEnvelopes || plaintext == "" {
		return plaintext, nil
	}
	return c.keyring.EncryptFor(owner, reference, plaintext)
}

func (c *ProviderCredentialCipher) DecryptFor(owner, reference, stored string) (string, error) {
	if c == nil || owner == "" || reference == "" {
		return "", ErrCredential
	}
	if stored == "" {
		return "", nil
	}
	if strings.HasPrefix(stored, "evscred:") {
		if c.keyring == nil {
			return "", ErrCredential
		}
		return c.keyring.DecryptFor(owner, reference, stored)
	}
	if !c.allowPlaintext {
		return "", ErrCredential
	}
	return stored, nil
}

func (c *ProviderCredentialCipher) WritesEnvelopes() bool {
	return c != nil && c.writeEnvelopes && c.keyring.WritesEnvelopes()
}

func (c *ProviderCredentialCipher) RewrapFor(owner, reference, stored string) (string, bool, error) {
	if !c.WritesEnvelopes() {
		return "", false, ErrCredential
	}
	if stored == "" {
		return "", false, nil
	}
	if strings.HasPrefix(stored, "evscred:") {
		return c.keyring.RewrapFor(owner, reference, stored)
	}
	plaintext, err := c.DecryptFor(owner, reference, stored)
	if err != nil {
		return "", false, err
	}
	encoded, err := c.EncryptFor(owner, reference, plaintext)
	return encoded, err == nil, err
}
