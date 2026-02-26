package middleware

import (
	"context"
	"net/http"
	"testing"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

func TestValidateAPIKey_BypassesForTenantContext(t *testing.T) {
	interceptor := NewAPIKeyInterceptorWithPolicy(false, nil)

	if err := interceptor.validateAPIKey(ctx, http.Header{}, "/everstack.gateway.v1.GatewayService/ListModels", "corr-test"); err != nil {
		t.Fatalf("expected tenant-context request to bypass API key validation, got error: %v", err)
	}
}

func TestValidateAPIKey_BypassesForTenantAuthenticatedFlag(t *testing.T) {
	interceptor := NewAPIKeyInterceptorWithPolicy(false, nil)

	ctx := context.WithValue(context.Background(), contextkeys.TenantAuthenticated, true)
	if err := interceptor.validateAPIKey(ctx, http.Header{}, "/everstack.agents.v1.AgentsService/ListAgents", "corr-test"); err != nil {
		t.Fatalf("expected tenant-authenticated request to bypass API key validation, got error: %v", err)
	}
}
