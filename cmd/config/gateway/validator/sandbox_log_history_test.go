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
