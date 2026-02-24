// Package firecracker provides a Firecracker microVM-based sandbox backend.
// Requires Linux with KVM support (/dev/kvm) and the Firecracker binary.
package firecracker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/logbuffer"
)

// FirecrackerBackend implements sandbox.Backend using Firecracker microVMs.
// Each sandbox gets a dedicated VM with hardware-level KVM isolation.
type FirecrackerBackend struct {
	config  FirecrackerConfig
	pool    *VMPool
	vms     map[string]*MicroVM // sandbox ID → running VM
	mu      sync.RWMutex
	logsMu  sync.RWMutex
	logs    map[string]*logbuffer.Buffer // sandbox ID → log buffer
	statsMu sync.Mutex
	stats   map[string]cpuSample // sandbox ID → previous CPU sample
}

type cpuSample struct {
	Total uint64
	Idle  uint64
}

type guestStats struct {
	CPUTotal       uint64 `json:"cpu_total"`
	CPUIdle        uint64 `json:"cpu_idle"`
	MemTotalKB     uint64 `json:"mem_total_kb"`
	MemAvailableKB uint64 `json:"mem_available_kb"`
	PIDs           int    `json:"pids"`
	NetRX          uint64 `json:"net_rx"`
	NetTX          uint64 `json:"net_tx"`
	BlockRead      uint64 `json:"blk_read"`
	BlockWrite     uint64 `json:"blk_write"`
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
		logs:   make(map[string]*logbuffer.Buffer),
		stats:  make(map[string]cpuSample),
	}

	logger.WithFields(
		"binary", cfg.BinaryPath,
		"kernel", cfg.KernelPath,
		"rootfs_dir", cfg.RootfsDir,
	).Info("firecracker_sandbox: backend initialized")

	return b, nil
}

func (b *FirecrackerBackend) Name() string { return "firecracker" }

// getOrCreateLogs returns the log buffer for a sandbox, creating one if needed.
func (b *FirecrackerBackend) getOrCreateLogs(id string) *logbuffer.Buffer {
	b.logsMu.RLock()
	sl, ok := b.logs[id]
	b.logsMu.RUnlock()
	if ok {
		return sl
	}

	b.logsMu.Lock()
	defer b.logsMu.Unlock()
	if sl, ok := b.logs[id]; ok {
		return sl
	}
	sl = logbuffer.NewBuffer()
	b.logs[id] = sl
	return sl
}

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

	sl := b.getOrCreateLogs(id)
	sl.Append(logbuffer.Entry{
		Timestamp: time.Now(),
		Stream:    "system",
		Line:      fmt.Sprintf("sandbox created (backend=firecracker, vcpus=%d, memory_mb=%d)", vm.VCPUs, vm.MemoryMB),
	})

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

	cmd := req.Command
	if len(cmd) == 0 {
		return nil, fmt.Errorf("command is required")
	}

	sl := b.getOrCreateLogs(id)
	now := time.Now()
	sl.Append(logbuffer.Entry{
		Timestamp: now,
		Stream:    "system",
		Line:      fmt.Sprintf("$ %s", strings.Join(cmd, " ")),
	})

	result, err := vm.Vsock.Exec(ctx, ExecCommand{
		ID:      fmt.Sprintf("exec_%d", time.Now().UnixNano()),
		Command: cmd,
		WorkDir: req.WorkDir,
		Env:     req.Env,
		Timeout: int(timeout.Milliseconds()),
	})
	if err != nil {
		sl.Append(logbuffer.Entry{
			Timestamp: time.Now(),
			Stream:    "stderr",
			Line:      "exec failed: " + err.Error(),
		})
		return nil, err
	}

	if out := strings.TrimRight(result.Stdout, "\n"); out != "" {
		for _, line := range strings.Split(out, "\n") {
			sl.Append(logbuffer.Entry{
				Timestamp: time.Now(),
				Stream:    "stdout",
				Line:      line,
			})
		}
	}
	if out := strings.TrimRight(result.Stderr, "\n"); out != "" {
		for _, line := range strings.Split(out, "\n") {
			sl.Append(logbuffer.Entry{
				Timestamp: time.Now(),
				Stream:    "stderr",
				Line:      line,
			})
		}
	}

	result.Stdout = truncateOutput(result.Stdout)
	result.Stderr = truncateOutput(result.Stderr)
	return result, nil
}

// WriteFile writes content to a path inside the VM via vsock.
func (b *FirecrackerBackend) WriteFile(ctx context.Context, id string, path string, content []byte) error {
	b.mu.RLock()
	vm, ok := b.vms[id]
	b.mu.RUnlock()

	if !ok {
		return fmt.Errorf("VM not found for sandbox %s", id)
	}

	err := vm.Vsock.WriteFile(ctx, path, content)
	if err != nil {
		b.getOrCreateLogs(id).Append(logbuffer.Entry{
			Timestamp: time.Now(),
			Stream:    "stderr",
			Line:      fmt.Sprintf("write_file failed (%s): %v", path, err),
		})
	}
	return err
}

// ReadFile reads content from a path inside the VM via vsock.
func (b *FirecrackerBackend) ReadFile(ctx context.Context, id string, path string) ([]byte, error) {
	b.mu.RLock()
	vm, ok := b.vms[id]
	b.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("VM not found for sandbox %s", id)
	}

	content, err := vm.Vsock.ReadFile(ctx, path)
	if err != nil {
		b.getOrCreateLogs(id).Append(logbuffer.Entry{
			Timestamp: time.Now(),
			Stream:    "stderr",
			Line:      fmt.Sprintf("read_file failed (%s): %v", path, err),
		})
		return nil, err
	}
	return content, nil
}

// ListFiles lists directory contents inside the VM via vsock.
func (b *FirecrackerBackend) ListFiles(ctx context.Context, id string, path string) ([]sandbox.FileInfo, error) {
	b.mu.RLock()
	vm, ok := b.vms[id]
	b.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("VM not found for sandbox %s", id)
	}

	files, err := vm.Vsock.ListFiles(ctx, path)
	if err != nil {
		b.getOrCreateLogs(id).Append(logbuffer.Entry{
			Timestamp: time.Now(),
			Stream:    "stderr",
			Line:      fmt.Sprintf("list_files failed (%s): %v", path, err),
		})
		return nil, err
	}
	return files, nil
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

	sl := b.getOrCreateLogs(id)
	sl.Append(logbuffer.Entry{
		Timestamp: time.Now(),
		Stream:    "system",
		Line:      "sandbox destroy requested",
	})

	if err := vm.Destroy(ctx); err != nil {
		return fmt.Errorf("failed to destroy VM: %w", err)
	}

	b.logsMu.Lock()
	if sl, ok := b.logs[id]; ok {
		sl.Close()
		delete(b.logs, id)
	}
	b.logsMu.Unlock()

	b.statsMu.Lock()
	delete(b.stats, id)
	b.statsMu.Unlock()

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

// Logs returns a stream of sandbox logs captured from exec/shell output.
func (b *FirecrackerBackend) Logs(ctx context.Context, id string, opts sandbox.LogsOptions) (io.ReadCloser, error) {
	b.mu.RLock()
	_, ok := b.vms[id]
	b.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("VM not found for sandbox %s", id)
	}

	sl := b.getOrCreateLogs(id)
	pr, pw := io.Pipe()

	go func() {
		defer pw.Close()

		entries := sl.Snapshot(opts.Tail)
		for _, e := range entries {
			if !opts.Since.IsZero() && e.Timestamp.Before(opts.Since) {
				continue
			}
			line := logbuffer.FormatEntry(e, opts.Timestamps)
			if _, err := pw.Write([]byte(line + "\n")); err != nil {
				return
			}
		}

		if !opts.Follow {
			return
		}

		ch := sl.Subscribe()
		defer sl.Unsubscribe(ch)

		for {
			select {
			case <-ctx.Done():
				return
			case e, ok := <-ch:
				if !ok {
					return
				}
				line := logbuffer.FormatEntry(e, opts.Timestamps)
				if _, err := pw.Write([]byte(line + "\n")); err != nil {
					return
				}
			}
		}
	}()

	return pr, nil
}

// Stats returns a one-shot resource usage snapshot from inside the guest.
func (b *FirecrackerBackend) Stats(ctx context.Context, id string) (*sandbox.ContainerStats, error) {
	b.mu.RLock()
	vm, ok := b.vms[id]
	b.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("VM not found for sandbox %s", id)
	}

	statsCmd := []string{"sh", "-c", firecrackerStatsScript}
	result, err := vm.Vsock.Exec(ctx, ExecCommand{
		ID:      fmt.Sprintf("stats_%d", time.Now().UnixNano()),
		Command: statsCmd,
		WorkDir: "/workspace",
		Timeout: 5000,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to collect guest stats: %w", err)
	}
	if result.ExitCode != 0 {
		msg := strings.TrimSpace(result.Stderr)
		if msg == "" {
			msg = "unknown error"
		}
		return nil, fmt.Errorf("failed to collect guest stats: %s", msg)
	}

	var gs guestStats
	if err := json.Unmarshal([]byte(strings.TrimSpace(result.Stdout)), &gs); err != nil {
		return nil, fmt.Errorf("failed to parse guest stats: %w", err)
	}

	memLimit := int64(gs.MemTotalKB) * 1024
	memUsage := int64(gs.MemTotalKB-gs.MemAvailableKB) * 1024
	if memUsage < 0 {
		memUsage = 0
	}

	memPercent := 0.0
	if memLimit > 0 {
		memPercent = float64(memUsage) / float64(memLimit) * 100
	}

	cpuPercent := 0.0
	b.statsMu.Lock()
	if prev, ok := b.stats[id]; ok {
		totalDelta := gs.CPUTotal - prev.Total
		idleDelta := gs.CPUIdle - prev.Idle
		if totalDelta > 0 && idleDelta <= totalDelta {
			cpuPercent = (1.0 - (float64(idleDelta) / float64(totalDelta))) * 100
		}
	}
	b.stats[id] = cpuSample{
		Total: gs.CPUTotal,
		Idle:  gs.CPUIdle,
	}
	b.statsMu.Unlock()

	return &sandbox.ContainerStats{
		CPUPercent:     cpuPercent,
		MemoryUsage:    memUsage,
		MemoryLimit:    memLimit,
		MemoryPercent:  memPercent,
		NetworkRxBytes: int64(gs.NetRX),
		NetworkTxBytes: int64(gs.NetTX),
		BlockRead:      int64(gs.BlockRead),
		BlockWrite:     int64(gs.BlockWrite),
		PIDs:           gs.PIDs,
		Timestamp:      time.Now(),
	}, nil
}

// Shell opens an interactive shell session over vsock using line-oriented execution.
func (b *FirecrackerBackend) Shell(ctx context.Context, id string, cmd []string) (*sandbox.ShellSession, error) {
	b.mu.RLock()
	_, ok := b.vms[id]
	b.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("VM not found for sandbox %s", id)
	}

	conn := newFirecrackerShellConn(ctx, b, id)
	conn.start(cmd)
	return &sandbox.ShellSession{
		Conn: conn,
		Resize: func(rows, cols uint16) error {
			return nil
		},
	}, nil
}

// List returns an empty slice — Firecracker VMs don't survive process restart.
func (b *FirecrackerBackend) List(_ context.Context) ([]*sandbox.Instance, error) {
	return nil, nil
}

func truncateOutput(s string) string {
	const maxLen = 1 << 20 // 1MB
	if len(s) > maxLen {
		return s[:maxLen] + "\n... (output truncated at 1MB)"
	}
	return s
}

const firecrackerStatsScript = `cpu_line=$(grep '^cpu ' /proc/stat | head -n1);
set -- $cpu_line;
cpu_total=$(( ${2:-0}+${3:-0}+${4:-0}+${5:-0}+${6:-0}+${7:-0}+${8:-0}+${9:-0}+${10:-0}+${11:-0} ));
cpu_idle=${5:-0};
mem_total_kb=$(awk '/^MemTotal:/{print $2}' /proc/meminfo 2>/dev/null || echo 0);
mem_available_kb=$(awk '/^MemAvailable:/{print $2}' /proc/meminfo 2>/dev/null || echo 0);
pids=$(awk '{split($4,a,"/"); print a[2]}' /proc/loadavg 2>/dev/null || echo 0);
net_rx=$(awk -F'[: ]+' 'NR>2{rx+=$3} END{print rx+0}' /proc/net/dev 2>/dev/null || echo 0);
net_tx=$(awk -F'[: ]+' 'NR>2{tx+=$11} END{print tx+0}' /proc/net/dev 2>/dev/null || echo 0);
blk_read=$(awk '$3 ~ /^(vd|sd|xvd|nvme)/ {r+=$6} END{print (r+0)*512}' /proc/diskstats 2>/dev/null || echo 0);
blk_write=$(awk '$3 ~ /^(vd|sd|xvd|nvme)/ {w+=$10} END{print (w+0)*512}' /proc/diskstats 2>/dev/null || echo 0);
printf '{"cpu_total":%s,"cpu_idle":%s,"mem_total_kb":%s,"mem_available_kb":%s,"pids":%s,"net_rx":%s,"net_tx":%s,"blk_read":%s,"blk_write":%s}' \
  "$cpu_total" "$cpu_idle" "$mem_total_kb" "$mem_available_kb" "$pids" "$net_rx" "$net_tx" "$blk_read" "$blk_write"`
