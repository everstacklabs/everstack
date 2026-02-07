// Package firecracker provides a Firecracker microVM-based sandbox backend.
// Requires Linux with KVM support (/dev/kvm) and the Firecracker binary.
package firecracker

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

// FirecrackerBackend implements sandbox.Backend using Firecracker microVMs.
// Each sandbox gets a dedicated VM with hardware-level KVM isolation.
type FirecrackerBackend struct {
	config FirecrackerConfig
	pool   *VMPool
	vms    map[string]*MicroVM // sandbox ID → running VM
	mu     sync.RWMutex
}

// FirecrackerConfig holds configuration for the Firecracker backend.
type FirecrackerConfig struct {
	BinaryPath string       // Path to firecracker binary (default: /usr/bin/firecracker)
	KernelPath string       // Path to guest kernel image (default: /var/lib/everstack/vmlinux.bin)
	RootfsDir  string       // Directory containing per-runtime rootfs images
	WorkDir    string       // Per-VM working directory base (default: /var/lib/everstack/vms/)
	Pool       VMPoolConfig // Warm VM pool settings
	VM         VMDefaults   // Default VM resource limits
}

// VMDefaults holds default resource limits for VMs.
type VMDefaults struct {
	MemoryMB  int64 `json:"memory_mb"`
	VCPUs     int   `json:"vcpus"`
	TimeoutMs int   `json:"timeout_ms"`
}

// DefaultFirecrackerConfig returns sensible defaults.
func DefaultFirecrackerConfig() FirecrackerConfig {
	return FirecrackerConfig{
		BinaryPath: "/usr/bin/firecracker",
		KernelPath: "/var/lib/everstack/vmlinux.bin",
		RootfsDir:  "/var/lib/everstack/rootfs/",
		WorkDir:    "/var/lib/everstack/vms/",
		Pool:       DefaultVMPoolConfig(),
		VM: VMDefaults{
			MemoryMB:  512,
			VCPUs:     1,
			TimeoutMs: 30000,
		},
	}
}

// New creates a new Firecracker sandbox backend.
func New(cfg FirecrackerConfig) (*FirecrackerBackend, error) {
	// Validate Firecracker binary exists
	if err := validateBinaryExists(cfg.BinaryPath); err != nil {
		return nil, fmt.Errorf("firecracker binary not found at %s: %w", cfg.BinaryPath, err)
	}

	// Validate KVM support
	if err := validateKVMAccess(); err != nil {
		return nil, fmt.Errorf("KVM not available: %w", err)
	}

	pool := NewVMPool(cfg)

	b := &FirecrackerBackend{
		config: cfg,
		pool:   pool,
		vms:    make(map[string]*MicroVM),
	}

	logger.WithFields(
		"binary", cfg.BinaryPath,
		"kernel", cfg.KernelPath,
		"rootfs_dir", cfg.RootfsDir,
	).Info("firecracker_sandbox: backend initialized")

	return b, nil
}

func (b *FirecrackerBackend) Name() string { return "firecracker" }

// Create provisions a new Firecracker microVM for the sandbox.
func (b *FirecrackerBackend) Create(ctx context.Context, id string, config sandbox.InstanceConfig) (*sandbox.Instance, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	// Try to acquire a warm VM from the pool
	vm, err := b.pool.Acquire(ctx, id, config)
	if err != nil {
		return nil, fmt.Errorf("failed to create VM: %w", err)
	}

	b.vms[id] = vm

	expiresAt := time.Now().Add(time.Duration(config.TimeoutSeconds) * time.Second)

	logger.WithFields("sandbox_id", id, "vcpus", vm.VCPUs, "memory_mb", vm.MemoryMB).
		Info("firecracker_sandbox: VM created")

	return &sandbox.Instance{
		ID:          id,
		ContainerID: fmt.Sprintf("fc-%s", vm.ID),
		Status:      sandbox.StatusRunning,
		Config:      config,
		CreatedAt:   vm.CreatedAt,
		ExpiresAt:   expiresAt,
		Backend:     "firecracker",
	}, nil
}

// Exec runs a command inside the microVM via vsock communication.
func (b *FirecrackerBackend) Exec(ctx context.Context, id string, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	b.mu.RLock()
	vm, ok := b.vms[id]
	b.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("VM not found for sandbox %s", id)
	}

	timeout := req.Timeout
	if timeout == 0 {
		timeout = time.Duration(b.config.VM.TimeoutMs) * time.Millisecond
	}

	return vm.Vsock.Exec(ctx, ExecCommand{
		ID:      fmt.Sprintf("exec_%d", time.Now().UnixNano()),
		Command: req.Command,
		WorkDir: req.WorkDir,
		Env:     req.Env,
		Timeout: int(timeout.Milliseconds()),
	})
}

// WriteFile writes content to a path inside the VM via vsock.
func (b *FirecrackerBackend) WriteFile(ctx context.Context, id string, path string, content []byte) error {
	b.mu.RLock()
	vm, ok := b.vms[id]
	b.mu.RUnlock()

	if !ok {
		return fmt.Errorf("VM not found for sandbox %s", id)
	}

	return vm.Vsock.WriteFile(ctx, path, content)
}

// ReadFile reads content from a path inside the VM via vsock.
func (b *FirecrackerBackend) ReadFile(ctx context.Context, id string, path string) ([]byte, error) {
	b.mu.RLock()
	vm, ok := b.vms[id]
	b.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("VM not found for sandbox %s", id)
	}

	return vm.Vsock.ReadFile(ctx, path)
}

// ListFiles lists directory contents inside the VM via vsock.
func (b *FirecrackerBackend) ListFiles(ctx context.Context, id string, path string) ([]sandbox.FileInfo, error) {
	b.mu.RLock()
	vm, ok := b.vms[id]
	b.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("VM not found for sandbox %s", id)
	}

	return vm.Vsock.ListFiles(ctx, path)
}

// Destroy halts the microVM and cleans up all resources.
func (b *FirecrackerBackend) Destroy(ctx context.Context, id string) error {
	b.mu.Lock()
	vm, ok := b.vms[id]
	if ok {
		delete(b.vms, id)
	}
	b.mu.Unlock()

	if !ok {
		return nil
	}

	if err := vm.Destroy(ctx); err != nil {
		return fmt.Errorf("failed to destroy VM: %w", err)
	}

	logger.WithFields("sandbox_id", id).Debug("firecracker_sandbox: VM destroyed")
	return nil
}

// Status returns the current state of a sandbox VM.
func (b *FirecrackerBackend) Status(ctx context.Context, id string) (*sandbox.Instance, error) {
	b.mu.RLock()
	vm, ok := b.vms[id]
	b.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("VM not found for sandbox %s", id)
	}

	return &sandbox.Instance{
		ID:          id,
		ContainerID: fmt.Sprintf("fc-%s", vm.ID),
		Status:      vm.Status,
		Backend:     "firecracker",
		CreatedAt:   vm.CreatedAt,
		ExpiresAt:   vm.ExpiresAt,
	}, nil
}

// Healthy checks if the Firecracker binary is accessible and KVM is available.
func (b *FirecrackerBackend) Healthy(ctx context.Context) error {
	if err := validateBinaryExists(b.config.BinaryPath); err != nil {
		return err
	}
	return validateKVMAccess()
}

// Logs is not yet implemented for the Firecracker backend.
func (b *FirecrackerBackend) Logs(_ context.Context, _ string, _ sandbox.LogsOptions) (io.ReadCloser, error) {
	return nil, fmt.Errorf("logs not implemented for firecracker backend")
}

// Stats is not yet implemented for the Firecracker backend.
func (b *FirecrackerBackend) Stats(_ context.Context, _ string) (*sandbox.ContainerStats, error) {
	return nil, fmt.Errorf("stats not implemented for firecracker backend")
}

// Shell is not yet implemented for the Firecracker backend.
func (b *FirecrackerBackend) Shell(_ context.Context, _ string, _ []string) (*sandbox.ShellSession, error) {
	return nil, fmt.Errorf("shell not implemented for firecracker backend")
}

// List returns an empty slice — Firecracker VMs don't survive process restart.
func (b *FirecrackerBackend) List(_ context.Context) ([]*sandbox.Instance, error) {
	return nil, nil
}
