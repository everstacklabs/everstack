package sandboxenv

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/functions/isolation"
	"github.com/everstacklabs/everstack/internal/functions/isolation/envmanager"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

type fakeSandboxBackend struct {
	mu                 sync.Mutex
	created            []string
	createdConfigs     []sandbox.InstanceConfig
	destroyed          []string
	listed             []*sandbox.Instance
	missingInterpreter string
	execStarted        chan struct{}
	execRelease        chan struct{}
	execOnce           sync.Once
	runtimeCalls       []sandbox.ExecRequest
	destroyContextErrs []error
	createErr          error
}

func (f *fakeSandboxBackend) Name() string { return "fake" }

func (f *fakeSandboxBackend) Create(_ context.Context, id string, cfg sandbox.InstanceConfig) (*sandbox.Instance, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.createErr != nil {
		return nil, f.createErr
	}
	f.created = append(f.created, id)
	f.createdConfigs = append(f.createdConfigs, cfg)
	return &sandbox.Instance{ID: id, Config: cfg, CreatedAt: time.Now()}, nil
}

func TestWhitelistWithoutEgressReturnsSafeSetupError(t *testing.T) {
	fake := &fakeSandboxBackend{createErr: sandbox.ErrAllowlistedNetworkUnavailable}
	backend, err := New(fake, "docker", DefaultConfig())
	if err != nil {
		t.Fatalf("new backend: %v", err)
	}
	t.Cleanup(func() { _ = backend.Stop(context.Background()) })
	req := functionRequest()
	req.NetworkMode = isolation.NetworkWhitelist
	result, err := backend.Execute(context.Background(), req)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if result == nil || result.Success || result.ErrorType != isolation.ErrorTypeSetup {
		t.Fatalf("result = %+v", result)
	}
	want := "Allowlisted network access is not available on this gateway: no egress controller is configured."
	if result.Error != want {
		t.Fatalf("error = %q, want %q", result.Error, want)
	}
}

func TestFunctionNetworkSetupErrorReturnsSafeMessage(t *testing.T) {
	fake := &fakeSandboxBackend{createErr: &sandbox.FunctionEnvironmentSetupError{
		Message: "Hostname allowlists are not supported on this gateway. Use IP ranges.",
		Cause:   errors.New("policy controller socket /run/private.sock"),
	}}
	backend, err := New(fake, "kubernetes", Config{})
	if err != nil {
		t.Fatal(err)
	}
	result, executeErr := backend.Execute(context.Background(), isolation.ExecutionRequest{
		TenantID: "tenant-a", FunctionID: "function-a", Runtime: isolation.RuntimeNodeJS20,
		NetworkMode: isolation.NetworkWhitelist, AllowedHosts: []string{"example.com"},
	})
	if executeErr != nil {
		t.Fatalf("Execute() error = %v", executeErr)
	}
	if result == nil || result.ErrorType != isolation.ErrorTypeSetup || strings.Contains(result.Error, "/run/private.sock") {
		t.Fatalf("Execute() result = %+v", result)
	}
}

func (f *fakeSandboxBackend) Exec(_ context.Context, _ string, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	if len(req.Command) >= 2 && req.Command[1] == "--version" && req.Command[0] == f.missingInterpreter {
		return &sandbox.ExecResult{ExitCode: 127, Stderr: req.Command[0] + ": not found"}, nil
	}
	for _, arg := range req.Command {
		if strings.Contains(arg, "wrapper.") {
			f.mu.Lock()
			f.runtimeCalls = append(f.runtimeCalls, req)
			started := f.execStarted
			release := f.execRelease
			f.mu.Unlock()
			if started != nil {
				f.execOnce.Do(func() { close(started) })
			}
			if release != nil {
				<-release
			}
			return &sandbox.ExecResult{ExitCode: 0, Stdout: `{"__result__":"ok"}`}, nil
		}
	}
	return &sandbox.ExecResult{ExitCode: 0}, nil
}

func (f *fakeSandboxBackend) WriteFile(context.Context, string, string, []byte) error { return nil }
func (f *fakeSandboxBackend) ReadFile(context.Context, string, string) ([]byte, error) {
	return nil, nil
}
func (f *fakeSandboxBackend) ListFiles(context.Context, string, string) ([]sandbox.FileInfo, error) {
	return nil, nil
}
func (f *fakeSandboxBackend) Destroy(ctx context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.destroyed = append(f.destroyed, id)
	f.destroyContextErrs = append(f.destroyContextErrs, ctx.Err())
	return nil
}
func (f *fakeSandboxBackend) Status(context.Context, string) (*sandbox.Instance, error) {
	return nil, nil
}
func (f *fakeSandboxBackend) DescribePending(context.Context, string) string { return "" }
func (f *fakeSandboxBackend) Healthy(context.Context) error                  { return nil }
func (f *fakeSandboxBackend) Logs(context.Context, string, sandbox.LogsOptions) (io.ReadCloser, error) {
	return nil, nil
}
func (f *fakeSandboxBackend) Stats(context.Context, string) (*sandbox.ContainerStats, error) {
	return nil, nil
}
func (f *fakeSandboxBackend) Shell(context.Context, string, []string) (*sandbox.ShellSession, error) {
	return nil, nil
}
func (f *fakeSandboxBackend) List(context.Context) ([]*sandbox.Instance, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*sandbox.Instance(nil), f.listed...), nil
}

func (f *fakeSandboxBackend) snapshot() ([]string, []sandbox.InstanceConfig, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.created...), append([]sandbox.InstanceConfig(nil), f.createdConfigs...), append([]string(nil), f.destroyed...)
}

func (f *fakeSandboxBackend) runtimeSnapshot() []sandbox.ExecRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sandbox.ExecRequest(nil), f.runtimeCalls...)
}

func functionRequest() isolation.ExecutionRequest {
	return isolation.ExecutionRequest{
		RequestID:    "request-1",
		TenantID:     "tenant-a",
		FunctionID:   "function-a",
		Runtime:      isolation.RuntimeNodeJS20,
		Code:         "export default () => 'ok'",
		NetworkMode:  isolation.NetworkWhitelist,
		AllowedHosts: []string{"example.com"},
	}
}

func TestExecuteUsesSandboxEnvironmentAndClampsResources(t *testing.T) {
	fake := &fakeSandboxBackend{}
	cfg := DefaultConfig()
	cfg.Image = "sandbox-runtime:test"
	backend, err := New(fake, "kubernetes", cfg)
	if err != nil {
		t.Fatalf("new backend: %v", err)
	}
	t.Cleanup(func() { _ = backend.Stop(context.Background()) })
	req := functionRequest()
	req.MemoryMB = 9999
	req.VCPUs = 99

	result, err := backend.Execute(context.Background(), req)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if result == nil || !result.Success || result.Result != "ok" {
		t.Fatalf("result = %+v", result)
	}
	_, configs, _ := fake.snapshot()
	if len(configs) != 1 {
		t.Fatalf("created configs = %d, want 1", len(configs))
	}
	created := configs[0]
	if created.Image != cfg.Image || created.MemoryMB != maximumMemoryMB || created.CPULimit != maximumVCPUs {
		t.Fatalf("created config = %+v", created)
	}
	if created.NetworkMode != sandbox.NetworkWhitelist || len(created.AllowedHosts) != 1 || created.AllowedHosts[0] != "example.com" {
		t.Fatalf("network config = %+v", created)
	}

	if _, err := backend.Execute(context.Background(), req); err != nil {
		t.Fatalf("second execute: %v", err)
	}
	createdIDs, _, _ := fake.snapshot()
	if len(createdIDs) != 1 {
		t.Fatalf("created environments = %d, want reuse", len(createdIDs))
	}
	req.VCPUs = 100
	if _, err := backend.Execute(context.Background(), req); err != nil {
		t.Fatalf("execute with equivalently clamped vcpus: %v", err)
	}
	createdIDs, _, _ = fake.snapshot()
	if len(createdIDs) != 1 {
		t.Fatalf("created environments after equivalent vcpu clamp = %d, want reuse", len(createdIDs))
	}
}

func TestExecuteClampsTimeoutToHardMaximum(t *testing.T) {
	fake := &fakeSandboxBackend{}
	backend, err := New(fake, "docker", DefaultConfig())
	if err != nil {
		t.Fatalf("new backend: %v", err)
	}
	t.Cleanup(func() { _ = backend.Stop(context.Background()) })
	req := functionRequest()
	req.TimeoutMS = int((maximumExecutionTimeout + time.Hour) / time.Millisecond)
	if _, err := backend.Execute(context.Background(), req); err != nil {
		t.Fatalf("execute: %v", err)
	}
	calls := fake.runtimeSnapshot()
	if len(calls) != 1 {
		t.Fatalf("runtime calls = %d, want 1", len(calls))
	}
	if calls[0].Timeout != maximumExecutionTimeout {
		t.Fatalf("runtime timeout = %s, want %s", calls[0].Timeout, maximumExecutionTimeout)
	}
	if got := strings.Join(calls[0].Command[:4], " "); got != "timeout -k 2 900" {
		t.Fatalf("runtime prefix = %q, want timeout -k 2 900", got)
	}
}

func TestExecuteRefusesMissingIdentity(t *testing.T) {
	fake := &fakeSandboxBackend{}
	backend, err := New(fake, "docker", DefaultConfig())
	if err != nil {
		t.Fatalf("new backend: %v", err)
	}
	t.Cleanup(func() { _ = backend.Stop(context.Background()) })

	for name, mutate := range map[string]func(*isolation.ExecutionRequest){
		"tenant":   func(req *isolation.ExecutionRequest) { req.TenantID = "" },
		"function": func(req *isolation.ExecutionRequest) { req.FunctionID = "" },
	} {
		t.Run(name, func(t *testing.T) {
			req := functionRequest()
			mutate(&req)
			if _, err := backend.Execute(context.Background(), req); err == nil {
				t.Fatal("expected identity error")
			}
		})
	}
	created, _, _ := fake.snapshot()
	if len(created) != 0 {
		t.Fatalf("created environments = %v, want none", created)
	}
}

func TestStartSweepProtectsYoungReplicaAndDestroysOldLeftover(t *testing.T) {
	now := time.Now()
	fake := &fakeSandboxBackend{listed: []*sandbox.Instance{
		{ID: "fn-young", CreatedAt: now.Add(-5 * time.Minute)},
		{ID: "fn-old", CreatedAt: now.Add(-46 * time.Minute)},
		{ID: "fn-unknown-age"},
		{ID: "sbx-old", CreatedAt: now.Add(-time.Hour)},
	}}
	cfg := DefaultConfig()
	cfg.MaxAge = 20 * time.Minute
	backend, err := New(fake, "kubernetes", cfg)
	if err != nil {
		t.Fatalf("new backend: %v", err)
	}
	if err := backend.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { _ = backend.Stop(context.Background()) })
	_, _, destroyed := fake.snapshot()
	if len(destroyed) != 1 || destroyed[0] != "fn-old" {
		t.Fatalf("destroyed = %v, want [fn-old]", destroyed)
	}
}

func TestStopRefusesLateExecuteAndWaitsForInflight(t *testing.T) {
	fake := &fakeSandboxBackend{
		execStarted: make(chan struct{}),
		execRelease: make(chan struct{}),
	}
	backend, err := New(fake, "docker", DefaultConfig())
	if err != nil {
		t.Fatalf("new backend: %v", err)
	}

	executeDone := make(chan error, 1)
	go func() {
		_, err := backend.Execute(context.Background(), functionRequest())
		executeDone <- err
	}()
	<-fake.execStarted

	stopDone := make(chan error, 1)
	go func() { stopDone <- backend.Stop(context.Background()) }()
	deadline := time.Now().Add(time.Second)
	for {
		backend.startMu.Lock()
		stopping := backend.stopping
		backend.startMu.Unlock()
		if stopping {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("backend did not enter stopping state")
		}
		time.Sleep(time.Millisecond)
	}

	if _, err := backend.Execute(context.Background(), functionRequest()); err == nil || !strings.Contains(err.Error(), "stopping") {
		t.Fatalf("late execute error = %v, want stopping error", err)
	}
	select {
	case err := <-stopDone:
		t.Fatalf("stop returned before in-flight execution completed: %v", err)
	default:
	}
	close(fake.execRelease)
	if err := <-executeDone; err != nil {
		t.Fatalf("execute: %v", err)
	}
	if err := <-stopDone; err != nil {
		t.Fatalf("stop: %v", err)
	}
	created, _, destroyed := fake.snapshot()
	if len(created) != 1 || len(destroyed) != 1 || destroyed[0] != created[0] {
		t.Fatalf("created = %v destroyed = %v, want one managed environment", created, destroyed)
	}
}

func TestStopDestroysEnvironmentsWithFreshContextAfterDeadline(t *testing.T) {
	fake := &fakeSandboxBackend{}
	backend, err := New(fake, "docker", DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backend.Execute(context.Background(), functionRequest()); err != nil {
		t.Fatal(err)
	}
	expired, cancel := context.WithCancel(context.Background())
	cancel()
	_ = backend.Stop(expired)
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.destroyContextErrs) != 1 || fake.destroyContextErrs[0] != nil {
		t.Fatalf("destroy contexts = %v, want one fresh context", fake.destroyContextErrs)
	}
}

func TestMissingInterpreterReturnsRuntimeAndImage(t *testing.T) {
	fake := &fakeSandboxBackend{missingInterpreter: "node"}
	cfg := DefaultConfig()
	cfg.Image = "runtime-without-node:test"
	backend, err := New(fake, "docker", cfg)
	if err != nil {
		t.Fatalf("new backend: %v", err)
	}
	t.Cleanup(func() { _ = backend.Stop(context.Background()) })
	_, err = backend.Execute(context.Background(), functionRequest())
	if err == nil || !strings.Contains(err.Error(), "nodejs20") || !strings.Contains(err.Error(), cfg.Image) {
		t.Fatalf("error = %v, want runtime and image", err)
	}
	_, _, destroyed := fake.snapshot()
	if len(destroyed) != 1 {
		t.Fatalf("destroyed = %v, want failed environment cleanup", destroyed)
	}
}

func TestNewRequiresSandboxBackend(t *testing.T) {
	if _, err := New(nil, "", DefaultConfig()); err == nil {
		t.Fatal("expected nil backend error")
	}
}

func TestCapacityErrorPassesThrough(t *testing.T) {
	fake := &fakeSandboxBackend{}
	cfg := DefaultConfig()
	cfg.MaxEnvs = 1
	backend, err := New(fake, "docker", cfg)
	if err != nil {
		t.Fatalf("new backend: %v", err)
	}
	t.Cleanup(func() { _ = backend.Stop(context.Background()) })
	if _, err := backend.Execute(context.Background(), functionRequest()); err != nil {
		t.Fatalf("first execute: %v", err)
	}
	second := functionRequest()
	second.FunctionID = "function-b"
	_, err = backend.Execute(context.Background(), second)
	if !envmanager.IsCapacityError(err) {
		t.Fatalf("error = %v, want capacity error", err)
	}
}
