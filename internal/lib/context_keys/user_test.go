package contextkeys

import (
	"context"
	"testing"
)

func TestWithAuthenticatedAPIKeyInstallsVerifiedPrincipal(t *testing.T) {
	ctx := WithAuthenticatedAPIKey(context.Background(), "tenant-1", "hash-1")
	if !IsTenantAuthenticated(ctx) {
		t.Fatal("API key context is not marked authenticated")
	}
	if got := GetTenantID(ctx); got != "tenant-1" {
		t.Fatalf("tenant = %q, want tenant-1", got)
	}
	if got := GetAPIKeyHash(ctx); got != "hash-1" {
		t.Fatalf("API key hash = %q, want hash-1", got)
	}
}
