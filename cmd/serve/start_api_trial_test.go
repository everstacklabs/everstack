package serve

import (
	"context"
	"github.com/everstacklabs/everstack/internal/enterprise"
	"testing"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

func TestIsManagedGatewayRecognizesEveryCloudTopology(t *testing.T) {
	t.Setenv("EVS_PLATFORM_DSN", "")
	if isManagedGateway(false) {
		t.Fatal("standalone gateway was classified as managed")
	}
	if !isManagedGateway(true) {
		t.Fatal("gateway with a shared database was not classified as managed")
	}

	t.Setenv("EVS_PLATFORM_DSN", "postgres://platform.example/everstack")
	if !isManagedGateway(false) {
		t.Fatal("gateway with EVS_PLATFORM_DSN was not classified as managed")
	}
}

func TestGatewayRuntimeContextMarksPlatformDSNTopologyAsShared(t *testing.T) {
	t.Setenv("EVS_PLATFORM_DSN", "postgres://platform.example/everstack")

	ctx, managed := gatewayRuntimeContext(context.Background(), false)
	if !managed {
		t.Fatal("gateway with EVS_PLATFORM_DSN was not classified as managed")
	}
	if shared, _ := ctx.Value(contextkeys.SharedGatewayMode).(bool); !shared {
		t.Fatal("managed gateway context did not enable tenant-scoped provider routing")
	}
}

func TestShouldStartSelfHostedCloudLicensingMatchesBuildEdition(t *testing.T) {
	if shouldStartSelfHostedCloudLicensing(true) {
		t.Fatal("managed gateway enabled self-hosted cloud licensing")
	}

	want := enterprise.Edition() != "ce"
	if got := shouldStartSelfHostedCloudLicensing(false); got != want {
		t.Fatalf("shouldStartSelfHostedCloudLicensing(false) = %t, want %t for %s edition", got, want, enterprise.Edition())
	}
}

// The inference usage reporter must post request/token totals to billing's
// usage snapshot endpoint, not the sandbox heartbeat endpoint the sandbox
// reporter is configured with: the sandbox handler decodes no token fields,
// so totals posted there are silently dropped (it returns 200).
