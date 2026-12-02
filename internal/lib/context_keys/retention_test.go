package contextkeys

import (
	"context"
	"testing"

	"github.com/everstacklabs/everstack/internal/retention"
)

func TestTenantSwitchDoesNotInheritRetentionDecision(t *testing.T) {
	retention.SetResolver(func(ctx context.Context) (bool, error) { return GetTenantID(ctx) == "protected", nil })
	t.Cleanup(func() { retention.SetResolver(nil) })
	ctx := retention.WithPolicy(WithTenantID(t.Context(), "standard"), false)
	if retention.Enabled(ctx) {
		t.Fatal("standard tenant restricted")
	}
	ctx = WithTenantID(ctx, "protected")
	if !retention.Enabled(ctx) {
		t.Fatal("tenant switch inherited standard policy")
	}
	ctx = retention.WithPolicy(ctx, true)
	ctx = WithTenantID(ctx, "standard")
	if retention.Enabled(ctx) {
		t.Fatal("tenant switch inherited protected policy")
	}
}
