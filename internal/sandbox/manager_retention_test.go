package sandbox

import (
	"context"
	"errors"
	"testing"
	"time"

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

func TestPersistentSandboxIdleWindow(t *testing.T) {
	for _, tier := range []string{"free", "basic", "pro", "unknown", "enterprise"} {
		want := 15 * time.Minute
		if tier == "enterprise" {
			want = 0
		}
		if got := ResolveTrooperIdleTimeout(tier); got != want {
			t.Errorf("idle window for %s = %v, want %v", tier, got, want)
		}
	}

	inst := &Instance{ID: "wks_agent", Persistent: true, Status: StatusRunning, LifecycleState: LifecycleRunning}
	m := &SandboxManager{instances: map[string]*Instance{"session": inst}}
	for _, tc := range []struct {
		idle  time.Duration
		sleep bool
	}{
		{time.Minute, false},
		{15*time.Minute - time.Second, false},
		{15*time.Minute + time.Second, true},
	} {
		inst.LastUsedAt = time.Now().Add(-tc.idle)
		if got := len(m.IdleSleepCandidatesSpecial()) > 0; got != tc.sleep {
			t.Errorf("idle checker selected sandbox after %v idle = %t, want %t", tc.idle, got, tc.sleep)
		}
		if got := len(m.GetExpiredInstances()) > 0; got != tc.sleep {
			t.Errorf("legacy reaper selected sandbox after %v idle = %t, want %t", tc.idle, got, tc.sleep)
		}
	}
}
