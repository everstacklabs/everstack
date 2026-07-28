package serve

import "testing"

func TestPublicModelMetricsEnabled(t *testing.T) {
	t.Run("defaults on for managed gateway", func(t *testing.T) {
		t.Setenv("EVS_PUBLIC_MODEL_METRICS_ENABLED", "")
		if !publicModelMetricsEnabled(true) {
			t.Fatal("expected managed gateway metrics to default on")
		}
	})

	t.Run("can be disabled for managed gateway", func(t *testing.T) {
		t.Setenv("EVS_PUBLIC_MODEL_METRICS_ENABLED", "false")
		if publicModelMetricsEnabled(true) {
			t.Fatal("expected explicit false to disable metrics")
		}
	})

	t.Run("cannot be enabled for self hosted gateway", func(t *testing.T) {
		t.Setenv("EVS_PUBLIC_MODEL_METRICS_ENABLED", "true")
		if publicModelMetricsEnabled(false) {
			t.Fatal("expected metrics to stay disabled outside managed cloud")
		}
	})
}

func TestPositiveEnvUint64(t *testing.T) {
	t.Run("uses configured positive value", func(t *testing.T) {
		t.Setenv("EVS_PUBLIC_MODEL_METRICS_MIN_TENANTS", "12")
		if got := positiveEnvUint64("EVS_PUBLIC_MODEL_METRICS_MIN_TENANTS", 5); got != 12 {
			t.Fatalf("positiveEnvUint64() = %d, want 12", got)
		}
	})

	for _, value := range []string{"", "0", "-2", "invalid"} {
		t.Run("falls back for "+value, func(t *testing.T) {
			t.Setenv("EVS_PUBLIC_MODEL_METRICS_MIN_TENANTS", value)
			if got := positiveEnvUint64("EVS_PUBLIC_MODEL_METRICS_MIN_TENANTS", 5); got != 5 {
				t.Fatalf("positiveEnvUint64() = %d, want fallback 5", got)
			}
		})
	}
}

func TestEnvUint64AtLeastEnforcesPrivacyFloor(t *testing.T) {
	t.Setenv("EVS_PUBLIC_MODEL_METRICS_MIN_TENANTS", "1")
	if got := envUint64AtLeast("EVS_PUBLIC_MODEL_METRICS_MIN_TENANTS", 5); got != 5 {
		t.Fatalf("envUint64AtLeast() = %d, want floor 5", got)
	}

	t.Setenv("EVS_PUBLIC_MODEL_METRICS_MIN_TENANTS", "12")
	if got := envUint64AtLeast("EVS_PUBLIC_MODEL_METRICS_MIN_TENANTS", 5); got != 12 {
		t.Fatalf("envUint64AtLeast() = %d, want configured value 12", got)
	}
}
