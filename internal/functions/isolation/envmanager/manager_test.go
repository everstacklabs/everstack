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
	timeoutAvailable   bool
	dispatchTimedOut   bool
	dispatchExitCode   int
	execCalls          []sandbox.ExecRequest
	dispatchStarted    chan struct{}
	dispatchRelease    chan struct{}
	dispatchOnce       sync.Once
	createStarted      chan struct{}
	createRelease      chan struct{}
	createOnce         sync.Once
	destroyDelay       time.Duration
	destroyFailures    int
	destroyAttempts    map[string]int
}

func newFakeBackend() *fakeBackend {
	return &fakeBackend{dead: make(map[string]bool), timeoutAvailable: true, destroyAttempts: make(map[string]int)}
}

func (f *fakeBackend) Create(_ context.Context, id string, cfg sandbox.InstanceConfig) (*sandbox.Instance, error) {
	f.mu.Lock()
	f.created = append(f.created, id)
	f.createdConfigs = append(f.createdConfigs, cfg)
	started := f.createStarted
	release := f.createRelease
	f.mu.Unlock()
	if started != nil {
		f.createOnce.Do(func() { close(started) })
	}
	if release != nil {
		<-release
	}
	return &sandbox.Instance{ID: id, Config: cfg, CreatedAt: time.Now()}, nil
}

func (f *fakeBackend) Exec(ctx context.Context, id string, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	f.mu.Lock()
	f.execCalls = append(f.execCalls, req)
	dead := f.dead[id]
	missing := f.missingInterpreter
	timeoutAvailable := f.timeoutAvailable
	dispatchTimedOut := f.dispatchTimedOut
	dispatchExitCode := f.dispatchExitCode
	started := f.dispatchStarted
	release := f.dispatchRelease
	f.mu.Unlock()
	if dead {
		return nil, fmt.Errorf("environment %s is dead", id)
	}
	if len(req.Command) >= 2 && req.Command[1] == "--version" && req.Command[0] == missing {
		return &sandbox.ExecResult{ExitCode: 127, Stderr: missing + ": not found"}, nil
	}
	if strings.Contains(strings.Join(req.Command, " "), "command -v timeout") {
		if timeoutAvailable {
			return &sandbox.ExecResult{ExitCode: 0}, nil
		}
		return &sandbox.ExecResult{ExitCode: 127}, nil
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
		return &sandbox.ExecResult{
			ExitCode: dispatchExitCode,
			Stdout:   `{"__result__":"ok"}`,
			TimedOut: dispatchTimedOut,
		}, nil
	}
	return &sandbox.ExecResult{ExitCode: 0}, nil
}

func (f *fakeBackend) WriteFile(context.Context, string, string, []byte) error { return nil }

func (f *fakeBackend) Destroy(_ context.Context, id string) error {
	if f.destroyDelay > 0 {
		time.Sleep(f.destroyDelay)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.destroyAttempts[id]++
	if f.destroyFailures > 0 {
		f.destroyFailures--
		return fmt.Errorf("temporary destroy failure for %s", id)
	}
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

func (f *fakeBackend) destroyAttemptCount(id string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.destroyAttempts[id]
}

func waitForDestroyAttempts(t *testing.T, backend *fakeBackend, id string, count int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for backend.destroyAttemptCount(id) < count {
		if time.Now().After(deadline) {
			t.Fatalf("destroy attempts for %s = %d, want at least %d", id, backend.destroyAttemptCount(id), count)
		}
		time.Sleep(time.Millisecond)
	}
}

func waitForDestroyed(t *testing.T, backend *fakeBackend, count int) []string {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for {
		if destroyed := backend.destroyedIDs(); len(destroyed) >= count {
			return destroyed
		}
		if time.Now().After(deadline) {
			return backend.destroyedIDs()
		}
		time.Sleep(time.Millisecond)
	}
}

func (f *fakeBackend) commands() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	commands := make([][]string, 0, len(f.execCalls))
	for _, call := range f.execCalls {
		commands = append(commands, append([]string(nil), call.Command...))
	}
	return commands
}

func (f *fakeBackend) markDead(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dead[id] = true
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
	if got := waitForDestroyed(t, backend, 1); len(got) != 1 {
		t.Fatalf("stale environment was not retired: %v", got)
	}
	backend.mu.Lock()
	createdConfig := backend.createdConfigs[0]
	backend.mu.Unlock()
	if createdConfig.SessionID != "" || createdConfig.Name != "" {
		t.Fatalf("function environment identity = session %q name %q, want internal labels only", createdConfig.SessionID, createdConfig.Name)
	}
}

func TestRetireFunctionDestroysOnlyMatchingTenantAndFunction(t *testing.T) {
	backend := newFakeBackend()
	manager := New(backend, Options{IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	for _, identity := range [][2]string{{"tenant-a", "function-a"}, {"tenant-a", "function-b"}, {"tenant-b", "function-a"}} {
		request := testRequest(identity[0], identity[1], "code")
		invoke(t, manager, testSpec(identity[0], identity[1]), request)
	}
	manager.RetireFunction("tenant-a", "function-a")
	if got := waitForDestroyed(t, backend, 1); len(got) != 1 {
		t.Fatalf("destroyed = %v, want one scoped environment", got)
	}
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if len(manager.envs) != 2 {
		t.Fatalf("remaining environments = %d, want 2", len(manager.envs))
	}
}

func TestDestroyAllRunsInParallel(t *testing.T) {
	backend := newFakeBackend()
	backend.destroyDelay = 250 * time.Millisecond
	manager := New(backend, Options{IdleLifetime: time.Minute})
	manager.Stop()
	for index := 0; index < 4; index++ {
		env := &environment{key: fmt.Sprintf("key-%d", index), sandboxID: fmt.Sprintf("fn-%d", index)}
		manager.envs[env.key] = env
	}
	started := time.Now()
	if err := manager.DestroyAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed >= 600*time.Millisecond {
		t.Fatalf("parallel destruction took %v", elapsed)
	}
	if got := len(backend.destroyedIDs()); got != 4 {
		t.Fatalf("destroyed = %d, want 4", got)
	}
}

func TestManagerUsesGuestTimeoutAndCleansScratch(t *testing.T) {
	backend := newFakeBackend()
	manager := New(backend, Options{IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	request := testRequest("tenant-a", "function-a", "a")
	request.TimeoutMS = 1501
	invoke(t, manager, testSpec(request.TenantID, request.FunctionID), request)

	var runtimeCommand, cleanupCommand []string
	for _, command := range backend.commands() {
		joined := strings.Join(command, " ")
		if strings.Contains(joined, "wrapper.") {
			runtimeCommand = command
		}
		if len(command) >= 3 && command[0] == "rm" && command[1] == "-rf" {
			cleanupCommand = command
		}
	}
	if got := strings.Join(runtimeCommand[:4], " "); got != "timeout -k 2 2" {
		t.Fatalf("runtime prefix = %q, want guest timeout", got)
	}
	if len(cleanupCommand) != 3 || !strings.HasPrefix(cleanupCommand[2], "/tmp/function/") {
		t.Fatalf("cleanup command = %v, want invocation scratch removal", cleanupCommand)
	}
}

func TestManagerSkipsGuestTimeoutWhenUnavailable(t *testing.T) {
	backend := newFakeBackend()
	backend.timeoutAvailable = false
	manager := New(backend, Options{IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	request := testRequest("tenant-a", "function-a", "a")
	invoke(t, manager, testSpec(request.TenantID, request.FunctionID), request)

	for _, command := range backend.commands() {
		if commandHasWrapper(command) && len(command) > 0 && command[0] == "timeout" {
			t.Fatalf("runtime command = %v, want unwrapped command", command)
		}
	}
}

func TestManagerProbesGuestTimeoutOncePerEnvironment(t *testing.T) {
	backend := newFakeBackend()
	manager := New(backend, Options{IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	request := testRequest("tenant-a", "function-a", "a")
	spec := testSpec(request.TenantID, request.FunctionID)
	invoke(t, manager, spec, request)
	invoke(t, manager, spec, request)

	probes := 0
	for _, command := range backend.commands() {
		if strings.Contains(strings.Join(command, " "), "command -v timeout") {
			probes++
		}
	}
	if probes != 1 {
		t.Fatalf("guest timeout probes = %d, want 1", probes)
	}
}

func TestManagerCleansScratchAfterRuntimeFailure(t *testing.T) {
	backend := newFakeBackend()
	backend.dispatchExitCode = 1
	manager := New(backend, Options{IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	request := testRequest("tenant-a", "function-a", "a")
	result, _, err := manager.Invoke(context.Background(), ComputeEnvKey(request), testSpec(request.TenantID, request.FunctionID), request)
	if err != nil || result == nil || result.Success {
		t.Fatalf("invoke = result %+v err %v, want runtime failure", result, err)
	}
	for _, command := range backend.commands() {
		if len(command) == 3 && command[0] == "rm" && command[1] == "-rf" {
			return
		}
	}
	t.Fatal("runtime failure did not remove invocation scratch directory")
}

func TestTimeoutRetiresEnvironment(t *testing.T) {
	backend := newFakeBackend()
	backend.dispatchTimedOut = true
	manager := New(backend, Options{IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	request := testRequest("tenant-a", "function-a", "a")
	spec := testSpec(request.TenantID, request.FunctionID)

	result, cold, err := manager.Invoke(context.Background(), ComputeEnvKey(request), spec, request)
	if err != nil || !cold || result == nil || result.ErrorType != isolation.ErrorTypeTimeout {
		t.Fatalf("first invoke = result %+v cold %v err %v", result, cold, err)
	}
	first := backend.createdIDs()[0]
	if got := waitForDestroyed(t, backend, 1); len(got) != 1 || got[0] != first {
		t.Fatalf("destroyed after timeout = %v, want [%s]", got, first)
	}

	backend.mu.Lock()
	backend.dispatchTimedOut = false
	backend.mu.Unlock()
	if !invoke(t, manager, spec, request) {
		t.Fatal("invocation after timeout must use a fresh environment")
	}
}

func TestTimeoutReturnsBeforeSlowEnvironmentDestruction(t *testing.T) {
	backend := newFakeBackend()
	backend.dispatchTimedOut = true
	backend.destroyDelay = 300 * time.Millisecond
	manager := New(backend, Options{IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	request := testRequest("tenant-a", "function-a", "a")
	started := time.Now()
	result, _, err := manager.Invoke(context.Background(), ComputeEnvKey(request), testSpec(request.TenantID, request.FunctionID), request)
	if err != nil || result == nil || result.ErrorType != isolation.ErrorTypeTimeout {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
	if elapsed := time.Since(started); elapsed >= 150*time.Millisecond {
		t.Fatalf("timeout response waited for teardown: %v", elapsed)
	}
	if got := waitForDestroyed(t, backend, 1); len(got) != 1 {
		t.Fatalf("timed out environment was not destroyed: %v", got)
	}
}

func TestContextDeadlineRetiresEnvironment(t *testing.T) {
	backend := newFakeBackend()
	backend.dispatchStarted = make(chan struct{})
	backend.dispatchRelease = make(chan struct{})
	manager := New(backend, Options{IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	request := testRequest("tenant-a", "function-a", "a")
	spec := testSpec(request.TenantID, request.FunctionID)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()

	result, cold, err := manager.Invoke(ctx, ComputeEnvKey(request), spec, request)
	if err != nil || !cold || result == nil || result.Success {
		t.Fatalf("invoke = result %+v cold %v err %v", result, cold, err)
	}
	first := backend.createdIDs()[0]
	if got := waitForDestroyed(t, backend, 1); len(got) != 1 || got[0] != first {
		t.Fatalf("destroyed after context deadline = %v, want [%s]", got, first)
	}
}

func TestManagerRecreatesUnhealthyEnvironment(t *testing.T) {
	backend := newFakeBackend()
	manager := New(backend, Options{Image: "test-image", IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	spec := testSpec("tenant-a", "function-a")
	request := testRequest(spec.TenantID, spec.FunctionID, "export default () => 1")

	if !invoke(t, manager, spec, request) {
		t.Fatal("first invocation must be cold")
	}
	first := backend.createdIDs()[0]
	backend.markDead(first)
	if !invoke(t, manager, spec, request) {
		t.Fatal("recreated environment must be a cold start")
	}
	if got := len(backend.createdIDs()); got != 2 {
		t.Fatalf("created environments = %d, want 2", got)
	}
	if got := backend.destroyedIDs(); len(got) != 1 || got[0] != first {
		t.Fatalf("destroyed environments = %v, want [%s]", got, first)
	}
}

func TestManagerConcurrentSameKeyCreatesOneEnvironment(t *testing.T) {
	backend := newFakeBackend()
	manager := New(backend, Options{Image: "test-image", IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	spec := testSpec("tenant-a", "function-a")
	request := testRequest(spec.TenantID, spec.FunctionID, "export default () => 1")

	const calls = 20
	errs := make(chan error, calls)
	var wg sync.WaitGroup
	for range calls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, _, err := manager.Invoke(context.Background(), ComputeEnvKey(request), spec, request)
			if err == nil && (result == nil || !result.Success) {
				err = fmt.Errorf("unsuccessful result: %+v", result)
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent invoke: %v", err)
		}
	}
	if got := len(backend.createdIDs()); got != 1 {
		t.Fatalf("created environments = %d, want 1", got)
	}
}

func TestManagerReapsIdleEnvironment(t *testing.T) {
	backend := newFakeBackend()
	manager := New(backend, Options{Image: "test-image", IdleLifetime: 10 * time.Millisecond})
	t.Cleanup(manager.Stop)
	spec := testSpec("tenant-a", "function-a")
	request := testRequest(spec.TenantID, spec.FunctionID, "export default () => 1")

	invoke(t, manager, spec, request)
	first := backend.createdIDs()[0]
	time.Sleep(20 * time.Millisecond)
	manager.reapIdle()
	if got := waitForDestroyed(t, backend, 1); len(got) != 1 || got[0] != first {
		t.Fatalf("destroyed environments = %v, want [%s]", got, first)
	}
	manager.mu.Lock()
	remaining := len(manager.envs)
	manager.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("registered environments = %d, want 0", remaining)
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
	destroyed := waitForDestroyed(t, backend, 1)
	if len(destroyed) != 1 || destroyed[0] != first {
		t.Fatalf("destroyed = %v, want [%s]", destroyed, first)
	}
}

func TestMaxAgeRetiresBusyEnvironmentForNewInvocations(t *testing.T) {
	backend := newFakeBackend()
	backend.dispatchStarted = make(chan struct{})
	backend.dispatchRelease = make(chan struct{})
	manager := New(backend, Options{MaxAge: time.Hour, IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	request := testRequest("tenant-a", "function-a", "a")
	spec := testSpec(request.TenantID, request.FunctionID)
	key := ComputeEnvKey(request)

	results := make(chan error, 2)
	go func() {
		_, _, err := manager.Invoke(context.Background(), key, spec, request)
		results <- err
	}()
	<-backend.dispatchStarted
	manager.mu.Lock()
	for _, env := range manager.envs {
		env.createdAtNano.Store(time.Now().Add(-2 * time.Hour).UnixNano())
	}
	manager.mu.Unlock()
	go func() {
		_, _, err := manager.Invoke(context.Background(), key, spec, request)
		results <- err
	}()

	deadline := time.Now().Add(time.Second)
	for {
		manager.mu.Lock()
		active := int32(0)
		for _, env := range manager.envs {
			active += env.active.Load()
		}
		for env := range manager.retired {
			active += env.active.Load()
		}
		manager.mu.Unlock()
		if active == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("second invocation did not become active")
		}
		time.Sleep(time.Millisecond)
	}
	if got := len(backend.createdIDs()); got != 2 {
		t.Fatalf("created environments while old environment is busy = %d, want 2", got)
	}
	if got := backend.destroyedIDs(); len(got) != 0 {
		t.Fatalf("destroyed busy environments = %v, want none", got)
	}

	close(backend.dispatchRelease)
	for range 2 {
		if err := <-results; err != nil {
			t.Fatalf("invoke: %v", err)
		}
	}
	if got := len(waitForDestroyed(t, backend, 1)); got != 1 {
		t.Fatalf("destroyed retired environments after becoming idle = %d, want 1", got)
	}
	backend.dispatchStarted = nil
	backend.dispatchRelease = nil
	if invoke(t, manager, spec, request) {
		t.Fatal("invocation must reuse the fresh replacement environment")
	}
}

func TestRetiredEnvironmentCountsTowardCapacityUntilDestroyed(t *testing.T) {
	backend := newFakeBackend()
	backend.dispatchStarted = make(chan struct{})
	backend.dispatchRelease = make(chan struct{})
	manager := New(backend, Options{MaxAge: time.Hour, MaxEnvs: 1, IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	request := testRequest("tenant-a", "function-a", "a")
	spec := testSpec(request.TenantID, request.FunctionID)
	done := make(chan error, 1)
	go func() {
		_, _, err := manager.Invoke(context.Background(), ComputeEnvKey(request), spec, request)
		done <- err
	}()
	<-backend.dispatchStarted
	manager.mu.Lock()
	for _, env := range manager.envs {
		env.createdAtNano.Store(time.Now().Add(-2 * time.Hour).UnixNano())
	}
	manager.mu.Unlock()

	_, _, err := manager.Invoke(context.Background(), ComputeEnvKey(request), spec, request)
	if !IsCapacityError(err) {
		t.Fatalf("error = %v, want retired environment capacity error", err)
	}
	close(backend.dispatchRelease)
	if err := <-done; err != nil {
		t.Fatalf("busy invocation: %v", err)
	}
}

func TestDestroyRetriesKeepRetiredEnvironmentCounted(t *testing.T) {
	backend := newFakeBackend()
	manager := New(backend, Options{MaxEnvs: 1, IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	requestA := testRequest("tenant-a", "function-a", "a")
	invoke(t, manager, testSpec(requestA.TenantID, requestA.FunctionID), requestA)
	first := backend.createdIDs()[0]
	backend.mu.Lock()
	backend.destroyFailures = 2
	backend.mu.Unlock()
	manager.RetireFunction(requestA.TenantID, requestA.FunctionID)
	waitForDestroyAttempts(t, backend, first, 1)

	requestB := testRequest("tenant-b", "function-b", "b")
	if _, _, err := manager.Invoke(context.Background(), ComputeEnvKey(requestB), testSpec(requestB.TenantID, requestB.FunctionID), requestB); !IsCapacityError(err) {
		t.Fatalf("error while retired destroy was pending = %v, want capacity error", err)
	}
	if got := waitForDestroyed(t, backend, 1); len(got) != 1 || got[0] != first {
		t.Fatalf("destroyed = %v, want retried environment %s", got, first)
	}
	if got := backend.destroyAttemptCount(first); got != 3 {
		t.Fatalf("destroy attempts = %d, want 3", got)
	}
	if !invoke(t, manager, testSpec(requestB.TenantID, requestB.FunctionID), requestB) {
		t.Fatal("new environment was not admitted after destroy succeeded")
	}
}

func TestDestroyLeavesEnvironmentTrackedAfterBoundedFailures(t *testing.T) {
	backend := newFakeBackend()
	manager := New(backend, Options{MaxEnvs: 1, IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	requestA := testRequest("tenant-a", "function-a", "a")
	invoke(t, manager, testSpec(requestA.TenantID, requestA.FunctionID), requestA)
	first := backend.createdIDs()[0]
	backend.mu.Lock()
	backend.destroyFailures = 10
	backend.mu.Unlock()
	manager.RetireFunction(requestA.TenantID, requestA.FunctionID)
	waitForDestroyAttempts(t, backend, first, destroyAttempts)
	time.Sleep(2 * destroyRetryDelay)

	manager.mu.Lock()
	tracked := len(manager.retired)
	manager.mu.Unlock()
	if tracked != 1 || len(backend.destroyedIDs()) != 0 {
		t.Fatalf("tracked retired environments = %d, destroyed = %v", tracked, backend.destroyedIDs())
	}
	requestB := testRequest("tenant-b", "function-b", "b")
	if _, _, err := manager.Invoke(context.Background(), ComputeEnvKey(requestB), testSpec(requestB.TenantID, requestB.FunctionID), requestB); !IsCapacityError(err) {
		t.Fatalf("error after bounded destroy failures = %v, want capacity error", err)
	}
}

func TestRetireDisabledFunctionBlocksFreshEnvironmentAdmission(t *testing.T) {
	backend := newFakeBackend()
	manager := New(backend, Options{IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	request := testRequest("tenant-a", "function-a", "a")
	spec := testSpec(request.TenantID, request.FunctionID)
	invoke(t, manager, spec, request)
	manager.RetireDisabledFunction(request.TenantID, request.FunctionID)
	if _, _, err := manager.Invoke(context.Background(), ComputeEnvKey(request), spec, request); !errors.Is(err, ErrFunctionRetired) {
		t.Fatalf("error = %v, want ErrFunctionRetired", err)
	}
	if got := len(backend.createdIDs()); got != 1 {
		t.Fatalf("created environments = %d, want no post-retirement creation", got)
	}
}

func TestRetireDisabledFunctionStopsCreationAlreadyInProgress(t *testing.T) {
	backend := newFakeBackend()
	backend.createStarted = make(chan struct{})
	backend.createRelease = make(chan struct{})
	manager := New(backend, Options{IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	request := testRequest("tenant-a", "function-a", "a")
	spec := testSpec(request.TenantID, request.FunctionID)

	result := make(chan error, 1)
	go func() {
		_, _, err := manager.Invoke(context.Background(), ComputeEnvKey(request), spec, request)
		result <- err
	}()
	<-backend.createStarted
	manager.RetireDisabledFunction(request.TenantID, request.FunctionID)
	close(backend.createRelease)

	if err := <-result; !errors.Is(err, ErrFunctionRetired) {
		t.Fatalf("error = %v, want ErrFunctionRetired", err)
	}
	if got := waitForDestroyed(t, backend, 1); len(got) != 1 {
		t.Fatalf("destroyed environments = %v, want retired in-progress environment", got)
	}
	for _, command := range backend.commands() {
		if commandHasWrapper(command) {
			t.Fatalf("retired function was dispatched: %v", command)
		}
	}
}

func TestReaperRemovesExpiredFunctionAdmissionBlocks(t *testing.T) {
	manager := New(newFakeBackend(), Options{IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	key := functionRetirementKey("tenant-a", "function-a")
	manager.mu.Lock()
	manager.blocked[key] = time.Now().Add(-time.Second)
	manager.mu.Unlock()

	manager.reapIdle()

	manager.mu.Lock()
	_, blocked := manager.blocked[key]
	manager.mu.Unlock()
	if blocked {
		t.Fatal("expired function admission block was not removed")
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

func TestZeroAgeSweepPreservesImmediateAgentCleanup(t *testing.T) {
	backend := newFakeBackend()
	backend.instances = []*sandbox.Instance{
		{ID: "fn-first"},
		{ID: "fn-second"},
		{ID: "sbx-keep"},
	}
	manager := New(backend, Options{IDPrefix: "fn-", IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	if err := manager.Sweep(context.Background(), 0); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if got := backend.destroyedIDs(); len(got) != 2 || got[0] != "fn-first" || got[1] != "fn-second" {
		t.Fatalf("destroyed = %v, want immediate cleanup of function environments", got)
	}
}

func TestStopAndWaitJoinsReaper(t *testing.T) {
	manager := New(newFakeBackend(), Options{IdleLifetime: time.Minute})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := manager.StopAndWait(ctx); err != nil {
		t.Fatalf("stop and wait: %v", err)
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

// A call cancelled mid-run (the caller went away, or the gateway is shutting
// down) may leave its process running, so its environment is retired like a
// timed-out one, and the result says cancelled rather than timeout.
func TestContextCancellationRetiresEnvironmentAndReportsCancelled(t *testing.T) {
	backend := newFakeBackend()
	backend.dispatchStarted = make(chan struct{})
	backend.dispatchRelease = make(chan struct{})
	manager := New(backend, Options{IdleLifetime: time.Minute})
	t.Cleanup(manager.Stop)
	request := testRequest("tenant-a", "function-a", "a")
	spec := testSpec(request.TenantID, request.FunctionID)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-backend.dispatchStarted
		cancel()
	}()

	result, _, err := manager.Invoke(ctx, ComputeEnvKey(request), spec, request)
	if err != nil || result == nil || result.Success || result.ErrorType != isolation.ErrorTypeCancelled {
		t.Fatalf("invoke = result %+v err %v, want a cancelled result", result, err)
	}
	first := backend.createdIDs()[0]
	if got := waitForDestroyed(t, backend, 1); len(got) != 1 || got[0] != first {
		t.Fatalf("destroyed after cancellation = %v, want [%s]", got, first)
	}
}
