package keyidentity

import "testing"

func TestInvalidIdentityRolloutFlagFailsValidation(t *testing.T) {
	t.Setenv(WriteStableEnv, "enabled")
	if err := Validate(); err == nil {
		t.Fatal("invalid identity rollout flag accepted")
	}
}
