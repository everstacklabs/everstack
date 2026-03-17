package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/pkg/tenant"
)

func TestWithAPIKeyValidation_BypassesForTenantContext(t *testing.T) {
	interceptor := NewAPIKeyInterceptor(false)
	handler := interceptor.WithAPIKeyValidation(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	req := httptest.NewRequest(http.MethodPost, "/v1/some-endpoint", nil)
	req = req.WithContext(tenant.WithConfig(req.Context(), &tenant.Config{
		InstanceID:     "inst-test",
		OrganizationID: "org-test",
		SchemaName:     "inst_test_schema",
	}))
	rr := httptest.NewRecorder()

	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("expected %d, got %d", http.StatusNoContent, rr.Code)
	}
}

func TestWithAPIKeyValidation_BypassesForTenantAuthenticatedFlag(t *testing.T) {
	interceptor := NewAPIKeyInterceptor(false)
	handler := interceptor.WithAPIKeyValidation(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	req := httptest.NewRequest(http.MethodPost, "/v1/some-endpoint", nil)
	req = req.WithContext(contextkeys.WithTenantAuthenticated(req.Context()))
	rr := httptest.NewRecorder()

	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("expected %d, got %d", http.StatusNoContent, rr.Code)
	}
}
