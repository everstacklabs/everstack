package sessionlivetest

import (
	"os"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
)

func TestFallbackScratchDatabase(t *testing.T) {
	if os.Getenv(pgscratch.EnvDSN) == "" {
		t.Skip("real PostgreSQL fixture required")
	}
	t.Setenv(DSNEnv, "")
	ran := false
	t.Run("CE", func(t *testing.T) {
		env := NewCE(t)
		ran = env.DB != nil
	})
	if !ran {
		t.Fatal("the session fixture skipped despite EVS_TEST_PG_DSN")
	}
}
