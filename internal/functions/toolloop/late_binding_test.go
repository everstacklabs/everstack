package toolloop

import (
	"context"
	"database/sql"
	"sync"
	"testing"

	"github.com/everstacklabs/everstack/internal/functions/executor"
	functioninvoker "github.com/everstacklabs/everstack/internal/functions/invoker"
	"github.com/everstacklabs/everstack/internal/functions/isolation"
	functionsquery "github.com/everstacklabs/everstack/internal/query/handlers/functions"
)

const lateBindingFunctionID = "33333333-3333-4333-8333-333333333333"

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
	lookup := &lateBindingLookup{fn: &functionsquery.FunctionReadModel{
		ID: lateBindingFunctionID, TenantID: "tenant-a", Name: "function-a", Mode: string(executor.ModeIsolated),
		Runtime: sql.NullString{String: "nodejs20", Valid: true}, Code: sql.NullString{String: "export default () => 'ok'", Valid: true},
		Enabled: true, MemoryMB: 512, TimeoutMs: 5000,
	}}
	fnInvoker := functioninvoker.New(nil, registry, functioninvoker.Config{Lookup: lookup})
	return &LoopManager{
		handler: NewHandler(fnInvoker, DefaultConfig()),
		invoker: fnInvoker,
		enabled: true,
	}
}

type lateBindingLookup struct {
	fn *functionsquery.FunctionReadModel
}

func (l *lateBindingLookup) GetFunctionByID(context.Context, string, string) (*functionsquery.FunctionReadModel, error) {
	return l.fn, nil
}

func (l *lateBindingLookup) GetFunctionByName(context.Context, string, string, bool) (*functionsquery.FunctionReadModel, error) {
	return l.fn, nil
}

func (*lateBindingLookup) ListEnabledFunctionNames(context.Context, string, bool) ([]string, error) {
	return nil, nil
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
				_, _ = manager.invoker.Invoke(context.Background(), functioninvoker.Request{
					TenantID: "tenant-a", FunctionID: lateBindingFunctionID, Source: functioninvoker.SourceAPI, Arguments: map[string]interface{}{},
				})
			}
		}()
	}
	close(backend.startRelease)
	if err := <-bindDone; err != nil {
		t.Fatalf("bind: %v", err)
	}
	wg.Wait()

	result, err := manager.invoker.Invoke(context.Background(), functioninvoker.Request{
		TenantID: "tenant-a", FunctionID: lateBindingFunctionID, Source: functioninvoker.SourceAPI, Arguments: map[string]interface{}{},
	})
	if err != nil || result == nil || result.ToolResult == nil || !result.ToolResult.Success {
		t.Fatalf("execute after bind: result=%+v err=%v", result, err)
	}
}
