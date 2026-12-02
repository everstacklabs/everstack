package firecracker

import (
	"context"
	"testing"
	"time"
)

func TestPoolReleaseHoldsCapacityWhileCaptureBlocksDestroy(t *testing.T) {
	p := NewVMPool(FirecrackerConfig{Pool: VMPoolConfig{MaxTotal: 1}})
	p.active = 1
	vm := &MicroVM{ID: "capturing", workDir: t.TempDir()}
	vm.operationMu.Lock()
	done := make(chan struct{})
	go func() { p.Release(context.Background(), vm); close(done) }()
	select {
	case <-done:
		t.Fatal("destroy bypassed the capture lock")
	case <-time.After(50 * time.Millisecond):
	}
	p.mu.Lock()
	active := p.active
	p.mu.Unlock()
	vm.operationMu.Unlock()
	<-done
	if active != 1 {
		t.Fatalf("released live capture compute slot: %d", active)
	}
	if p.active != 0 {
		t.Fatal("finished teardown leaked compute slot")
	}
}
