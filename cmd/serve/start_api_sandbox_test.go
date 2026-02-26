package serve

import (
	"testing"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
)

func TestResolveSandboxBackendType(t *testing.T) {
	tests := []struct {
		name       string
		cfg        *validator.SandboxFeaturesConfig
		envBackend string
		sharedMode bool
		want       string
	}{
		{
			name: "explicit config backend wins",
			cfg: &validator.SandboxFeaturesConfig{
				Backend: "Firecracker",
			},
			envBackend: "kubernetes",
			sharedMode: true,
			want:       "firecracker",
		},
		{
			name: "shared mode coerces docker config to kubernetes",
			cfg: &validator.SandboxFeaturesConfig{
				Backend: "docker",
			},
			envBackend: "",
			sharedMode: true,
			want:       "kubernetes",
		},
		{
			name:       "env backend used when config missing",
			cfg:        nil,
			envBackend: "KUBERNETES",
			sharedMode: false,
			want:       "kubernetes",
		},
		{
			name:       "shared mode coerces docker env to kubernetes",
			cfg:        nil,
			envBackend: "docker",
			sharedMode: true,
			want:       "kubernetes",
		},
		{
			name:       "shared mode defaults to kubernetes",
			cfg:        nil,
			envBackend: "",
			sharedMode: true,
			want:       "kubernetes",
		},
		{
			name:       "self-hosted defaults to docker",
			cfg:        nil,
			envBackend: "",
			sharedMode: false,
			want:       "docker",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("EVS_SANDBOX_BACKEND", tt.envBackend)
			got := resolveSandboxBackendType(tt.cfg, tt.sharedMode)
			if got != tt.want {
				t.Fatalf("resolveSandboxBackendType() = %q, want %q", got, tt.want)
			}
		})
	}
}
