package middleware

import (
	"context"
	"net/http"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/everstacklabs/everstack/internal/api/common"
	"github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/tenantlive"
)

// A suspended organisation's or a banned user's key is rejected even when
// the positive answer is still cached.
func TestValidateAPIKeyRejectsKeysOfBannedUsersAndSuspendedOrgs(t *testing.T) {
	tenantlive.SetModerationCheck(func(tenantID, keyID, userID string) bool {
		return tenantID == "inst-suspended" || keyID == "key-id-banned"
	})
	t.Cleanup(func() { tenantlive.SetModerationCheck(nil) })

	interceptor := NewAPIKeyInterceptorWithPolicy(false, nil)
	for _, tc := range []struct {
		name, tenant, keyID string
		ok                  bool
	}{
		{"suspended", "inst-suspended", "key-id-1", false},
		{"banned", "inst-live", "key-id-banned", false},
		{"live", "inst-live", "key-id-2", true},
	} {
		key := "key-" + tc.name
		hash, _ := apikey.HashWithSecret(key, "test-hash-secret")
		interceptor.cache.Store(hash, cacheEntry{valid: true, orgID: tc.tenant, keyID: tc.keyID, expiresAt: time.Now().Add(time.Minute)})

		ctx := contextkeys.WithAPIKeyHashSecret(context.Background(), "test-hash-secret")
		header := http.Header{}
		header.Set(common.EverstackApiKey, key)
		_, err := interceptor.validateAPIKey(ctx, header, "/everstack.storage.v1.ObjectStorageService/ListObjects", "corr")
		if tc.ok && err != nil {
			t.Fatalf("%s: key rejected: %v", tc.name, err)
		}
		if !tc.ok && connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Fatalf("%s: err = %v, want Unauthenticated", tc.name, err)
		}
	}
}
