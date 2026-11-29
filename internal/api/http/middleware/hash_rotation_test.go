package middleware

import (
	"context"
	"github.com/everstacklabs/everstack/internal/cqrs"
	apikeylib "github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/query"
	apikeyq "github.com/everstacklabs/everstack/internal/query/handlers/api_key"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
)

type rotationLookup struct {
	calls   int
	revoked bool
}

func (*rotationLookup) QueryType() string { return "GetApiKeyByHash" }
func (s *rotationLookup) Handle(_ context.Context, q query.Query) (interface{}, error) {
	s.calls++
	got := q.(*apikeyq.GetApiKeyByHashQuery)
	old, _ := apikeylib.HashWithSecret("evs_sk_rotation_test", "legacy-test")
	if s.revoked || len(got.Candidates) != 2 || got.Candidates[1].Hash != old || got.Candidates[1].Version != 0 {
		return nil, nil
	}
	tenant := "rotation-tenant"
	return apikeyq.APIKeyReadModel{ID: "rotation-key", OrgID: &tenant}, nil
}
func TestHashRotationTransportAndCache(t *testing.T) {
	if os.Getenv("EVS_HASH_ROTATION_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestHashRotationTransportAndCache$", "-test.count=1")
		cmd.Env = append(os.Environ(), "EVS_HASH_ROTATION_CHILD=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("rotation subprocess failed: %s", out)
		}
		return
	}
	t.Setenv("EVS_API_KEY_HASH_SECRET", strings.Repeat("n", 40))
	t.Setenv("EVS_API_KEY_HASH_WRITE_VERSION", "1")
	t.Setenv("EVS_API_KEY_HASH_READ_SECRETS", `{"0":"legacy-test"}`)
	t.Setenv("EVS_API_KEY_STABLE_IDENTITY", "true")
	store := &rotationLookup{}
	bus := query.NewQueryBus()
	bus.RegisterHandler(store)
	ctx := cqrs.WithSystem(context.Background(), &cqrs.System{QueryBus: bus})
	i := NewAPIKeyInterceptor(false)
	handler := i.WithAPIKeyValidation(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if contextkeys.ExtractUserID(r.Context(), "") != "apikey:rotation-key" {
			t.Error("unstable principal after rotation")
		}
		w.WriteHeader(204)
	}))
	call := func() int {
		r := httptest.NewRequest("POST", "/v1/chat/completions", nil)
		r.Header.Set("x-evs-api-key", "evs_sk_rotation_test")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r.WithContext(ctx))
		return w.Code
	}
	if call() != 204 || call() != 204 || store.calls != 1 {
		t.Fatal("cold/warm legacy-key authentication failed")
	}
	store.revoked = true
	apikeylib.InvalidateCaches("", "rotation-key")
	if call() != 401 || store.calls != 2 {
		t.Fatal("revoked upgraded key remained cached")
	}

}
