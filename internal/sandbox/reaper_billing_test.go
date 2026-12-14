package sandbox

import (
	"context"
	"sync/atomic"
	"testing"
)

type recoveryBackend struct {
	openAIDestroyBackend
	sweeps atomic.Int32
}

func (b *recoveryBackend) Healthy(context.Context) error {
	b.sweeps.Add(1)
	return nil
}

func TestRecoveryStartsAfterManagerSetup(t *testing.T) {
	t.Setenv("EVS_SANDBOX_RECONCILER_ENABLED", "false")
	for _, accessOnly := range []bool{true, false} {
		b := &recoveryBackend{}
		m := NewManager(b, GlobalSandboxConfig{})
		if accessOnly {
			m.SetAccessOnly()
		}
		m.TriggerRecoverySweep()
		if err := m.DestroyAll(context.Background()); err != nil {
			t.Fatal(err)
		}
		want := int32(1)
		if accessOnly {
			want = 0
		}
		if got := b.sweeps.Load(); got != want {
			t.Errorf("access only %t: %d sweeps, want %d", accessOnly, got, want)
		}
	}
}
