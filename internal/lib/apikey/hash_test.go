package apikey

import (
	"context"
	"strings"
	"sync"
	"testing"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/spf13/viper"
)

func resetHashSettings(t *testing.T) {
	t.Helper()
	reset := func() {
		secretOnce = sync.Once{}
		secretVal = ""
		hashVersion = 0
		readSecrets = nil
		hashConfigErr = nil
	}
	reset()
	t.Cleanup(reset)
	t.Setenv("EVS_API_KEY_HASH_SECRET", "")
	t.Setenv("EVS_SERVER_SECURITY_API_KEY_HASH_SECRET", "")
	t.Setenv("EVS_API_KEY_HASH_WRITE_VERSION", "")
	t.Setenv("EVS_API_KEY_HASH_READ_SECRETS", "")
	t.Setenv("EVS_API_KEY_STABLE_IDENTITY", "true")
}

func TestHashRotationConfigurationAndPreload(t *testing.T) {
	resetHashSettings(t)
	old := viper.GetString("server.security.api_key_hash_secret")
	viper.Set("server.security.api_key_hash_secret", "file-default")
	t.Cleanup(func() { viper.Set("server.security.api_key_hash_secret", old) })
	t.Setenv("EVS_API_KEY_HASH_SECRET", "old-secret")
	next := strings.Repeat("n", 40)
	t.Setenv("EVS_API_KEY_HASH_READ_SECRETS", `{"1":"`+next+`"}`)
	if err := ValidateHashConfiguration(); err != nil {
		t.Fatal(err)
	}
	candidates := HashCandidatesFromContext(context.Background(), "test-key")
	oldHash, _ := HashWithSecret("test-key", "old-secret")
	nextHash, _ := HashWithSecret("test-key", next)
	if len(candidates) != 2 || candidates[0] != (HashCandidate{oldHash, 0}) || candidates[1] != (HashCandidate{nextHash, 1}) {
		t.Fatal("environment priority or reader preloading failed")
	}
	ctx := contextkeys.WithAPIKeyHashSecret(context.Background(), "tenant-secret")
	tenantHash, _ := HashWithSecret("test-key", "tenant-secret")
	own := HashCandidatesFromContext(ctx, "test-key")
	if len(own) != 1 || own[0] != (HashCandidate{tenantHash, 0}) || HashVersionFromContext(ctx) != 0 {
		t.Fatal("global rotation escaped into tenant-specific hashing")
	}
}

func TestHashRotationRejectsInvalidConfiguration(t *testing.T) {
	for _, tt := range []struct{ name, version, read, stable, secret string }{
		{"bad-version", "oops", "{}", "true", strings.Repeat("s", 40)},
		{"negative", "-1", "{}", "true", strings.Repeat("s", 40)},
		{"short", "1", "{}", "true", "short"},
		{"new-whitespace", "1", "{}", "true", strings.Repeat("s", 40) + "\n"},
		{"public-default", "1", "{}", "true", "change-me-in-production-use-a-random-64-char-hex-string"},
		{"missing-identity", "1", "{}", "false", strings.Repeat("s", 40)},
		{"invalid-json", "0", "[broken", "true", "legacy"},
		{"same-version", "0", `{"0":"different"}`, "true", "legacy"},
		{"same-secret", "1", `{"0":"` + strings.Repeat("s", 40) + `"}`, "true", strings.Repeat("s", 40)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			resetHashSettings(t)
			t.Setenv("EVS_API_KEY_HASH_SECRET", tt.secret)
			t.Setenv("EVS_API_KEY_HASH_WRITE_VERSION", tt.version)
			t.Setenv("EVS_API_KEY_HASH_READ_SECRETS", tt.read)
			t.Setenv("EVS_API_KEY_STABLE_IDENTITY", tt.stable)
			if ValidateHashConfiguration() == nil {
				t.Fatal("invalid rollout accepted")
			}
		})
	}
}

func TestHashRotationPreservesExactLegacyEnvironmentBytes(t *testing.T) {
	for _, writer := range []string{"0", "1"} {
		t.Run(writer, func(t *testing.T) {
			resetHashSettings(t)
			legacy := "legacy-secret-with-final-newline\n"
			t.Setenv("EVS_API_KEY_HASH_SECRET", legacy)
			if writer == "1" {
				t.Setenv("EVS_API_KEY_HASH_SECRET", strings.Repeat("n", 40))
				t.Setenv("EVS_API_KEY_HASH_WRITE_VERSION", "1")
				t.Setenv("EVS_API_KEY_HASH_READ_SECRETS", `{"0":"legacy-secret-with-final-newline\n"}`)
			}
			if err := ValidateHashConfiguration(); err != nil {
				t.Fatal(err)
			}
			want, _ := HashWithSecret("test-key", legacy)
			found := false
			for _, candidate := range HashCandidatesFromContext(context.Background(), "test-key") {
				if candidate.Version == 0 && candidate.Hash == want {
					found = true
				}
			}
			if !found {
				t.Fatal("legacy environment bytes changed during migration")
			}
		})
	}
}
