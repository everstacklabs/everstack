package middleware

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/api/common"
	apikeylib "github.com/everstacklabs/everstack/internal/lib/apikey"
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

func TestValidateAPIKeyInstallsVerifiedTenantPrincipal(t *testing.T) {
	interceptor := NewAPIKeyInterceptorWithPolicy(false, nil)
	const key = "storage-api-key"
	hash, ok := apikeylib.HashWithSecret(key, "test-hash-secret")
	if !ok {
		t.Fatal("failed to hash test API key")
	}
	interceptor.cache.Store(hash, cacheEntry{
		valid:     true,
		orgID:     "tenant-1",
		expiresAt: time.Now().Add(time.Minute),
	})

	ctx := contextkeys.WithAPIKeyHashSecret(context.Background(), "test-hash-secret")
	header := http.Header{}
	header.Set(common.EverstackApiKey, key)
	ctx, err := interceptor.validateAPIKey(ctx, header, "/everstack.storage.v1.ObjectStorageService/ListObjects", "corr-test")
	if err != nil {
		t.Fatalf("validateAPIKey() error = %v", err)
	}
	if !contextkeys.IsTenantAuthenticated(ctx) {
		t.Fatal("validated API key context is not marked authenticated")
	}
	if got := contextkeys.GetTenantID(ctx); got != "tenant-1" {
		t.Fatalf("tenant = %q, want tenant-1", got)
	}
	if got := contextkeys.GetAPIKeyHash(ctx); got != hash {
		t.Fatalf("API key hash = %q, want %q", got, hash)
	}
}
