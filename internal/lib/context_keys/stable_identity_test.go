package contextkeys

import (
	"context"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/keyidentity"
)

func TestAPIKeyIdentitySurvivesHashChange(t *testing.T) {
	t.Setenv(keyidentity.WriteStableEnv, "true")
	for _, hash := range []string{"old-hash-123456789", "rotated-hash-987654321"} {
		ctx := WithAuthenticatedAPIKeyID(context.Background(), "tenant-a", hash, "key-id")
		if got := ExtractUserID(ctx, hash); got != "apikey:key-id" {
			t.Fatalf("identity changed with hash: %q", got)
		}
		if got := ExtractUserID(WithUserID(ctx, "user-human"), hash); got != "user-human" {
			t.Fatalf("human identity changed: %q", got)
		}
	}
	ctx := WithAuthenticatedAPIKey(context.Background(), "tenant-a", "unidentified-hash")
	if got := ExtractUserID(ctx, "unidentified-hash"); got != "anonymous" {
		t.Fatalf("missing key ID synthesized identity: %q", got)
	}
}

func TestAPIKeyIdentityReaderRolloutKeepsLegacyWrites(t *testing.T) {
	t.Setenv(keyidentity.WriteStableEnv, "false")
	ctx := WithAuthenticatedAPIKeyID(context.Background(), "tenant-a", "legacy-hash-123456", "key-id")
	if got := ExtractUserID(ctx, "legacy-hash-123456"); got != "user_legacy-hash-" {
		t.Fatalf("reader rollout changed principal: %q", got)
	}
}
