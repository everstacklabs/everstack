package toolloop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/everstacklabs/everstack/internal/functions/executor"
	functioninvoker "github.com/everstacklabs/everstack/internal/functions/invoker"
	"github.com/everstacklabs/everstack/internal/functions/isolation"
	"github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	functionsquery "github.com/everstacklabs/everstack/internal/query/handlers/functions"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/jmoiron/sqlx"
)

// LoopManager manages the tool execution loop for chat completions.
type LoopManager struct {
	mu               sync.RWMutex
	bindMu           sync.Mutex
	handler          *Handler
	invoker          *functioninvoker.Invoker
	isolatedExecutor *executor.IsolatedExecutor
	enabled          bool
}

type ManagerConfig struct {
	MaxConcurrentPerTenant int
}

// NewLoopManager creates a new tool loop manager.
func NewLoopManager(db *sqlx.DB, enabled bool) *LoopManager {
	return NewLoopManagerWithBackendAndConfig(db, enabled, nil, ManagerConfig{})
}

// NewLoopManagerWithBackend creates a new tool loop manager with an optional isolation backend.
func NewLoopManagerWithBackend(db *sqlx.DB, enabled bool, backend isolation.Backend) *LoopManager {
	return NewLoopManagerWithBackendAndConfig(db, enabled, backend, ManagerConfig{})
}

func NewLoopManagerWithBackendAndConfig(db *sqlx.DB, enabled bool, backend isolation.Backend, managerCfg ManagerConfig) *LoopManager {
	if db == nil || !enabled {
		return &LoopManager{enabled: false}
	}

	registry := executor.NewRegistry()
	registry.RegisterExecutor(executor.NewWebhookExecutor())
	registry.RegisterExecutor(executor.NewProxyExecutor())

	var isolatedExec *executor.IsolatedExecutor
	if backend != nil {
		isolatedExec = executor.NewIsolatedExecutor(backend)
		registry.RegisterExecutor(isolatedExec)
		logger.Info("isolated function executor registered")
	}

	fnInvoker := functioninvoker.New(db, registry, functioninvoker.Config{
		MaxConcurrentPerTenant: managerCfg.MaxConcurrentPerTenant,
	})
	handler := NewHandler(fnInvoker, DefaultConfig())

	return &LoopManager{
		handler:          handler,
		invoker:          fnInvoker,
		isolatedExecutor: isolatedExec,
		enabled:          enabled,
	}
}

// StartIsolationBackend starts the isolation backend if configured.
func (m *LoopManager) StartIsolationBackend(ctx context.Context) error {
	m.mu.RLock()
	isolatedExecutor := m.isolatedExecutor
	m.mu.RUnlock()
	if isolatedExecutor != nil {
		return isolatedExecutor.Start(ctx)
	}
	return nil
}

// StopIsolationBackend stops the isolation backend if configured.
func (m *LoopManager) StopIsolationBackend(ctx context.Context) error {
	m.mu.RLock()
	isolatedExecutor := m.isolatedExecutor
	m.mu.RUnlock()
	if isolatedExecutor != nil {
		return isolatedExecutor.Stop(ctx)
	}
	return nil
}

// IsolationStats returns statistics from the isolation backend.
func (m *LoopManager) IsolationStats() isolation.BackendStats {
	m.mu.RLock()
	isolatedExecutor := m.isolatedExecutor
	m.mu.RUnlock()
	if isolatedExecutor != nil {
		return isolatedExecutor.Stats()
	}
	return isolation.BackendStats{}
}

// HasIsolationBackend returns whether an isolation backend is configured and available.
func (m *LoopManager) HasIsolationBackend() bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.isolatedExecutor != nil
}

// SetIsolationBackend starts and publishes an isolation backend after construction.
func (m *LoopManager) SetIsolationBackend(ctx context.Context, backend isolation.Backend) error {
	if backend == nil {
		return fmt.Errorf("isolation backend is nil")
	}
	m.bindMu.Lock()
	defer m.bindMu.Unlock()
	m.mu.RLock()
	if !m.enabled || m.handler == nil {
		m.mu.RUnlock()
		return fmt.Errorf("tool loop manager is disabled")
	}
	if m.isolatedExecutor != nil {
		m.mu.RUnlock()
		return fmt.Errorf("isolation backend is already configured")
	}
	fnInvoker := m.invoker
	m.mu.RUnlock()
	isolatedExecutor := executor.NewIsolatedExecutor(backend)
	if err := isolatedExecutor.Start(ctx); err != nil {
		return err
	}
	m.mu.Lock()
	fnInvoker.RegisterExecutor(isolatedExecutor)
	m.isolatedExecutor = isolatedExecutor
	m.mu.Unlock()
	return nil
}

func (m *LoopManager) Invoker() *functioninvoker.Invoker {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.invoker
}

// IsolationBackendName returns the generic backend name and optional sandbox target.
func (m *LoopManager) IsolationBackendName() (string, string) {
	if m == nil {
		return "", ""
	}
	m.mu.RLock()
	isolatedExecutor := m.isolatedExecutor
	m.mu.RUnlock()
	if isolatedExecutor == nil {
		return "", ""
	}
	name := isolatedExecutor.BackendName()
	target := ""
	if provider, ok := isolatedExecutor.Backend().(interface{ SandboxBackendName() string }); ok {
		target = provider.SandboxBackendName()
	}
	return name, target
}

// IsEnabled returns whether the tool loop is enabled.
func (m *LoopManager) IsEnabled() bool {
	return m.enabled && m.handler != nil
}

// ShouldExecuteToolLoop checks if the response requires tool execution.
func (m *LoopManager) ShouldExecuteToolLoop(response *gateway.ChatCompletionResponse) bool {
	if !m.IsEnabled() || response == nil || len(response.Choices) == 0 {
		return false
	}

	choice := response.Choices[0]

	// Check finish reason
	if choice.FinishReason == "tool_calls" || choice.FinishReason == "tool_use" {
		return true
	}

	// Check if message has tool calls
	if len(choice.Message.ToolCalls) > 0 {
		return true
	}

	return false
}

// CanExecuteToolLoop is the ownership gate for a model reply on the gateway's
// client-facing APIs (/v1/chat/completions, /v1/responses, and /v1/messages
// through chat). It reports whether the gateway, and not the client, runs the
// reply's tool calls. Every handler that serves a client's own request must
// pass this before ExecuteToolLoop; a false answer means the reply goes back
// to the client as the provider produced it, with no tool executed and no
// further upstream call.
//
// A call is gateway-owned when its name resolves, through the same lookup the
// executor uses, to an enabled function registered by the request's tenant.
// tenantID must be the authenticated request scope: ownership is never taken
// from the request body, and a lookup never leaves that tenant, so another
// tenant's function of the same name is simply not found and the call stays
// the client's.
//
// Name collisions: the gateway does not add registered functions to the tool
// list on these APIs. The client declares the tool, by the function's name,
// and that match is what asks the gateway to run it (see
// docs/isolated-functions/deploy-isolated-functions.md, "Test via Chat
// Completion"). So when a declared tool has the name of one of the tenant's
// enabled functions, the gateway owns the call. A client that wants to run
// such a tool itself has to use another name or disable the function.
//
// Mixed replies: the answer covers the whole reply. If any call is not
// gateway-owned, nothing executes and every call is returned. Neither API can
// carry a half-executed turn (the model's next turn needs a result for every
// call, and the client cannot be handed only some of them), and running a
// function for a turn the client may still discard is a side effect nobody
// asked for.
//
// Fail safe: an empty tenant, a non-function call, a disabled function, or a
// lookup that fails for any reason answers false. A lookup failure other than
// "no such function" is logged at warn, without the call's name or arguments.
func (m *LoopManager) CanExecuteToolLoop(ctx context.Context, tenantID string, response *gateway.ChatCompletionResponse) bool {
	if tenantID == "" || !m.ShouldExecuteToolLoop(response) {
		return false
	}
	found := false
	for _, choice := range response.Choices {
		for _, call := range choice.Message.ToolCalls {
			found = true
			if call.Type != "" && call.Type != "function" {
				return false
			}
			fn, err := m.invoker.Lookup(ctx, functioninvoker.Request{
				TenantID:     tenantID,
				FunctionName: call.Function.Name,
				Source:       functioninvoker.SourceTool,
			})
			if err != nil {
				if !errors.Is(err, functioninvoker.ErrFunctionNotFound) && !errors.Is(err, functioninvoker.ErrFunctionDisabled) {
					logger.WithFields(
						"tenant_id", tenantID,
						"error", err.Error(),
					).Warn("tool loop: function ownership lookup failed; returning tool calls to the client")
				}
				return false
			}
			if !ownedByTenant(fn, tenantID) {
				return false
			}
		}
	}
	return found
}

// ownedByTenant reports whether fn, as the lookup returned it for tenantID,
// is that tenant's to run. The row must carry the request's tenant id even
// though the lookup already filtered on it, so a lookup that ever widened
// could not hand one tenant another's function.
func ownedByTenant(fn *functionsquery.FunctionReadModel, tenantID string) bool {
	return fn != nil && fn.Enabled && functioninvoker.SameTenant(fn.TenantID, tenantID)
}

// ExtractToolCalls extracts tool calls from a chat completion response.
func (m *LoopManager) ExtractToolCalls(response *gateway.ChatCompletionResponse) []ToolCallMessage {
	if response == nil || len(response.Choices) == 0 {
		return nil
	}

	choice := response.Choices[0]
	if len(choice.Message.ToolCalls) == 0 {
		return nil
	}

	toolCalls := make([]ToolCallMessage, len(choice.Message.ToolCalls))
	for i, tc := range choice.Message.ToolCalls {
		toolCalls[i] = ToolCallMessage{
			ID:   tc.ID,
			Type: tc.Type,
			Function: ToolCallFunction{
				Name:      tc.Function.Name,
				Arguments: tc.Function.Arguments,
			},
		}
	}

	return toolCalls
}

// ExecuteToolLoop runs the tool execution loop.
// Returns updated messages to append to the conversation and continue with the LLM.
//
// It executes every tool call in the reply and turns a name it cannot resolve
// into an error result for the model. That is right for callers that built
// the offered tool list themselves (the agent runtime, workflow nodes), where
// every call is the gateway's to answer. A handler serving a client's own
// request must check CanExecuteToolLoop first: there a call may be to a tool
// the client declared and runs itself.
func (m *LoopManager) ExecuteToolLoop(
	ctx context.Context,
	execCtx *ExecutionContext,
	response *gateway.ChatCompletionResponse,
) ([]gateway.Message, error) {
	if retention.Enabled(ctx) || !m.IsEnabled() {
		return nil, nil
	}

	toolCalls := m.ExtractToolCalls(response)
	if len(toolCalls) == 0 {
		return nil, nil
	}

	logger.WithFields(
		"request_id", execCtx.RequestID,
		"tenant_id", execCtx.TenantID,
		"tool_call_count", len(toolCalls),
		"correlation_id", execCtx.CorrelationID,
	).Info("executing tool loop")

	// Execute tool calls
	results, err := m.handler.ExecuteToolCalls(ctx, execCtx, toolCalls)
	if err != nil {
		logger.WithFields(
			"error", err.Error(),
			"correlation_id", execCtx.CorrelationID,
		).Error("tool loop execution failed")
		// Continue with error results in messages
	}

	// Build messages to append:
	// 1. The assistant message with tool_calls
	// 2. Tool result messages for each tool call

	messages := make([]gateway.Message, 0, len(results)+1)

	// Add assistant message with tool calls
	assistantMsg := gateway.Message{
		Role:      gateway.RoleAssistant,
		ToolCalls: response.Choices[0].Message.ToolCalls,
	}
	// Copy content if any
	if len(response.Choices[0].Message.Content) > 0 {
		assistantMsg.Content = response.Choices[0].Message.Content
	}
	messages = append(messages, assistantMsg)

	// Add tool result messages
	for _, result := range results {
		toolMsg := gateway.Message{
			Role:       gateway.RoleTool,
			ToolCallID: result.ToolCallID,
			Content: []gateway.ContentPart{
				{
					Type: "text",
					Text: stringPtr(result.Content),
				},
			},
		}
		messages = append(messages, toolMsg)
	}

	return messages, nil
}

// BuildToolDefinitions builds tool definitions from registered functions for a tenant.
func (m *LoopManager) BuildToolDefinitions(ctx context.Context, tenantID string, functionNames []string) ([]gateway.ToolDefinition, error) {
	if retention.Enabled(ctx) || !m.IsEnabled() {
		return nil, nil
	}

	tools := make([]gateway.ToolDefinition, 0, len(functionNames))

	for _, name := range functionNames {
		fn, err := m.invoker.Lookup(ctx, functioninvoker.Request{
			TenantID:     tenantID,
			FunctionName: name,
			Source:       functioninvoker.SourceTool,
		})
		if err != nil {
			logger.WithFields(
				"function_name", name,
				"tenant_id", tenantID,
				"error", err.Error(),
			).Warn("failed to lookup function for tool definition")
			continue
		}

		// Parse parameters JSON schema
		var params map[string]interface{}
		if len(fn.Parameters) > 0 {
			json.Unmarshal(fn.Parameters, &params)
		}

		description := ""
		if fn.Description.Valid {
			description = fn.Description.String
		}

		tool := gateway.ToolDefinition{
			Type: "function",
			Function: gateway.ToolFunctionDef{
				Name:        fn.Name,
				Description: description,
				Parameters:  params,
			},
		}
		tools = append(tools, tool)
	}

	return tools, nil
}

// ListEnabledFunctionNames returns all enabled function names for a tenant.
// Used by the workflow engine to auto-discover available tools.
func (m *LoopManager) ListEnabledFunctionNames(ctx context.Context, tenantID string) ([]string, error) {
	if retention.Enabled(ctx) || !m.IsEnabled() {
		return nil, nil
	}
	return m.invoker.ListEnabledFunctionNames(ctx, tenantID, functioninvoker.SourceTool)
}

// Helper to create string pointer
func stringPtr(s string) *string {
	return &s
}
