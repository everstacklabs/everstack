package validator

import (
	"reflect"
	"testing"

	"github.com/mitchellh/mapstructure"
)

func TestDeprecatedDockerKeys(t *testing.T) {
	falseValue := false
	zero := 0
	cfg := IsolatedFunctionsFeaturesConfig{
		DockerHost:          "unix:///var/run/docker.sock",
		DockerAutoDetect:    &falseValue,
		DockerFallbackHosts: []string{"unix:///custom/docker.sock"},
		ImagePrefix:         "example/runtime",
		Pool: ContainerPoolFeaturesConfig{
			Enabled:            &falseValue,
			IdleTimeoutSeconds: &zero,
		},
	}
	want := []string{
		"docker_auto_detect",
		"docker_fallback_hosts",
		"docker_host",
		"image_prefix",
		"pool.enabled",
		"pool.idle_timeout_seconds",
	}
	if got := cfg.DeprecatedDockerKeys(); !reflect.DeepEqual(got, want) {
		t.Fatalf("keys = %v, want %v", got, want)
	}
}

func TestDeprecatedDockerConfigStillParses(t *testing.T) {
	raw := map[string]interface{}{
		"backend":               "docker",
		"docker_host":           "unix:///var/run/docker.sock",
		"docker_auto_detect":    false,
		"docker_fallback_hosts": []string{"unix:///custom/docker.sock"},
		"image_prefix":          "example/runtime",
		"pool": map[string]interface{}{
			"enabled":              false,
			"min_per_runtime":      0,
			"max_per_runtime":      10,
			"idle_timeout_seconds": 0,
			"max_uses":             100,
			"warmup_on_start":      false,
		},
	}
	var cfg IsolatedFunctionsFeaturesConfig
	if err := mapstructure.Decode(raw, &cfg); err != nil {
		t.Fatalf("decode legacy config: %v", err)
	}
	if cfg.DockerHost == "" || cfg.DockerAutoDetect == nil || cfg.Pool.Enabled == nil || cfg.Pool.MinContainersPerRuntime == nil {
		t.Fatalf("legacy config not retained for compatibility: %+v", cfg)
	}
}
