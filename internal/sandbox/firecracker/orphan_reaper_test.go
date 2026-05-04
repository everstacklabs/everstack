package firecracker

import (
	"testing"
	"time"
)

type fakeBackend struct{ pids []int }

func (f *fakeBackend) TrackedPIDs() []int { return f.pids }

// TestPidSet verifies the set construction the reaper uses to
// distinguish tracked from untracked PIDs.
func TestPidSet(t *testing.T) {
	s := pidSet([]int{1, 2, 3, 1})
	if len(s) != 3 {
		t.Fatalf("expected 3 unique pids, got %d", len(s))
	}
	for _, want := range []int{1, 2, 3} {
		if _, ok := s[want]; !ok {
			t.Fatalf("missing pid %d", want)
		}
	}
}

// TestStartOrphanReaper_DryRunNoOp boots the reaper on a backend
// with no tracked PIDs and a tiny interval. On non-Linux builds
// findFirecrackerChildren is a stub returning empty, so no kill is
// attempted. We just verify the goroutine starts and stops cleanly.
func TestStartOrphanReaper_DryRunNoOp(t *testing.T) {
	r := StartOrphanReaper(&fakeBackend{pids: []int{42}}, OrphanReaperConfig{
		Interval:    50 * time.Millisecond,
		GracePeriod: 1 * time.Second,
		DryRun:      true,
	})
	time.Sleep(150 * time.Millisecond)
	r.Stop()
}
