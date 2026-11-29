package backfill

import (
	"testing"

	"github.com/spf13/viper"
)

func TestCredentialBackfillUsesDeployedGatewayDSN(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("database.postgres.dsn", "config-dsn")
	t.Setenv("EVS_DATABASE_POSTGRES_DSN", "legacy-env-dsn")
	t.Setenv("EVS_POSTGRES_DSN", "gateway-env-dsn")
	if got := resolvePostgresDSN(""); got != "gateway-env-dsn" {
		t.Fatalf("backfill ignored the deployed gateway DSN: %q", got)
	}
	if got := resolvePostgresDSN("flag-dsn"); got != "flag-dsn" {
		t.Fatalf("explicit DSN lost precedence: %q", got)
	}
	t.Setenv("EVS_POSTGRES_DSN", "")
	if got := resolvePostgresDSN(""); got != "legacy-env-dsn" {
		t.Fatalf("legacy DSN alias lost: %q", got)
	}
	t.Setenv("EVS_DATABASE_POSTGRES_DSN", "")
	if got := resolvePostgresDSN(""); got != "config-dsn" {
		t.Fatalf("config DSN lost: %q", got)
	}
}
