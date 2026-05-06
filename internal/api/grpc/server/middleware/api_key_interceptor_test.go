package middleware

import (
	"context"
	"net/http"
	"testing"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/pkg/tenant"
)

func TestValidateAPIKey_BypassesForTenantContext(t *testing.T) {
	interceptor := NewAPIKeyInterceptorWithPolicy(false, nil)

	ctx := tenant.WithConfig(context.Background(), &tenant.Config{
		InstanceID:     "inst-test",
		OrganizationID: "org-test",
		SchemaName:     "inst_test_schema",
	})

	if _, err := interceptor.validateAPIKey(ctx, http.Header{}, "/everstack.gateway.v1.GatewayService/ListModels", "corr-test"); err != nil {
		t.Fatalf("expected tenant-context request to bypass API key validation, got error: %v", err)
	}
}

func TestValidateAPIKey_BypassesForTenantAuthenticatedFlag(t *testing.T) {
	interceptor := NewAPIKeyInterceptorWithPolicy(false, nil)

	ctx := contextkeys.WithTenantAuthenticated(context.Background())
	if _, err := interceptor.validateAPIKey(ctx, http.Header{}, "/everstack.agents.v1.AgentsService/ListAgents", "corr-test"); err != nil {
		t.Fatalf("expected tenant-authenticated request to bypass API key validation, got error: %v", err)
	}
}

