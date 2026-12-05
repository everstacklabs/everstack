package contextkeys

import (
	"context"
	"testing"
)

func TestFeatureKeepsBillingAndTenantContext(t *testing.T) {
	parent := WithTenantID(context.Background(), "tenant")
	ctx := WithFeature(parent, "issues.explain")
	if Feature(parent) != "" || Feature(ctx) != "issues.explain" || GetTenantID(ctx) != "tenant" || IsInternalCall(ctx) {
		t.Fatal("feature changed request semantics")
	}
}
