package sandbox

import (
	"context"
	"errors"
	"testing"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/sandbox/recovery"
)

func TestCheckpointAdmissionResolvesInstanceRetention(t *testing.T) {
	retention.SetResolver(func(ctx context.Context) (bool, error) {
		return contextkeys.ExtractTenantID(ctx) == "protected", nil
	})
	t.Cleanup(func() { retention.SetResolver(nil) })
	for _, instance := range []string{"protected", "ordinary"} {
		_, err := (&SandboxManager{}).CaptureCheckpoint(t.Context(), recovery.Scope{TenantID: "org", InstanceID: instance}, "sandbox", "key", 0)
		if errors.Is(err, retention.ErrContentPersistence) != (instance == "protected") {
			t.Fatalf("instance %s: %v", instance, err)
		}
	}
}
