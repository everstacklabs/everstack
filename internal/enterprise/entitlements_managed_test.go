package enterprise

import (
	"context"
	"testing"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

// TestManagedGatewayNeverFallsBackToCE pins the rule that a shared cloud
// gateway must not resolve an identified tenant through the self-hosted
// licensing path.
//
// The failure this guards against shipped silently: with no tenant config on
// the gateway pod and no instance licence, every tenant on everstack-prod
// resolved Source "ce", so paying customers ran on free-plan limits. The
// branch sits above the edition check on purpose, which is also why this test
// works in an untagged (CE) binary where the licence branch is unreachable.
func TestManagedGatewayNeverFallsBackToCE(t *testing.T) {
	if IsDev() {
		t.Skip("dev builds resolve everything unlimited")
	}

	anonymous := context.Background()

	t.Run("managed gateway, NO tenant identity, keeps the stricter path", func(t *testing.T) {
		SetManagedGateway(true)
		t.Cleanup(func() { SetManagedGateway(false) })

		// The hole to avoid: "managed mode -> unlimited" would hand unlimited
		// entitlements to exactly the requests that failed tenant resolution.
		ent := ResolveEntitlements(anonymous, nil)
		if ent.Source == "managed-bypass" {
			t.Fatal("a request with no tenant identity must not inherit the managed bypass")
		}
		if _, capped := ent.Limit(UsageTypeAgents); !capped {
			t.Error("unidentified requests must still resolve caps")
		}
	})

	t.Run("self-hosted gateway is unaffected", func(t *testing.T) {
		SetManagedGateway(false)

		if ent.Source != "ce" {
			t.Fatalf("Source = %q, want ce on a self-hosted gateway", ent.Source)
		}
	})
}
