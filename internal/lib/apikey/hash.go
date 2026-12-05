package apikey

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/keyidentity"
	"github.com/spf13/viper"
)

var (
	secretOnce    sync.Once
	secretVal     string
	hashVersion   int64
	readSecrets   map[int64]string
	hashConfigErr error
)

func loadSecret() {
	// Explicit environment variables override the embedded/file default.
	// Legacy environment secrets were used byte-for-byte, including a final
	// newline from a Secret file. Preserve those bytes during version-zero use.
	secretVal = os.Getenv("EVS_API_KEY_HASH_SECRET")
	if secretVal == "" {
		secretVal = os.Getenv("EVS_SERVER_SECURITY_API_KEY_HASH_SECRET")
	}
	if secretVal == "" {
		secretVal = strings.TrimSpace(viper.GetString("server.security.api_key_hash_secret"))
	}
	if value := os.Getenv("EVS_API_KEY_HASH_WRITE_VERSION"); value != "" {
		hashVersion, hashConfigErr = strconv.ParseInt(value, 10, 64)
		if hashConfigErr != nil || hashVersion < 0 || hashVersion > 9007199254740991 {
			hashConfigErr = fmt.Errorf("EVS_API_KEY_HASH_WRITE_VERSION must be a nonnegative integer")
			return
		}
	}
	readSecrets = map[int64]string{hashVersion: secretVal}
	if value := os.Getenv("EVS_API_KEY_HASH_READ_SECRETS"); value != "" {
		var extra map[string]string
		if err := json.Unmarshal([]byte(value), &extra); err != nil {
			hashConfigErr = fmt.Errorf("EVS_API_KEY_HASH_READ_SECRETS must map version numbers to secrets")
			return
		}
		for version, secret := range extra {
			v, err := strconv.ParseInt(version, 10, 64)
			if err != nil || v < 0 || v > 9007199254740991 || strconv.FormatInt(v, 10) != version || secret == "" || (v == hashVersion && secret != secretVal) {
				hashConfigErr = fmt.Errorf("invalid API key hash reader configuration")
				return
			}
			readSecrets[v] = secret
		}
	}
	for version, secret := range readSecrets {
		if version > 0 && (len(secret) < 32 || secret != strings.TrimSpace(secret) || strings.Contains(secret, "change-me") || strings.Contains(secret, "${") || strings.HasPrefix(secret, "<")) {
			hashConfigErr = fmt.Errorf("versioned API key hash secrets must be independent secrets of at least 32 bytes")
			return
		}
		for other, value := range readSecrets {
			if version != other && value == secret {
				hashConfigErr = fmt.Errorf("API key hash versions must use distinct secrets")
				return
			}
		}
	}
}

// ValidateHashConfiguration fails before serving traffic. Version zero is the
// existing configuration; changing writers requires the stable identity rollout.
func ValidateHashConfiguration() error {
	secretOnce.Do(loadSecret)
	if hashConfigErr != nil {
		return hashConfigErr
	}
	if hashVersion > 0 && !keyidentity.Enabled() {
		return fmt.Errorf("versioned API key hash writes require EVS_API_KEY_STABLE_IDENTITY")
	}
	return nil
}

// SecretPresent reports whether a stable HMAC secret is configured.
func SecretPresent() bool {
	secretOnce.Do(loadSecret)
	return hashConfigErr == nil && secretVal != ""
}

// GetSecret returns the configured API key hash secret
func GetSecret() string {
	secretOnce.Do(loadSecret)
	if hashConfigErr != nil {
		return ""
	}
	return secretVal
}

// Hash computes HMAC-SHA256(apiKey) using the configured global secret and returns base64url (no padding).
// The second return value is false if no secret is configured; callers may fallback to legacy hashing.
func Hash(apiKey string) (string, bool) {
	secretOnce.Do(loadSecret)
	if hashConfigErr != nil || secretVal == "" || apiKey == "" {
		return "", false
	}
	return HashWithSecret(apiKey, secretVal)
}

// HashCandidate contains a digest, never the raw credential or hashing secret.
// Candidates start with the active writer. Reader keys may include the next
// version during preloading; an older writer must never downgrade a stored row.
type HashCandidate struct {
	Hash    string
	Version int64
}

func HashCandidatesFromContext(ctx context.Context, key string) []HashCandidate {
	if secret := contextkeys.APIKeyHashSecretFromContext(ctx); secret != "" {
		if hash, ok := HashWithSecret(key, secret); ok {
			return []HashCandidate{{Hash: hash}}
		}
		return nil
	}
	secretOnce.Do(loadSecret)
	if hashConfigErr != nil || key == "" || secretVal == "" {
		return nil
	}
	current, _ := HashWithSecret(key, secretVal)
	result := []HashCandidate{{Hash: current, Version: hashVersion}}
	versions := make([]int64, 0, len(readSecrets))
	for v := range readSecrets {
		if v != hashVersion {
			versions = append(versions, v)
		}
	}
	sort.Slice(versions, func(i, j int) bool { return versions[i] > versions[j] })
	for _, v := range versions {
		hash, _ := HashWithSecret(key, readSecrets[v])
		result = append(result, HashCandidate{Hash: hash, Version: v})
	}
	return result
}

func HashVersionFromContext(ctx context.Context) int64 {
	if contextkeys.APIKeyHashSecretFromContext(ctx) != "" {
		return 0
	}
	secretOnce.Do(loadSecret)
	return hashVersion
}

// HashWithSecret computes HMAC-SHA256(apiKey) using the given secret.
// Returns base64url (no padding). Returns ("", false) if either argument is empty.
func HashWithSecret(apiKey, secret string) (string, bool) {
	if secret == "" || apiKey == "" {
		return "", false
	}
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(apiKey))
	sum := h.Sum(nil)
	return base64.RawURLEncoding.EncodeToString(sum), true
}

// HashFromContext checks the context for a per-tenant HMAC secret and uses it
// if present; otherwise falls back to the global secret.
// This allows multi-tenant deployments to use per-instance API key secrets
// while single-tenant deployments continue using the global config.
func HashFromContext(ctx context.Context, apiKey string) (string, bool) {
	if secret := contextkeys.APIKeyHashSecretFromContext(ctx); secret != "" {
		return HashWithSecret(apiKey, secret)
	}
	return Hash(apiKey)
}
