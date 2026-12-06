package validator

import "testing"

func TestSandboxLogHistoryConfigFromEnvironment(t *testing.T) {
	t.Setenv("EVS_FEATURES_SANDBOX_LOG_HISTORY_ENABLED", "")
	t.Setenv("EVS_FEATURES_SANDBOX_LOG_HISTORY_ENTERPRISE_RETENTION_DAYS", "")
	cfg, err := SandboxLogHistoryConfigFromEnvironment()
	if err != nil || cfg.Enabled {
		t.Fatalf("default config = %+v, %v", cfg, err)
	}
	t.Setenv("EVS_FEATURES_SANDBOX_LOG_HISTORY_ENABLED", "true")
	t.Setenv("EVS_FEATURES_SANDBOX_LOG_HISTORY_ENTERPRISE_RETENTION_DAYS", "120")
	cfg, err = SandboxLogHistoryConfigFromEnvironment()
	if err != nil || !cfg.Enabled || cfg.EnterpriseRetentionDays != 120 {
		t.Fatalf("environment config = %+v, %v", cfg, err)
	}
}

func TestSandboxLogHistoryEnterpriseRetentionBounds(t *testing.T) {
	t.Setenv("EVS_FEATURES_SANDBOX_LOG_HISTORY_ENTERPRISE_RETENTION_DAYS", "401")
	if _, err := SandboxLogHistoryConfigFromEnvironment(); err == nil {
		t.Error("environment loader accepted 401 days")
	}
	cfg := &Config{Features: &FeaturesConfig{}}
	cfg.Features.Sandbox.LogHistory.EnterpriseRetentionDays = 400
	if err := ValidateAndFix(cfg); err != nil {
		t.Fatalf("validator rejected 400 days: %v", err)
	}
	cfg.Features.Sandbox.LogHistory.EnterpriseRetentionDays = 401
	if err := ValidateAndFix(cfg); err == nil {
		t.Error("validator accepted 401 days")
	}
}
