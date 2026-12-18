package executor

import (
	"context"
	"fmt"
	"github.com/everstacklabs/everstack/internal/retention"

	"github.com/everstacklabs/everstack/internal/functions/isolation"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/google/uuid"
)

// IsolatedExecutor executes functions using a configured isolation backend.
type IsolatedExecutor struct {
	backend isolation.Backend
}

// NewIsolatedExecutor creates a new isolated executor with the given backend.
func NewIsolatedExecutor(backend isolation.Backend) *IsolatedExecutor {
	return &IsolatedExecutor{
		backend: backend,
	}
}

// Mode returns the execution mode.
func (e *IsolatedExecutor) Mode() ExecutionMode {
	return ModeIsolated
}

// Execute runs the function code using the isolation backend.
func (e *IsolatedExecutor) Execute(ctx context.Context, execCtx *ExecutionContext, config *FunctionConfig, args map[string]interface{}) (*ToolResult, error) {
	if execCtx != nil && execCtx.TenantID != "" {
		ctx = contextkeys.WithTenantID(ctx, execCtx.TenantID)
	}
	if retention.Enabled(ctx) {
		return nil, retention.ErrContentPersistence
	}
	// Validate configuration
	if config.Code == "" {
		return &ToolResult{
			NotStarted: true,
			Success:    false,
			Error:      "function code is not configured",
		}, fmt.Errorf("function code is not configured")
	}

	if config.Runtime == "" {
		return &ToolResult{
			NotStarted: true,
			Success:    false,
			Error:      "runtime is not configured",
		}, fmt.Errorf("runtime is not configured")
	}

	if len(config.Packages) > 0 && (config.NetworkMode == "" || config.NetworkMode == "deny") {
		return &ToolResult{
			NotStarted: true,
			Success:    false,
			Error:      "This function lists packages but has no network access. Set its network mode to allow, or to whitelist with the package index host.",
			ErrorType:  string(isolation.ErrorTypeSetup),
		}, nil
	}

	// Map runtime string to isolation.Runtime
	runtime := mapRuntime(config.Runtime)
	if runtime == "" {
		return &ToolResult{
			NotStarted: true,
			Success:    false,
			Error:      fmt.Sprintf("unsupported runtime: %s", config.Runtime),
		}, fmt.Errorf("unsupported runtime: %s", config.Runtime)
	}

	// Build execution request
	requestID := execCtx.RequestID
	if requestID == "" {
		requestID = uuid.New().String()
	}

	request := isolation.ExecutionRequest{
		RequestID:     requestID,
		FunctionID:    config.ID,
		TenantID:      execCtx.TenantID,
		CorrelationID: execCtx.CorrelationID,
		TraceID:       execCtx.TraceID,
		FunctionName:  config.Name,
		Runtime:       runtime,
		Code:          config.Code,
		Packages:      config.Packages,
		Arguments:     args,
		TimeoutMS:     int(config.TimeoutMs),
		MemoryMB:      config.MemoryMB,
		VCPUs:         config.VCPUs,
		NetworkMode:   mapNetworkMode(config.NetworkMode),
		AllowedHosts:  config.AllowedHosts,
	}

	execBackend := e.backend
	// Check if backend supports this runtime
	if !execBackend.SupportsRuntime(runtime) {
		return &ToolResult{
			NotStarted: true,
			Success:    false,
			Error:      fmt.Sprintf("runtime %s not supported by %s backend", config.Runtime, execBackend.Name()),
		}, fmt.Errorf("runtime not supported")
	}

	logger.WithFields(
		"function_id", config.ID,
		"function_name", config.Name,
		"runtime", config.Runtime,
		"backend", execBackend.Name(),
		"timeout_ms", config.TimeoutMs,
		"memory_mb", config.MemoryMB,
		"network_mode", config.NetworkMode,
		"correlation_id", execCtx.CorrelationID,
	).Info("executing isolated function")

	// Execute via backend
	result, err := execBackend.Execute(ctx, request)
	if err != nil {
		logger.WithFields(
			"function_id", config.ID,
			"error", err.Error(),
			"correlation_id", execCtx.CorrelationID,
		).Error("isolated execution failed")

		return &ToolResult{Success: false, Error: "function execution failed", ErrorType: "executor_error"}, err
	}

	// Log execution result
	logger.WithFields(
		"function_id", config.ID,
		"function_name", config.Name,
		"success", result.Success,
		"duration_ms", result.DurationMS,
		"correlation_id", execCtx.CorrelationID,
	).Info("isolated execution completed")

	// Convert to tool result
	if !result.Success {
		return &ToolResult{
			Success:    false,
			Error:      result.Error,
			ErrorType:  string(result.ErrorType),
			DurationMs: result.DurationMS,
		}, nil
	}

	return &ToolResult{
		Success:    true,
		Content:    result.Result,
		DurationMs: result.DurationMS,
	}, nil
}

// mapRuntime maps a runtime string to isolation.Runtime.
func mapRuntime(runtime string) isolation.Runtime {
	switch runtime {
	case "nodejs20", "node20", "node":
		return isolation.RuntimeNodeJS20
	case "deno":
		return isolation.RuntimeDeno
	case "python3", "python":
		return isolation.RuntimePython3
	default:
		return ""
	}
}

// mapNetworkMode maps a network mode string to isolation.NetworkMode.
func mapNetworkMode(mode string) isolation.NetworkMode {
	switch mode {
	case "allow":
		return isolation.NetworkAllow
	case "whitelist":
		return isolation.NetworkWhitelist
	case "deny":
		fallthrough
	default:
		return isolation.NetworkDeny
	}
}

// Start starts the backend.
func (e *IsolatedExecutor) Start(ctx context.Context) error {
	if e.backend != nil {
		return e.backend.Start(ctx)
	}
	return nil
}

// Stop stops the backend.
func (e *IsolatedExecutor) Stop(ctx context.Context) error {
	if e.backend != nil {
		return e.backend.Stop(ctx)
	}
	return nil
}

// Stats returns backend statistics.
func (e *IsolatedExecutor) Stats() isolation.BackendStats {
	if e.backend != nil {
		return e.backend.Stats()
	}
	return isolation.BackendStats{}
}

// BackendName returns the name of the isolation backend.
func (e *IsolatedExecutor) BackendName() string {
	if e.backend != nil {
		return e.backend.Name()
	}
	return "none"
}

// Backend returns the configured isolation backend.
func (e *IsolatedExecutor) Backend() isolation.Backend {
	return e.backend
}

// RetireFunction prevents an outdated persistent environment from accepting
// another invocation after its function changes or is removed.
func (e *IsolatedExecutor) RetireFunction(tenantID, functionID string) {
	if backend, ok := e.backend.(interface{ RetireFunction(string, string) }); ok {
		backend.RetireFunction(tenantID, functionID)
	}
}

// RetireDisabledFunction retires and temporarily blocks environments for a
// function that was disabled or deleted.
func (e *IsolatedExecutor) RetireDisabledFunction(tenantID, functionID string) {
	if backend, ok := e.backend.(interface{ RetireDisabledFunction(string, string) }); ok {
		backend.RetireDisabledFunction(tenantID, functionID)
	}
}
