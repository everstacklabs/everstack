package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/everstacklabs/everstack/internal/api/common"
	"github.com/everstacklabs/everstack/internal/cqrs"
	apikeylib "github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/query"
	apikeyq "github.com/everstacklabs/everstack/internal/query/handlers/api_key"
)

// flakyKeyStore fails its first `failures` lookups the way a database that is
// out of connections does, then answers normally.
type flakyKeyStore struct {
	failures int
	calls    int
}

func (s *flakyKeyStore) QueryType() string { return "GetApiKeyByHash" }

func (s *flakyKeyStore) Handle(_ context.Context, q query.Query) (interface{}, error) {
	s.calls++
	if s.calls <= s.failures {
		return nil, errors.New("failed to execute query: FATAL: sorry, too many clients already (SQLSTATE 53300)")
	}
	if h, _ := apikeylib.HashWithSecret(tenantAKey, hostScopeSecret); h == q.(*apikeyq.GetApiKeyByHashQuery).Hash {
		return apikeyq.APIKeyReadModel{ID: "key-a", OrgID: strp(tenantA)}, nil
	}
	return nil, nil
}

// A lookup that fails says nothing about the key. It is refused as retryable
// (503), and the next request with the same valid key is looked up again
// rather than refused from a cached "invalid".
func TestAFailedKeyLookupIsNotCachedAsInvalid(t *testing.T) {
	store := &flakyKeyStore{failures: 1}
	interceptor := NewAPIKeyInterceptor(false)
	do := func(key string) int {
		handler := interceptor.WithAPIKeyValidation(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		req.Header.Set(common.EverstackApiKey, key)
		bus := query.NewQueryBus()
		bus.RegisterHandler(store)
		ctx := contextkeys.WithAPIKeyHashSecret(req.Context(), hostScopeSecret)
		ctx = cqrs.WithSystem(ctx, &cqrs.System{QueryBus: bus})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req.WithContext(ctx))
		return rec.Code
	}

	if got := do(tenantAKey); got != http.StatusServiceUnavailable {
		t.Fatalf("lookup failed: status %d, want 503", got)
	}
	if got := do(tenantAKey); got != http.StatusNoContent {
		t.Fatalf("after the database recovered: status %d, want the request through", got)
	}
	if got := do(tenantAKey); got != http.StatusNoContent || store.calls != 2 {
		t.Fatalf("warm cache: status %d after %d lookups, want through after 2", got, store.calls)
	}

	// An unknown key is still refused and remembered as invalid.
	for n := 0; n < 2; n++ {
	}
	if store.calls != 3 {
		t.Fatalf("unknown key looked up %d times in all, want once (cached)", store.calls-2)
	}
}
