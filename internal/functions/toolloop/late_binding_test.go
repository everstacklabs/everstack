package toolloop

import (
	"context"
	"sync"
	"testing"

	"github.com/everstacklabs/everstack/internal/functions/executor"
	"github.com/everstacklabs/everstack/internal/functions/isolation"
)

type lateBindingBackend struct {
	startEntered chan struct{}
	startRelease chan struct{}
	startOnce    sync.Once
}

func (b *lateBindingBackend) Name() string { return "test" }
func (b *lateBindingBackend) Start(ctx context.Context) error {
	b.startOnce.Do(func() { close(b.startEntered) })
	select {
	case <-b.startRelease:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (*lateBindingBackend) Stop(context.Context) error { return nil }
func (*lateBindingBackend) SupportsRuntime(isolation.Runtime) bool {
	return true
}
func (*lateBindingBackend) Execute(context.Context, isolation.ExecutionRequest) (*isolation.ExecutionResult, error) {
	return &isolation.ExecutionResult{Success: true, Result: "ok"}, nil
}
func (*lateBindingBackend) Stats() isolation.BackendStats {
	return isolation.BackendStats{Name: "test"}
}

func newLateBindingLoopManager() *LoopManager {
	registry := executor.NewRegistry()
	registry.RegisterExecutor(executor.NewWebhookExecutor())
	return &LoopManager{
		handler: &Handler{registry: registry},
		enabled: true,
	}
}

func TestIsolationBackendAvailabilityChangesAfterLateBinding(t *testing.T) {
	manager := newLateBindingLoopManager()
	if manager.HasIsolationBackend() {
		t.Fatal("backend available before binding")
	}
	backend := &lateBindingBackend{startEntered: make(chan struct{}), startRelease: make(chan struct{})}
	done := make(chan error, 1)
	go func() { done <- manager.SetIsolationBackend(context.Background(), backend) }()
	<-backend.startEntered
	if manager.HasIsolationBackend() {
		t.Fatal("backend published before Start completed")
	}
	close(backend.startRelease)
	if err := <-done; err != nil {
		t.Fatalf("bind: %v", err)
	}
	if !manager.HasIsolationBackend() {
		t.Fatal("backend unavailable after binding")
	}
}

func TestConcurrentExecuteDuringLateBindingIsRaceFree(t *testing.T) {
	manager := newLateBindingLoopManager()
	backend := &lateBindingBackend{startEntered: make(chan struct{}), startRelease: make(chan struct{})}
	bindDone := make(chan error, 1)
	go func() { bindDone <- manager.SetIsolationBackend(context.Background(), backend) }()
	<-backend.startEntered

	const workers = 20
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for attempt := 0; attempt < 50; attempt++ {
				_, _ = manager.handler.registry.Execute(
					context.Background(),
					&executor.ExecutionContext{TenantID: "tenant-a"},
					&executor.FunctionConfig{
						ID:        "function-a",
						Mode:      executor.ModeIsolated,
						Runtime:   "nodejs20",
						Code:      "export default () => 'ok'",
						MemoryMB:  512,
						TimeoutMs: 5000,
					},
					&executor.ToolCall{ID: "call-a"},
				)
			}
		}()
	}
	close(backend.startRelease)
	if err := <-bindDone; err != nil {
		t.Fatalf("bind: %v", err)
	}
	wg.Wait()

	result, err := manager.handler.registry.Execute(
		context.Background(),
		&executor.ExecutionContext{TenantID: "tenant-a"},
		&executor.FunctionConfig{
			ID:        "function-a",
			Mode:      executor.ModeIsolated,
			Runtime:   "nodejs20",
			Code:      "export default () => 'ok'",
			MemoryMB:  512,
			TimeoutMs: 5000,
		},
		&executor.ToolCall{ID: "call-a"},
	)
	if err != nil || result == nil || !result.Success {
		t.Fatalf("execute after bind: result=%+v err=%v", result, err)
	}
}
