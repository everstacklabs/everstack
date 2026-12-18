package gitplan

import (
	"context"
	"testing"

	"github.com/everstacklabs/everstack/pkg/tenant"
)

func planContext(ctx context.Context, id, tier string) context.Context {
	return tenant.WithConfig(ctx, &tenant.Config{InstanceID: id, PlanTier: &tier})
}

func TestPrivateRepoPlan(t *testing.T) {
	for _, tier := range []string{"free", "basic", "pro", "enterprise", "unknown"} {
		t.Run(tier, func(t *testing.T) {
			want := tier == "basic" || tier == "pro" || tier == "enterprise"
			if got := Allowed(planContext(t.Context(), "instance", tier)); got != want {
				t.Fatalf("%s allows private repo deploy: %v, want %v", tier, got, want)
			}
		})
	}
}
