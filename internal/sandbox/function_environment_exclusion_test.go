package sandbox

import (
	"context"
	"sync"
	"testing"
	"time"
)

type functionExclusionBackend struct {
	Backend
	mu        sync.Mutex
	instances []*Instance
	destroyed []string
}

func (b *functionExclusionBackend) Name() string { return "fake" }

func (b *functionExclusionBackend) Healthy(context.Context) error { return nil }

func (b *functionExclusionBackend) List(context.Context) ([]*Instance, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]*Instance(nil), b.instances...), nil
}

func (b *functionExclusionBackend) Destroy(_ context.Context, id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.destroyed = append(b.destroyed, id)
	return nil
}

func (b *functionExclusionBackend) destroyedIDs() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.destroyed...)
}

func TestManagerDoesNotRestoreOrExposeFunctionEnvironments(t *testing.T) {
	backend := &functionExclusionBackend{instances: []*Instance{
		{
			ID:        FunctionEnvironmentIDPrefix + "function-a-12345678",
			Status:    StatusRunning,
			CreatedAt: time.Now(),
			Config: InstanceConfig{
				SessionID: "malicious-session-label",
				TenantID:  "tenant-a",
			},
		},
	}}
	manager := NewManager(backend, DefaultGlobalSandboxConfig())
	t.Cleanup(func() { _ = manager.DestroyAll(context.Background()) })

	if got := manager.ListInstances(); len(got) != 0 {
		t.Fatalf("listed function environments: %+v", got)
	}
	if _, ok := manager.GetBySandboxID(backend.instances[0].ID); ok {
		t.Fatal("function environment is reachable by sandbox id")
	}
	if stats := manager.AggregateStats(context.Background()); stats.PIDs != 0 || stats.MemoryUsage != 0 {
		t.Fatalf("function environment contributed sandbox stats: %+v", stats)
	}
}

func TestPrefixCleanupDoesNotDestroyFunctionEnvironments(t *testing.T) {
	backend := &functionExclusionBackend{instances: []*Instance{
		{
			ID: FunctionEnvironmentIDPrefix + "function-a-12345678",
			Config: InstanceConfig{
				SessionID: "eval-run-123",
				Name:      "eval-run-123",
			},
		},
	}}
	manager := NewManager(backend, DefaultGlobalSandboxConfig())
	t.Cleanup(func() { _ = manager.DestroyAll(context.Background()) })
	if err := manager.DestroyBySessionPrefix(context.Background(), "eval-run-"); err != nil {
		t.Fatalf("prefix cleanup: %v", err)
	}
	if got := backend.destroyedIDs(); len(got) != 0 {
		t.Fatalf("prefix cleanup destroyed function environments: %v", got)
	}
}
