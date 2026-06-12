// Package firecracker provides a Firecracker-based isolated function backend.
package firecracker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/everstacklabs/everstack/internal/functions/isolation"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox"
	sandboxfirecracker "github.com/everstacklabs/everstack/internal/sandbox/firecracker"
	"github.com/google/uuid"
)

// Backend implements isolation.Backend using one Firecracker microVM per execution.
type Backend struct {
	config     Config
	execLogger *isolation.ExecutionLogger

	totalExecutions atomic.Int64
	activeRequests  atomic.Int32
	coldStarts      atomic.Int64
	totalDurationMs atomic.Int64
	totalErrors     atomic.Int64

	mu      sync.RWMutex
	running bool
}

// Config contains Firecracker backend configuration for isolated functions.
type Config struct {
	isolation.Config

	// Firecracker VM config (binary/kernel/rootfs/workdir/pool defaults).
	Firecracker sandboxfirecracker.FirecrackerConfig

	// GuestWorkDir is where execution files are written inside the VM.
	GuestWorkDir string

	// RuntimeRootfs maps runtime -> rootfs image name (without ".ext4").
	// Example: nodejs20 -> nodejs20 (resolves to <rootfs_dir>/nodejs20.ext4).
	RuntimeRootfs map[isolation.Runtime]string

	// Optional DNS servers applied to guest networking.
	DNSServers []string

	// CleanupOnExit removes execution trooper after each run.
	CleanupOnExit bool
}

// DefaultConfig returns sensible defaults for Firecracker isolated execution.
func DefaultConfig() Config {
	return Config{
		Config:       isolation.DefaultConfig(),
		Firecracker:  sandboxfirecracker.DefaultFirecrackerConfig(),
		GuestWorkDir: "/tmp/function",
		RuntimeRootfs: map[isolation.Runtime]string{
			isolation.RuntimeNodeJS20: "nodejs20",
			isolation.RuntimeDeno:     "deno",
			isolation.RuntimePython3:  "python3",
		},
		CleanupOnExit: true,
	}
}

// New creates a new Firecracker isolation backend.
func New(cfg Config) (*Backend, error) {
	if cfg.GuestWorkDir == "" {
		cfg.GuestWorkDir = "/tmp/function"
	}
	if cfg.RuntimeRootfs == nil {
		cfg.RuntimeRootfs = DefaultConfig().RuntimeRootfs
	}
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}

	return &Backend{
		config:     cfg,
		execLogger: isolation.NewExecutionLogger("firecracker"),
	}, nil
}

// Name returns the backend name.
func (b *Backend) Name() string {
	return "firecracker"
}

// Start marks the backend as running.
func (b *Backend) Start(_ context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.running = true
	return nil
}

// Stop marks the backend as stopped.
func (b *Backend) Stop(_ context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.running = false
	return nil
}

// Execute runs the function inside a dedicated Firecracker VM.
func (b *Backend) Execute(ctx context.Context, req isolation.ExecutionRequest) (*isolation.ExecutionResult, error) {
	b.activeRequests.Add(1)
	defer b.activeRequests.Add(-1)
	defer b.totalExecutions.Add(1)
	b.coldStarts.Add(1)

	b.mu.RLock()
	running := b.running
	b.mu.RUnlock()
	if !running {
		return &isolation.ExecutionResult{
			Success:   false,
			Error:     "firecracker isolation backend is not started",
			ErrorType: isolation.ErrorTypeRuntime,
		}, nil
	}

	b.config.Config.ApplyDefaults(&req)
	b.execLogger.LogExecutionStarted(req, false)

	vmID := buildVMID(req.RequestID)
	vmCfg := sandbox.InstanceConfig{
		Image:          b.rootfsForRuntime(req.Runtime),
		CPULimit:       float64(req.VCPUs),
		MemoryMB:       int64(req.MemoryMB),
		TimeoutSeconds: timeoutSeconds(req.TimeoutMS),
		NetworkMode:    toSandboxNetworkMode(req.NetworkMode),
		AllowedHosts:   req.AllowedHosts,
		DNSServers:     b.config.DNSServers,
		WorkDir:        "/trooper",
	}

	vm, err := sandboxfirecracker.CreateVM(b.config.Firecracker, vmID, vmCfg)
	if err != nil {
		result := &isolation.ExecutionResult{
			Success:   false,
			Error:     fmt.Sprintf("failed to create firecracker VM: %v", err),
			ErrorType: isolation.ErrorTypeRuntime,
		}
		b.totalErrors.Add(1)
		b.execLogger.LogExecutionError(req, result, false, nil)
		return result, nil
	}
	defer func() {
		destroyCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if derr := vm.Destroy(destroyCtx); derr != nil {
			logger.WithFields("vm_id", vmID, "error", derr.Error()).
				Warn("firecracker_isolation: failed to destroy VM")
		}
	}()

	result := b.executeInVM(ctx, vm, req)
	b.totalDurationMs.Add(result.DurationMS)
	if !result.Success {
		b.totalErrors.Add(1)
		b.execLogger.LogExecutionError(req, result, false, nil)
	} else {
		b.execLogger.LogExecutionCompleted(req, result, false)
	}
	return result, nil
}

// SupportsRuntime checks if a runtime is supported.
func (b *Backend) SupportsRuntime(runtime isolation.Runtime) bool {
	switch runtime {
	case isolation.RuntimeNodeJS20, isolation.RuntimeDeno, isolation.RuntimePython3:
		return true
	default:
		return false
	}
}

// Stats returns backend statistics.
func (b *Backend) Stats() isolation.BackendStats {
	return isolation.BackendStats{
		Name:            "firecracker",
		ActiveRequests:  int(b.activeRequests.Load()),
		TotalExecutions: b.totalExecutions.Load(),
		ColdStarts:      b.coldStarts.Load(),
		TotalDurationMs: b.totalDurationMs.Load(),
		TotalErrors:     b.totalErrors.Load(),
		RuntimeStats: map[isolation.Runtime]isolation.RuntimeStats{
			isolation.RuntimeNodeJS20: {},
			isolation.RuntimeDeno:     {},
			isolation.RuntimePython3:  {},
		},
	}
}

func (b *Backend) executeInVM(ctx context.Context, vm *sandboxfirecracker.MicroVM, req isolation.ExecutionRequest) *isolation.ExecutionResult {
	start := time.Now()
	workDir := path.Join(b.config.GuestWorkDir, safeID(req.RequestID))
	if workDir == b.config.GuestWorkDir {
		workDir = path.Join(b.config.GuestWorkDir, safeID(uuid.NewString()))
	}

	if _, err := vm.ToolboxExec(ctx, sandboxfirecracker.ExecCommand{
		ID:        "mkdir",
		Command:   []string{"mkdir", "-p", workDir},
		TimeoutMS: 5000,
	}); err != nil {
		return &isolation.ExecutionResult{
			Success:    false,
			Error:      fmt.Sprintf("failed to prepare workdir: %v", err),
			ErrorType:  isolation.ErrorTypeRuntime,
			DurationMS: time.Since(start).Milliseconds(),
		}
	}

	if b.config.CleanupOnExit {
		defer func() {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = vm.ToolboxExec(cleanupCtx, sandboxfirecracker.ExecCommand{
				ID:        "cleanup",
				Command:   []string{"rm", "-rf", workDir},
				TimeoutMS: 5000,
			})
		}()
	}

	runtimeCfg, err := runtimeExecutionConfig(req.Runtime, workDir)
	if err != nil {
		return &isolation.ExecutionResult{
			Success:    false,
			Error:      err.Error(),
			ErrorType:  isolation.ErrorTypeRuntime,
			DurationMS: time.Since(start).Milliseconds(),
		}
	}

	codePath := path.Join(workDir, runtimeCfg.CodeFilename)
	if err := vm.ToolboxWriteFile(ctx, codePath, []byte(req.Code)); err != nil {
		return &isolation.ExecutionResult{
			Success:    false,
			Error:      fmt.Sprintf("failed to write code file: %v", err),
			ErrorType:  isolation.ErrorTypeRuntime,
			DurationMS: time.Since(start).Milliseconds(),
		}
	}

	if len(req.Packages) > 0 {
		if err := b.installPackages(ctx, vm, req, runtimeCfg, workDir); err != nil {
			return &isolation.ExecutionResult{
				Success:    false,
				Error:      err.Error(),
				ErrorType:  isolation.ErrorTypeRuntime,
				DurationMS: time.Since(start).Milliseconds(),
			}
		}
	}

	wrapperPath := path.Join(workDir, runtimeCfg.WrapperFilename)
	wrapper := runtimeCfg.WrapperSource
	if err := vm.ToolboxWriteFile(ctx, wrapperPath, []byte(wrapper)); err != nil {
		return &isolation.ExecutionResult{
			Success:    false,
			Error:      fmt.Sprintf("failed to write runtime wrapper: %v", err),
			ErrorType:  isolation.ErrorTypeRuntime,
			DurationMS: time.Since(start).Milliseconds(),
		}
	}

	argsJSON, _ := json.Marshal(req.Arguments)
	cmd, env := runtimeCfg.BuildCommand(codePath, wrapperPath, string(argsJSON), req)
	execResult, err := vm.ToolboxExec(ctx, sandboxfirecracker.ExecCommand{
		ID:        "run",
		Command:   cmd,
		WorkDir:   workDir,
		Env:       env,
		TimeoutMS: req.TimeoutMS,
	})
	if err != nil {
		return &isolation.ExecutionResult{
			Success:    false,
			Error:      fmt.Sprintf("runtime execution failed: %v", err),
			ErrorType:  isolation.ErrorTypeRuntime,
			DurationMS: time.Since(start).Milliseconds(),
		}
	}

	result := parseExecutionResult(execResult.Stdout, execResult.Stderr, execResult.ExitCode, execResult.TimedOut)
	result.DurationMS = time.Since(start).Milliseconds()
	return result
}

func (b *Backend) installPackages(ctx context.Context, vm *sandboxfirecracker.MicroVM, req isolation.ExecutionRequest, runtimeCfg runtimeConfig, workDir string) error {
	switch req.Runtime {
	case isolation.RuntimeNodeJS20:
		pkgJSON := `{"name":"function","type":"module"}`
		if err := vm.ToolboxWriteFile(ctx, path.Join(workDir, "package.json"), []byte(pkgJSON)); err != nil {
			return fmt.Errorf("failed to write package.json: %w", err)
		}
		cmd := append([]string{"npm", "install", "--prefix", workDir}, req.Packages...)
		res, err := vm.ToolboxExec(ctx, sandboxfirecracker.ExecCommand{
			ID:        "npm-install",
			Command:   cmd,
			WorkDir:   workDir,
			TimeoutMS: installTimeoutMs(req.TimeoutMS),
		})
		if err != nil {
			return fmt.Errorf("npm install failed: %w", err)
		}
		if res.ExitCode != 0 {
			return fmt.Errorf("npm install failed: %s", strings.TrimSpace(nonEmpty(res.Stderr, res.Stdout)))
		}
	case isolation.RuntimePython3:
		cmd := []string{"python3", "-m", "pip", "install", "--target", workDir}
		cmd = append(cmd, req.Packages...)
		res, err := vm.ToolboxExec(ctx, sandboxfirecracker.ExecCommand{
			ID:        "pip-install",
			Command:   cmd,
			WorkDir:   workDir,
			TimeoutMS: installTimeoutMs(req.TimeoutMS),
		})
		if err != nil {
			return fmt.Errorf("pip install failed: %w", err)
		}
		if res.ExitCode != 0 {
			return fmt.Errorf("pip install failed: %s", strings.TrimSpace(nonEmpty(res.Stderr, res.Stdout)))
		}
	case isolation.RuntimeDeno:
		// Deno uses URL/module imports directly, no package install step.
	default:
		return fmt.Errorf("unsupported runtime %q for package install", runtimeCfg.Runtime)
	}
	return nil
}

type runtimeConfig struct {
	Runtime         isolation.Runtime
	CodeFilename    string
	WrapperFilename string
	WrapperSource   string
	BuildCommand    func(codePath, wrapperPath, argsJSON string, req isolation.ExecutionRequest) ([]string, map[string]string)
}

func runtimeExecutionConfig(rt isolation.Runtime, workDir string) (runtimeConfig, error) {
	switch rt {
	case isolation.RuntimeNodeJS20:
		return runtimeConfig{
			Runtime:         rt,
			CodeFilename:    "function.mjs",
			WrapperFilename: "wrapper.mjs",
			WrapperSource:   nodeWrapperSource,
			BuildCommand: func(codePath, wrapperPath, argsJSON string, _ isolation.ExecutionRequest) ([]string, map[string]string) {
				return []string{"node", wrapperPath, codePath, argsJSON}, map[string]string{
					"NODE_PATH": path.Join(workDir, "node_modules"),
				}
			},
		}, nil
	case isolation.RuntimeDeno:
		return runtimeConfig{
			Runtime:         rt,
			CodeFilename:    "function.ts",
			WrapperFilename: "wrapper.ts",
			WrapperSource:   denoWrapperSource,
			BuildCommand: func(codePath, wrapperPath, argsJSON string, req isolation.ExecutionRequest) ([]string, map[string]string) {
				cmd := []string{"deno", "run", "--allow-read=/tmp", "--allow-write=/tmp", "--allow-env"}
				switch req.NetworkMode {
				case isolation.NetworkAllow:
					cmd = append(cmd, "--allow-net")
				case isolation.NetworkWhitelist:
					if len(req.AllowedHosts) > 0 {
						cmd = append(cmd, "--allow-net="+strings.Join(req.AllowedHosts, ","))
					}
				}
				cmd = append(cmd, wrapperPath, codePath, argsJSON)
				return cmd, nil
			},
		}, nil
	case isolation.RuntimePython3:
		return runtimeConfig{
			Runtime:         rt,
			CodeFilename:    "function.py",
			WrapperFilename: "wrapper.py",
			WrapperSource:   pythonWrapperSource,
			BuildCommand: func(codePath, wrapperPath, argsJSON string, _ isolation.ExecutionRequest) ([]string, map[string]string) {
				return []string{"python3", wrapperPath, codePath, argsJSON}, map[string]string{
					"PYTHONPATH": workDir,
				}
			},
		}, nil
	default:
		return runtimeConfig{}, fmt.Errorf("unsupported runtime: %s", rt)
	}
}

func parseExecutionResult(stdout, stderr string, exitCode int, timedOut bool) *isolation.ExecutionResult {
	result := &isolation.ExecutionResult{
		Success: exitCode == 0 && !timedOut,
		Stdout:  truncateOutput(stdout),
		Stderr:  truncateOutput(stderr),
	}

	if timedOut {
		result.Success = false
		result.ErrorType = isolation.ErrorTypeTimeout
		result.Error = "execution timeout exceeded"
		return result
	}

	if exitCode != 0 {
		result.Success = false
		result.ErrorType = isolation.ErrorTypeRuntime
		result.Error = strings.TrimSpace(nonEmpty(stderr, fmt.Sprintf("process exited with code %d", exitCode)))
		if exitCode == 137 {
			result.ErrorType = isolation.ErrorTypeOOM
			result.Error = "out of memory"
		} else if strings.Contains(stderr, "SyntaxError") {
			result.ErrorType = isolation.ErrorTypeSyntax
		}
		return result
	}

	lines := bytes.Split([]byte(stdout), []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		line := bytes.TrimSpace(lines[i])
		if len(line) == 0 {
			continue
		}

		var wrapped struct {
			Result interface{} `json:"__result__"`
		}
		if err := json.Unmarshal(line, &wrapped); err == nil {
			result.Result = wrapped.Result
			return result
		}

		var direct struct {
			Success bool        `json:"success"`
			Result  interface{} `json:"result"`
			Error   string      `json:"error"`
		}
		if err := json.Unmarshal(line, &direct); err == nil {
			result.Success = direct.Success
			result.Result = direct.Result
			if !direct.Success && direct.Error != "" {
				result.Error = direct.Error
				result.ErrorType = isolation.ErrorTypeRuntime
			}
			return result
		}
	}

	result.Result = stdout
	return result
}

func buildVMID(requestID string) string {
	if requestID == "" {
		requestID = uuid.NewString()
	}
	requestID = safeID(requestID)
	if len(requestID) > 20 {
		requestID = requestID[:20]
	}
	return "fn-" + requestID + "-" + uuid.NewString()[:8]
}

func safeID(s string) string {
	if s == "" {
		return uuid.NewString()
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
		case r == '-' || r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	return b.String()
}

func (b *Backend) rootfsForRuntime(rt isolation.Runtime) string {
	if v, ok := b.config.RuntimeRootfs[rt]; ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return "base"
}

func timeoutSeconds(timeoutMS int) int {
	if timeoutMS <= 0 {
		return 30
	}
	sec := timeoutMS / 1000
	if timeoutMS%1000 != 0 {
		sec++
	}
	if sec < 1 {
		sec = 1
	}
	return sec
}

func installTimeoutMs(timeoutMS int) int {
	if timeoutMS <= 0 {
		return 60000
	}
	if timeoutMS < 30000 {
		return 30000
	}
	if timeoutMS > 120000 {
		return 120000
	}
	return timeoutMS
}

func toSandboxNetworkMode(m isolation.NetworkMode) sandbox.NetworkMode {
	switch m {
	case isolation.NetworkAllow:
		return sandbox.NetworkAllow
	case isolation.NetworkWhitelist:
		return sandbox.NetworkWhitelist
	default:
		return sandbox.NetworkDeny
	}
}

func nonEmpty(primary, fallback string) string {
	if strings.TrimSpace(primary) != "" {
		return primary
	}
	return fallback
}

func truncateOutput(s string) string {
	const maxLen = 1 << 20 // 1MB
	if len(s) > maxLen {
		return s[:maxLen] + "\n... (output truncated at 1MB)"
	}
	return s
}

func validateConfig(cfg Config) error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("firecracker isolated backend requires Linux host, got %s", runtime.GOOS)
	}
	if strings.TrimSpace(cfg.Firecracker.BinaryPath) == "" {
		return fmt.Errorf("firecracker binary path is empty")
	}
	if strings.TrimSpace(cfg.Firecracker.KernelPath) == "" {
		return fmt.Errorf("firecracker kernel path is empty")
	}
	if strings.TrimSpace(cfg.Firecracker.RootfsDir) == "" {
		return fmt.Errorf("firecracker rootfs dir is empty")
	}
	if strings.TrimSpace(cfg.Firecracker.WorkDir) == "" {
		return fmt.Errorf("firecracker work dir is empty")
	}
	if _, err := os.Stat(cfg.Firecracker.BinaryPath); err != nil {
		return fmt.Errorf("firecracker binary not found at %s: %w", cfg.Firecracker.BinaryPath, err)
	}
	if _, err := os.Stat(cfg.Firecracker.KernelPath); err != nil {
		return fmt.Errorf("firecracker kernel not found at %s: %w", cfg.Firecracker.KernelPath, err)
	}
	if _, err := os.Stat("/dev/kvm"); err != nil {
		return fmt.Errorf("kvm not available: %w", err)
	}
	return nil
}

const nodeWrapperSource = `const codePath = process.argv[2];
const args = JSON.parse(process.argv[3] || "{}");
const mod = await import("file://" + codePath);
const handler = mod.default ?? mod.handler ?? mod.main ?? mod;
const value = typeof handler === "function" ? await handler(args) : handler;
console.log(JSON.stringify({ __result__: value }));`

const denoWrapperSource = `const codePath = Deno.args[0];
const args = JSON.parse(Deno.args[1] || "{}");
const mod = await import("file://" + codePath);
const handler = mod.default ?? mod.handler ?? mod.main ?? mod;
const value = typeof handler === "function" ? await handler(args) : handler;
console.log(JSON.stringify({ __result__: value }));`

const pythonWrapperSource = `import asyncio
import importlib.util
import json
import sys

code_path = sys.argv[1]
args = json.loads(sys.argv[2]) if len(sys.argv) > 2 else {}

spec = importlib.util.spec_from_file_location("function", code_path)
mod = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mod)

handler = getattr(mod, "handler", None) or getattr(mod, "main", None) or getattr(mod, "default", None)
if callable(handler):
    if asyncio.iscoroutinefunction(handler):
        result = asyncio.run(handler(args))
    else:
        result = handler(args)
else:
    result = handler

print(json.dumps({"__result__": result}, default=str))`
