package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/api/common"
	"github.com/everstacklabs/everstack/internal/cqrs"
	apikeylib "github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/tenantlive"
	"github.com/everstacklabs/everstack/internal/query"
)

// A cached key of a suspended organisation, or a banned user's cached key
// (known by its key id), is refused with 401; others pass.
func TestCachedAPIKeyOfABannedUserOrSuspendedOrgIsRejected(t *testing.T) {
	tenantlive.SetModerationCheck(func(tenantID, keyID, userID string) bool {
		return tenantID == "inst-suspended" || keyID == "key-id-banned"
	})
	t.Cleanup(func() { tenantlive.SetModerationCheck(nil) })

	interceptor := NewAPIKeyInterceptor(false)
	for _, tc := range []struct {
		name, tenant, keyID string
		want                int
	}{
		{"suspended org", "inst-suspended", "key-id-1", http.StatusUnauthorized},
		{"banned user", "inst-live", "key-id-banned", http.StatusUnauthorized},
		{"neither", "inst-live", "key-id-2", http.StatusNoContent},
	} {
		key := "key-" + tc.name
		hash, _ := apikeylib.HashWithSecret(key, "test-hash-secret")
		interceptor.cache[hash] = apiKeyCacheEntry{valid: true, orgID: tc.tenant, keyID: tc.keyID, expiresAt: time.Now().Add(time.Minute)}

		handler := interceptor.WithAPIKeyValidation(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))
		req := httptest.NewRequest(http.MethodPost, "/api/v1/storage/upload", nil)
		req.Header.Set(common.EverstackApiKey, key)
		ctx := contextkeys.WithAPIKeyHashSecret(req.Context(), "test-hash-secret")
		ctx = cqrs.WithSystem(ctx, &cqrs.System{QueryBus: query.NewQueryBus()})
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req.WithContext(ctx))
		if res.Code != tc.want {
			t.Fatalf("%s: status = %d, want %d", tc.name, res.Code, tc.want)
		}
	}
}
