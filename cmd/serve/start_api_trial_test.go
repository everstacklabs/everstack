package serve

import (
	"context"
	"testing"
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
