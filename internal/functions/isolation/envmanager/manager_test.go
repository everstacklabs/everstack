package envmanager

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/functions/isolation"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

type fakeBackend struct {
	mu                 sync.Mutex
	created            []string
	createdConfigs     []sandbox.InstanceConfig
	destroyed          []string
	instances          []*sandbox.Instance
	dead               map[string]bool
	missingInterpreter string
	dispatchStarted    chan struct{}
	dispatchRelease    chan struct{}
	dispatchOnce       sync.Once
}

func newFakeBackend() *fakeBackend {
	return &fakeBackend{dead: make(map[string]bool)}
}

func (f *fakeBackend) Create(_ context.Context, id string, cfg sandbox.InstanceConfig) (*sandbox.Instance, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.created = append(f.created, id)
	f.createdConfigs = append(f.createdConfigs, cfg)
	return &sandbox.Instance{ID: id, Config: cfg, CreatedAt: time.Now()}, nil
}

func (f *fakeBackend) Exec(ctx context.Context, id string, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	f.mu.Lock()
	dead := f.dead[id]
	missing := f.missingInterpreter
	started := f.dispatchStarted
	release := f.dispatchRelease
	f.mu.Unlock()
	if dead {
		return nil, fmt.Errorf("environment %s is dead", id)
	}
	if len(req.Command) >= 2 && req.Command[1] == "--version" && req.Command[0] == missing {
		return &sandbox.ExecResult{ExitCode: 127, Stderr: missing + ": not found"}, nil
	}
	if commandHasWrapper(req.Command) {
		if started != nil {
			f.dispatchOnce.Do(func() { close(started) })
		}
		if release != nil {
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return &sandbox.ExecResult{ExitCode: 0, Stdout: `{"__result__":"ok"}`}, nil
	}
	return &sandbox.ExecResult{ExitCode: 0}, nil
}

func (f *fakeBackend) WriteFile(context.Context, string, string, []byte) error { return nil }

func (f *fakeBackend) Destroy(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.destroyed = append(f.destroyed, id)
	return nil
}

func (f *fakeBackend) List(context.Context) ([]*sandbox.Instance, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*sandbox.Instance(nil), f.instances...), nil
}

func (f *fakeBackend) createdIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.created...)
}

func (f *fakeBackend) destroyedIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.destroyed...)
}

func commandHasWrapper(command []string) bool {
	for _, arg := range command {
		if strings.Contains(arg, "wrapper.") {
			return true
		}
	}
	return false
}

func testSpec(tenantID, functionID string) EnvSpec {
	return EnvSpec{
		Runtime:     isolation.RuntimeNodeJS20,
		MemoryMB:    512,
		VCPUs:       1,
		NetworkMode: sandbox.NetworkDeny,
		TenantID:    tenantID,
		FunctionID:  functionID,
	}
}

func testRequest(tenantID, functionID, code string) isolation.ExecutionRequest {
	return isolation.ExecutionRequest{
		RequestID:  "request-1",
		TenantID:   tenantID,
		FunctionID: functionID,
		Runtime:    isolation.RuntimeNodeJS20,
		Code:       code,
		TimeoutMS:  5000,
		MemoryMB:   512,
		VCPUs:      1,
	}
}

func invoke(t *testing.T, manager *Manager, spec EnvSpec, request isolation.ExecutionRequest) bool {
	t.Helper()
	result, cold, err := manager.Invoke(context.Background(), ComputeEnvKey(request), spec, request)
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if result == nil || !result.Success {
		t.Fatalf("invoke result: %+v", result)
	}
	return cold
}

func TestManagerReusesEnvironmentAndReplacesItWhenCodeChanges(t *testing.T) {
	backend := newFakeBackend()
	manager := New(backend, Options{Image: "test-image", IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	spec := testSpec("tenant-a", "function-a")
	request := testRequest(spec.TenantID, spec.FunctionID, "export default () => 1")

	if !invoke(t, manager, spec, request) {
		t.Fatal("first invocation must be cold")
	}
	if invoke(t, manager, spec, request) {
		t.Fatal("second invocation must reuse the environment")
	}
	request.Code = "export default () => 2"
	if !invoke(t, manager, spec, request) {
		t.Fatal("changed code must create a new environment")
	}
	if got := len(backend.createdIDs()); got != 2 {
		t.Fatalf("created environments = %d, want 2", got)
	}
}

func TestManagerSeparatesTenantsWithSameFunctionAndCode(t *testing.T) {
	backend := newFakeBackend()
	manager := New(backend, Options{Image: "test-image", IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	requestA := testRequest("tenant-a", "same-function", "export default () => 1")
	requestB := testRequest("tenant-b", "same-function", requestA.Code)

	invoke(t, manager, testSpec(requestA.TenantID, requestA.FunctionID), requestA)
	invoke(t, manager, testSpec(requestB.TenantID, requestB.FunctionID), requestB)
	if got := len(backend.createdIDs()); got != 2 {
		t.Fatalf("created environments = %d, want 2", got)
	}
}

func TestManagerRefusesEmptyTenant(t *testing.T) {
	backend := newFakeBackend()
	manager := New(backend, Options{IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	request := testRequest("", "function-a", "export default () => 1")
	_, _, err := manager.Invoke(context.Background(), ComputeEnvKey(request), testSpec("", request.FunctionID), request)
	if err == nil || !strings.Contains(err.Error(), "tenant id") {
		t.Fatalf("error = %v, want missing tenant error", err)
	}
	if len(backend.createdIDs()) != 0 {
		t.Fatal("empty tenant must not create an environment")
	}
}

func TestManagerEnforcesTotalAndPerTenantCapacity(t *testing.T) {
	t.Run("total", func(t *testing.T) {
		backend := newFakeBackend()
		manager := New(backend, Options{MaxEnvs: 1, IdleLifetime: time.Minute})
		t.Cleanup(manager.Stop)
		requestA := testRequest("tenant-a", "function-a", "a")
		invoke(t, manager, testSpec(requestA.TenantID, requestA.FunctionID), requestA)
		requestB := testRequest("tenant-b", "function-b", "b")
		_, _, err := manager.Invoke(context.Background(), ComputeEnvKey(requestB), testSpec(requestB.TenantID, requestB.FunctionID), requestB)
		var capacityErr *CapacityError
		if !errors.As(err, &capacityErr) || capacityErr.Kind != "total" {
			t.Fatalf("error = %v, want total CapacityError", err)
		}
	})

	t.Run("per tenant", func(t *testing.T) {
		backend := newFakeBackend()
		manager := New(backend, Options{MaxEnvs: 3, MaxEnvsPerTenant: 1, IdleLifetime: time.Minute})
		t.Cleanup(manager.Stop)
		requestA := testRequest("tenant-a", "function-a", "a")
		invoke(t, manager, testSpec(requestA.TenantID, requestA.FunctionID), requestA)
		requestB := testRequest("tenant-a", "function-b", "b")
		_, _, err := manager.Invoke(context.Background(), ComputeEnvKey(requestB), testSpec(requestB.TenantID, requestB.FunctionID), requestB)
		var capacityErr *CapacityError
		if !errors.As(err, &capacityErr) || capacityErr.Kind != "tenant" {
			t.Fatalf("error = %v, want tenant CapacityError", err)
		}
		requestC := testRequest("tenant-b", "function-c", "c")
		invoke(t, manager, testSpec(requestC.TenantID, requestC.FunctionID), requestC)
	})
}

func TestCapacityDoesNotEvictBusyEnvironment(t *testing.T) {
	backend := newFakeBackend()
	backend.dispatchStarted = make(chan struct{})
	backend.dispatchRelease = make(chan struct{})
	manager := New(backend, Options{MaxEnvs: 1, IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	requestA := testRequest("tenant-a", "function-a", "a")
	done := make(chan error, 1)
	go func() {
		_, _, err := manager.Invoke(context.Background(), ComputeEnvKey(requestA), testSpec(requestA.TenantID, requestA.FunctionID), requestA)
		done <- err
	}()
	<-backend.dispatchStarted

	requestB := testRequest("tenant-b", "function-b", "b")
	_, _, err := manager.Invoke(context.Background(), ComputeEnvKey(requestB), testSpec(requestB.TenantID, requestB.FunctionID), requestB)
	if !IsCapacityError(err) {
		t.Fatalf("error = %v, want capacity error", err)
	}
	if got := backend.destroyedIDs(); len(got) != 0 {
		t.Fatalf("busy environment was destroyed: %v", got)
	}
	close(backend.dispatchRelease)
	if err := <-done; err != nil {
		t.Fatalf("busy invocation: %v", err)
	}
}

func TestMaxAgeReplacesEnvironmentOnlyAfterItIsIdle(t *testing.T) {
	backend := newFakeBackend()
	manager := New(backend, Options{MaxAge: 10 * time.Millisecond, IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	request := testRequest("tenant-a", "function-a", "a")
	spec := testSpec(request.TenantID, request.FunctionID)
	invoke(t, manager, spec, request)
	first := backend.createdIDs()[0]
	time.Sleep(20 * time.Millisecond)
	invoke(t, manager, spec, request)
	if got := len(backend.createdIDs()); got != 2 {
		t.Fatalf("created environments = %d, want 2", got)
	}
	destroyed := backend.destroyedIDs()
	if len(destroyed) != 1 || destroyed[0] != first {
		t.Fatalf("destroyed = %v, want [%s]", destroyed, first)
	}
}

func TestSweepProtectsYoungAndKnownEnvironments(t *testing.T) {
	now := time.Now()
	backend := newFakeBackend()
	backend.instances = []*sandbox.Instance{
		{ID: "fn-young-1", CreatedAt: now.Add(-5 * time.Minute)},
		{ID: "fn-old-1", CreatedAt: now.Add(-31 * time.Minute)},
		{ID: "fn-unknown-age"},
		{ID: "sbx-old", CreatedAt: now.Add(-time.Hour)},
	}
	manager := New(backend, Options{IDPrefix: "fn-", IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	if err := manager.Sweep(context.Background(), 30*time.Minute); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if got := backend.destroyedIDs(); len(got) != 1 || got[0] != "fn-old-1" {
		t.Fatalf("destroyed = %v, want only old unknown function environment", got)
	}
}

func TestMissingInterpreterNamesRuntimeAndImage(t *testing.T) {
	backend := newFakeBackend()
	backend.missingInterpreter = "node"
	manager := New(backend, Options{Image: "example/runtime:latest", CheckRuntime: true, IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	request := testRequest("tenant-a", "function-a", "a")
	_, _, err := manager.Invoke(context.Background(), ComputeEnvKey(request), testSpec(request.TenantID, request.FunctionID), request)
	if err == nil || !strings.Contains(err.Error(), "nodejs20") || !strings.Contains(err.Error(), "example/runtime:latest") {
		t.Fatalf("error = %v, want runtime and image", err)
	}
	if got := len(backend.destroyedIDs()); got != 1 {
		t.Fatalf("destroyed environments = %d, want 1", got)
	}
}

func TestComputeEnvKeyIsDeterministicAndIdentitySensitive(t *testing.T) {
	request := testRequest("tenant-a", "function-a", "a")
	if got, want := ComputeEnvKey(request), ComputeEnvKey(request); got != want || len(got) != 64 {
		t.Fatalf("key = %q, want deterministic sha256", got)
	}
	changed := request
	changed.TenantID = "tenant-b"
	if ComputeEnvKey(request) == ComputeEnvKey(changed) {
		t.Fatal("tenant must affect environment key")
	}
	changed = request
	changed.Code = "b"
	if ComputeEnvKey(request) == ComputeEnvKey(changed) {
		t.Fatal("code must affect environment key")
	}
}
