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
	apikeyq "github.com/everstacklabs/everstack/internal/query/handlers/api_key"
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

// On the database path (no cache entry) a banned user's key is refused by
// its owner's id, and the refusal is not cached: once the ban is lifted the
// same key works on the next request.
func TestLookedUpAPIKeyOfABannedUserIsRejectedAndNotCachedInvalid(t *testing.T) {
	banned := true
	tenantlive.SetModerationCheck(func(tenantID, keyID, userID string) bool {
		return banned && userID == "user-banned"
	})
	t.Cleanup(func() { tenantlive.SetModerationCheck(nil) })

	h := newHostScopeHarness(apikeyq.APIKeyReadModel{ID: "key-1", OrgID: strp(tenantA), UserID: strp("user-banned")})
	if rec := h.serve(t, tenantAKey, nil); rec.Code != http.StatusUnauthorized || h.reached {
		t.Fatalf("banned: status = %d, reached = %v", rec.Code, h.reached)
	}
	hash, _ := apikeylib.HashWithSecret(tenantAKey, hostScopeSecret)
	if _, _, _, _, _, hit := h.interceptor.lookupCache(hash); hit {
		t.Fatal("a moderated refusal was cached")
	}
	banned = false
	if rec := h.serve(t, tenantAKey, nil); rec.Code != http.StatusNoContent || !h.reached {
		t.Fatalf("after lifting: status = %d", rec.Code)
	}
}
