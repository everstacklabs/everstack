// Package toolloop provides the tool execution loop for LLM conversations.
package toolloop

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/everstacklabs/everstack/internal/functions/executor"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	functionsquery "github.com/everstacklabs/everstack/internal/query/handlers/functions"
)

// MaxToolIterations is the maximum number of tool call iterations allowed.
const MaxToolIterations = 10

// Handler manages the tool execution loop.
type Handler struct {
	registry        *executor.Registry
	functionLookup  FunctionLookup
	maxIterations   int
	parallelExecute bool
}

// FunctionLookup provides function configuration lookup.
type FunctionLookup interface {
	GetFunctionByName(ctx context.Context, name, tenantID string) (*functionsquery.FunctionReadModel, error)
}

// DBFunctionLookup implements FunctionLookup using database queries.
type DBFunctionLookup struct {
	db *sqlx.DB
}

// NewDBFunctionLookup creates a new database-backed function lookup.
func NewDBFunctionLookup(db *sqlx.DB) *DBFunctionLookup {
	return &DBFunctionLookup{db: db}
}

// GetFunctionByName retrieves a function by name from the database.
func (l *DBFunctionLookup) GetFunctionByName(ctx context.Context, name, tenantID string) (*functionsquery.FunctionReadModel, error) {
	var fn functionsquery.FunctionReadModel
	err := l.db.GetContext(ctx, &fn, `
		SELECT * FROM everstack.functions
		WHERE name = $1 AND tenant_id = $2 AND enabled = true
	`, name, tenantID)
	if err != nil {
		return nil, err
	}
	return &fn, nil
}

// ListEnabledFunctionNames returns the names of all enabled functions for a tenant.
func (l *DBFunctionLookup) ListEnabledFunctionNames(ctx context.Context, tenantID string) ([]string, error) {
	var names []string
	err := l.db.SelectContext(ctx, &names, `
		SELECT name FROM everstack.functions
		WHERE tenant_id = $1 AND enabled = true
		ORDER BY name
	`, tenantID)
	if err != nil {
		return nil, err
	}
	return names, nil
}

// Config holds handler configuration.
type Config struct {
	MaxIterations    int
	ParallelExecute  bool
	IsolatedExecutor *executor.IsolatedExecutor // Optional: pre-configured isolated executor
}

// DefaultConfig returns the default handler configuration.
func DefaultConfig() Config {
	return Config{
		MaxIterations:   MaxToolIterations,
		ParallelExecute: true,
	}
}

// NewHandler creates a new tool loop handler.
func NewHandler(lookup FunctionLookup, cfg Config) *Handler {
	reg := executor.NewRegistry()
	reg.RegisterExecutor(executor.NewWebhookExecutor())
	reg.RegisterExecutor(executor.NewProxyExecutor())

	// Register isolated executor if provided
	if cfg.IsolatedExecutor != nil {
		reg.RegisterExecutor(cfg.IsolatedExecutor)
		logger.Info("isolated function executor registered")
	}

	maxIter := cfg.MaxIterations
	if maxIter <= 0 {
		maxIter = MaxToolIterations
	}

	return &Handler{
		registry:        reg,
		functionLookup:  lookup,
		maxIterations:   maxIter,
		parallelExecute: cfg.ParallelExecute,
	}
}

// ToolCallMessage represents a tool call from an LLM response.
type ToolCallMessage struct {
	ID        string `json:"id"`
	Type      string `json:"type"` // "function"
	Function  ToolCallFunction `json:"function"`
}

// ToolCallFunction contains the function name and arguments.
type ToolCallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"` // JSON string
}

// ToolResultMessage represents a tool result to send back to the LLM.
type ToolResultMessage struct {
	Role       string `json:"role"` // "tool"
	ToolCallID string `json:"tool_call_id"`
	Content    string `json:"content"`
}

// ExecutionContext provides context for the tool loop.
type ExecutionContext struct {
	RequestID     string
	TenantID      string
	UserID        string
	CorrelationID string
	TraceID       string
}

// ExecuteToolCalls executes the given tool calls and returns tool result messages.
func (h *Handler) ExecuteToolCalls(ctx context.Context, execCtx *ExecutionContext, toolCalls []ToolCallMessage) ([]ToolResultMessage, error) {
	if len(toolCalls) == 0 {
		return nil, nil
	}

	logger.WithFields(
		"request_id", execCtx.RequestID,
		"tenant_id", execCtx.TenantID,
		"tool_call_count", len(toolCalls),
		"correlation_id", execCtx.CorrelationID,
	).Debug("executing tool calls")

	results := make([]ToolResultMessage, len(toolCalls))

	if h.parallelExecute && len(toolCalls) > 1 {
		// Execute in parallel
		var wg sync.WaitGroup
		var mu sync.Mutex
		errors := make([]error, len(toolCalls))

		for i, tc := range toolCalls {
			wg.Add(1)
			go func(idx int, toolCall ToolCallMessage) {
				defer wg.Done()
				result, err := h.executeToolCall(ctx, execCtx, toolCall)
				mu.Lock()
				results[idx] = result
				errors[idx] = err
				mu.Unlock()
			}(i, tc)
		}
		wg.Wait()

		// Check for any critical errors
		for _, err := range errors {
			if err != nil {
				logger.WithFields(
					"error", err.Error(),
					"correlation_id", execCtx.CorrelationID,
				).Warn("tool call execution had errors")
			}
		}
	} else {
		// Execute sequentially
		for i, tc := range toolCalls {
			result, err := h.executeToolCall(ctx, execCtx, tc)
			results[i] = result
			if err != nil {
				logger.WithFields(
					"error", err.Error(),
					"tool_call_id", tc.ID,
					"function_name", tc.Function.Name,
					"correlation_id", execCtx.CorrelationID,
				).Warn("tool call execution failed")
			}
		}
	}

	return results, nil
}

// executeToolCall executes a single tool call.
func (h *Handler) executeToolCall(ctx context.Context, execCtx *ExecutionContext, toolCall ToolCallMessage) (ToolResultMessage, error) {
	// Default error result
	errorResult := func(err string) ToolResultMessage {
		return ToolResultMessage{
			Role:       "tool",
			ToolCallID: toolCall.ID,
			Content:    fmt.Sprintf(`{"error": "%s"}`, err),
		}
	}

	// Look up function configuration
	fn, err := h.functionLookup.GetFunctionByName(ctx, toolCall.Function.Name, execCtx.TenantID)
	if err != nil {
		logger.WithFields(
			"function_name", toolCall.Function.Name,
			"tenant_id", execCtx.TenantID,
			"error", err.Error(),
			"correlation_id", execCtx.CorrelationID,
		).Warn("function not found")
		return errorResult(fmt.Sprintf("function '%s' not found or not enabled", toolCall.Function.Name)), err
	}

	// Parse arguments
	args, err := executor.ParseToolCallArguments(toolCall.Function.Arguments)
	if err != nil {
		logger.WithFields(
			"function_name", toolCall.Function.Name,
			"arguments", toolCall.Function.Arguments,
			"error", err.Error(),
			"correlation_id", execCtx.CorrelationID,
		).Warn("failed to parse tool call arguments")
		return errorResult(fmt.Sprintf("invalid arguments: %v", err)), err
	}

	// Build function config
	config := h.buildFunctionConfig(fn)

	// Build execution context
	funcExecCtx := &executor.ExecutionContext{
		RequestID:     execCtx.RequestID,
		TenantID:      execCtx.TenantID,
		UserID:        execCtx.UserID,
		CorrelationID: execCtx.CorrelationID,
		TraceID:       execCtx.TraceID,
	}

	// Execute the tool
	result, err := h.registry.Execute(ctx, funcExecCtx, config, &executor.ToolCall{
		ID:        toolCall.ID,
		Name:      toolCall.Function.Name,
		Arguments: args,
	})

	if err != nil || !result.Success {
		errMsg := "execution failed"
		if result != nil && result.Error != "" {
			errMsg = result.Error
		} else if err != nil {
			errMsg = err.Error()
		}
		return errorResult(errMsg), err
	}

	// Format result content
	content := executor.FormatToolResult(result)

	return ToolResultMessage{
		Role:       "tool",
		ToolCallID: toolCall.ID,
		Content:    content,
	}, nil
}

// buildFunctionConfig converts a FunctionReadModel to an executor.FunctionConfig.
func (h *Handler) buildFunctionConfig(fn *functionsquery.FunctionReadModel) *executor.FunctionConfig {
	config := &executor.FunctionConfig{
		ID:        fn.ID,
		TenantID:  fn.TenantID,
		Name:      fn.Name,
		Mode:      executor.ExecutionMode(fn.Mode),
		TimeoutMs: fn.TimeoutMs,
		MaxRetries: fn.MaxRetries,
	}

	// Parse parameters JSON
	if len(fn.Parameters) > 0 {
		json.Unmarshal(fn.Parameters, &config.Parameters)
	}

	// Webhook config
	if fn.WebhookURL.Valid {
		config.WebhookURL = fn.WebhookURL.String
	}
	if fn.WebhookMethod.Valid {
		config.WebhookMethod = fn.WebhookMethod.String
	}
	if fn.WebhookTimeoutMs.Valid {
		config.WebhookTimeoutMs = fn.WebhookTimeoutMs.Int32
	}
	if len(fn.WebhookHeaders) > 0 {
		json.Unmarshal(fn.WebhookHeaders, &config.WebhookHeaders)
	}

	// Proxy config
	if fn.ProxyBaseURL.Valid {
		config.ProxyBaseURL = fn.ProxyBaseURL.String
	}
	if fn.ProxyPath.Valid {
		config.ProxyPath = fn.ProxyPath.String
	}
	if fn.ProxyMethod.Valid {
		config.ProxyMethod = fn.ProxyMethod.String
	}
	if len(fn.ProxyQueryMapping) > 0 {
		json.Unmarshal(fn.ProxyQueryMapping, &config.ProxyQueryMapping)
	}
	if len(fn.ProxyHeaderMapping) > 0 {
		json.Unmarshal(fn.ProxyHeaderMapping, &config.ProxyHeaderMapping)
	}
	if len(fn.ProxyBodyMapping) > 0 {
		json.Unmarshal(fn.ProxyBodyMapping, &config.ProxyBodyMapping)
	}
	if len(fn.ProxyResponseMapping) > 0 {
		json.Unmarshal(fn.ProxyResponseMapping, &config.ProxyResponseMapping)
	}

	// Isolated config
	if fn.Runtime.Valid {
		config.Runtime = fn.Runtime.String
	}
	if fn.Code.Valid {
		config.Code = fn.Code.String
	}
	config.Packages = fn.Packages
	if fn.NetworkMode.Valid {
		config.NetworkMode = fn.NetworkMode.String
	} else {
		config.NetworkMode = "deny" // Default to no network access
	}
	config.AllowedHosts = fn.AllowedHosts
	config.VCPUs = int(fn.VCPUs)
	if config.VCPUs == 0 {
		config.VCPUs = 1
	}
	config.MemoryMB = int(fn.MemoryMB)
	if config.MemoryMB == 0 {
		config.MemoryMB = 512
	}
	if fn.DockerHost.Valid {
		config.DockerHost = fn.DockerHost.String
	}

	return config
}

// HasToolCalls checks if the response contains tool calls.
func HasToolCalls(finishReason string, toolCalls []ToolCallMessage) bool {
	return finishReason == "tool_calls" || finishReason == "tool_use" || len(toolCalls) > 0
}

// GenerateToolCallID generates a unique tool call ID.
func GenerateToolCallID() string {
	return "call_" + uuid.New().String()[:8]
}
