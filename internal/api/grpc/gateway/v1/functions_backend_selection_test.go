package v1

import (
	"testing"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
)

func TestResolveIsolatedFunctionsBackendDefaultsToSandbox(t *testing.T) {
	t.Setenv("EVS_ISOLATED_FUNCTIONS_BACKEND", "")
	if got := resolveIsolatedFunctionsBackend(&validator.FeaturesConfig{}); got != "sandbox" {
		t.Fatalf("backend = %q, want sandbox", got)
	}
}

func TestResolveIsolatedFunctionsBackendInheritsFirecrackerAgent(t *testing.T) {
	t.Setenv("EVS_ISOLATED_FUNCTIONS_BACKEND", "")
	features := &validator.FeaturesConfig{}
	features.Sandbox.Backend = "firecracker-agent"
	if got := resolveIsolatedFunctionsBackend(features); got != "firecracker-agent" {
		t.Fatalf("backend = %q, want firecracker-agent", got)
	}
}

func TestResolveIsolatedFunctionsBackendMapsRemovedBackendsToSandbox(t *testing.T) {
	for _, backend := range []string{"docker", "firecracker"} {
		t.Run(backend, func(t *testing.T) {
			t.Setenv("EVS_ISOLATED_FUNCTIONS_BACKEND", "")
			features := &validator.FeaturesConfig{}
			features.IsolatedFunctions.Backend = backend
			if got := resolveIsolatedFunctionsBackend(features); got != "sandbox" {
				t.Fatalf("backend = %q, want sandbox", got)
			}
		})
	}
}
