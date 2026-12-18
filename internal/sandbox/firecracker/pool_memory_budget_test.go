package firecracker

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/sandbox"
)

// A pool whose count cap has room must still refuse a VM that would push
// committed memory past the budget, with the error the load balancer reads
// as a capacity refusal, and admit it again once memory is given back.
func TestPoolRefusesVMsPastTheMemoryBudget(t *testing.T) {
	cfg := DefaultFirecrackerConfig()
	cfg.Pool.MinSize, cfg.Pool.MaxSize, cfg.Pool.MaxTotal = 0, 0, 40
	cfg.VM.MemoryMB = 512
	// Room for three 1 GiB VMs (1088 MiB each with overhead), not four.
	cfg.Pool.MemoryBudgetMB = 3 * (1024 + vmOverheadMB)
	p := newVMPool(cfg)

	orig := createVMFromRootfsFn
	t.Cleanup(func() { createVMFromRootfsFn = orig })
	createVMFromRootfsFn = func(_ context.Context, _ FirecrackerConfig, id string, ic sandbox.InstanceConfig, _ string) (*MicroVM, error) {
		return &MicroVM{ID: id, MemoryMB: ic.MemoryMB}, nil
	}

	big := sandbox.InstanceConfig{MemoryMB: 1024}
	var vms []*MicroVM
	for i := 0; i < 3; i++ {
		vm, err := p.acquireFromRootfs(context.Background(), "big", big, "rootfs")
		if err != nil {
			t.Fatalf("VM %d inside the budget was refused: %v", i+1, err)
		}
		vms = append(vms, vm)
	}
	if _, err := p.acquireFromRootfs(context.Background(), "big", big, "rootfs"); err == nil || !strings.Contains(err.Error(), "VM pool exhausted") {
		t.Fatalf("fourth 1 GiB VM got past the memory budget: %v", err)
	}
	if got, want := p.CommittedMemoryMB(), 3*(1024+vmOverheadMB); got != want {
		t.Fatalf("committed memory = %d MiB, want %d", got, want)
	}

	// Releasing one VM frees its memory, so the next one is admitted.
	p.mu.Lock()
	p.releaseLocked(vms[0].poolMemMB)
	p.mu.Unlock()
	if _, err := p.acquireFromRootfs(context.Background(), "big", big, "rootfs"); err != nil {
		t.Fatalf("VM refused after memory was given back: %v", err)
	}
}

// Default-size VMs fill the count cap before the budget when the budget is
// sized for them, which is the case the raised prod cap relies on.
func TestDefaultSizeVMsReachTheCountCap(t *testing.T) {
	cfg := DefaultFirecrackerConfig()
	cfg.Pool.MinSize, cfg.Pool.MaxSize, cfg.Pool.MaxTotal = 0, 0, 40
	cfg.VM.MemoryMB = 512
	cfg.Pool.MemoryBudgetMB = 26 * 1024
	p := newVMPool(cfg)

	p.mu.Lock()
	defer p.mu.Unlock()
	for i := 0; i < 40; i++ {
		if err := p.admitLocked(p.footprintMB(0)); err != nil {
			t.Fatalf("default VM %d refused: %v", i+1, err)
		}
	}
	err := p.admitLocked(p.footprintMB(0))
	if err == nil || !strings.Contains(err.Error(), "40 total VMs") {
		t.Fatalf("41st VM should hit the count cap, got %v", err)
	}
}

// A failed boot gives its reservation back, so failures don't leak memory
// until the pool refuses everything.
func TestFailedBootReturnsItsMemory(t *testing.T) {
	cfg := DefaultFirecrackerConfig()
	cfg.Pool.MinSize, cfg.Pool.MaxSize, cfg.Pool.MaxTotal = 0, 0, 10
	cfg.Pool.MemoryBudgetMB = 4096
	p := newVMPool(cfg)

	orig := createVMFromRootfsFn
	t.Cleanup(func() { createVMFromRootfsFn = orig })
	createVMFromRootfsFn = func(context.Context, FirecrackerConfig, string, sandbox.InstanceConfig, string) (*MicroVM, error) {
		return nil, errors.New("boot failed")
	}
	for i := 0; i < 20; i++ {
		_, _ = p.acquireFromRootfs(context.Background(), "x", sandbox.InstanceConfig{MemoryMB: 2048}, "rootfs")
	}
	if got := p.CommittedMemoryMB(); got != 0 {
		t.Fatalf("failed boots leaked %d MiB", got)
	}
	if p.active != 0 {
		t.Fatalf("failed boots leaked %d slots", p.active)
	}
}

// Warm boots count against the budget too, so a warm pool can't fill the
// memory that cold creates were promised.
func TestWarmSlotsRespectTheMemoryBudget(t *testing.T) {
	cfg := DefaultFirecrackerConfig()
	cfg.Pool.MinSize, cfg.Pool.MaxSize, cfg.Pool.MaxTotal = 5, 5, 10
	cfg.VM.MemoryMB = 512
	cfg.Pool.MemoryBudgetMB = 2 * (512 + vmOverheadMB)
	p := newVMPool(cfg)

	if !p.reserveWarmSlot() || !p.reserveWarmSlot() {
		t.Fatal("warm slots inside the budget were refused")
	}
	if p.reserveWarmSlot() {
		t.Fatal("third warm slot got past the memory budget")
	}
}

// With no budget configured the pool behaves as before: only the count cap.
func TestNoBudgetMeansCountCapOnly(t *testing.T) {
	cfg := DefaultFirecrackerConfig()
	cfg.Pool.MinSize, cfg.Pool.MaxSize, cfg.Pool.MaxTotal = 0, 0, 3
	p := newVMPool(cfg)

	p.mu.Lock()
	defer p.mu.Unlock()
	for i := 0; i < 3; i++ {
		if err := p.admitLocked(p.footprintMB(64 * 1024)); err != nil {
			t.Fatalf("VM %d refused with no budget: %v", i+1, err)
		}
	}
	if err := p.admitLocked(p.footprintMB(0)); err == nil {
		t.Fatal("count cap not enforced")
	}
}
