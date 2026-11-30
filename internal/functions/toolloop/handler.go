// Package toolloop provides the tool execution loop for LLM conversations.
package toolloop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/everstacklabs/everstack/internal/functions/executor"
	functioninvoker "github.com/everstacklabs/everstack/internal/functions/invoker"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/google/uuid"
)

// MaxToolIterations is the maximum number of tool call iterations allowed.
const MaxToolIterations = 10

// Handler manages the tool execution loop.
type Handler struct {
	invoker         *functioninvoker.Invoker
	maxIterations   int
	parallelExecute bool
}

// Config holds handler configuration.
type Config struct {
	MaxIterations   int
	ParallelExecute bool
}

// DefaultConfig returns the default handler configuration.
func DefaultConfig() Config {
	return Config{
		MaxIterations:   MaxToolIterations,
		ParallelExecute: true,
	}
}

// NewHandler creates a new tool loop handler.
func NewHandler(invoker *functioninvoker.Invoker, cfg Config) *Handler {
	maxIter := cfg.MaxIterations
	if maxIter <= 0 {
		maxIter = MaxToolIterations
	}

	return &Handler{
		invoker:         invoker,
		maxIterations:   maxIter,
		parallelExecute: cfg.ParallelExecute,
	}
}

// ToolCallMessage represents a tool call from an LLM response.
type ToolCallMessage struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"` // "function"
	Function ToolCallFunction `json:"function"`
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

// errInvalidToolArguments is returned for a call whose arguments do not parse.
// It deliberately says nothing about them.
var errInvalidToolArguments = errors.New("tool call arguments are not valid JSON")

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
	errorResult := func(err string) ToolResultMessage {
		return ToolResultMessage{
			Role:       "tool",
			ToolCallID: toolCall.ID,
			Content:    toolErrorContent(err),
		}
	}

	result, err := h.invoker.Invoke(ctx, functioninvoker.Request{
		TenantID:      execCtx.TenantID,
		UserID:        execCtx.UserID,
		FunctionName:  toolCall.Function.Name,
		Arguments:     toolCall.Function.Arguments,
		Source:        functioninvoker.SourceTool,
		RequestID:     execCtx.RequestID,
		CorrelationID: execCtx.CorrelationID,
		TraceID:       execCtx.TraceID,
		ToolCallID:    toolCall.ID,
	})
	if errors.Is(err, functioninvoker.ErrFunctionNotFound) || errors.Is(err, functioninvoker.ErrFunctionDisabled) || errors.Is(err, functioninvoker.ErrFunctionLookup) {
		logger.WithFields(
			"function_name", toolCall.Function.Name,
			"tenant_id", execCtx.TenantID,
			"error", err.Error(),
			"correlation_id", execCtx.CorrelationID,
		).Warn("function not found")
		return errorResult(fmt.Sprintf("function '%s' not found or not enabled", toolCall.Function.Name)), err
	}
	if errors.Is(err, functioninvoker.ErrInvalidArguments) {
		// Neither the arguments nor the parse error are logged: the error
		// quotes the start of the arguments, which are the caller's data.
		logger.WithFields(
			"function_name", toolCall.Function.Name,
			"arguments_bytes", len(toolCall.Function.Arguments),
			"correlation_id", execCtx.CorrelationID,
		).Warn("failed to parse tool call arguments")
		// The model is told what was wrong with its arguments; the caller,
		// which logs the error it gets, is not handed them.
		return errorResult(fmt.Sprintf("invalid arguments: %v", err)), errInvalidToolArguments
	}
	if err != nil {
		logger.WithFields(
			"function_name", toolCall.Function.Name,
			"tenant_id", execCtx.TenantID,
			"error", err.Error(),
			"correlation_id", execCtx.CorrelationID,
		).Warn("function invocation failed")
		return errorResult("function execution failed"), err
	}
	if result == nil || result.ToolResult == nil {
		return errorResult("function execution failed"), errors.New("function invocation returned no result")
	}
	if !result.ToolResult.Success {
		errMsg := "execution failed"
		if result.ToolResult.Error != "" {
			errMsg = result.ToolResult.Error
		}
		return errorResult(errMsg), result.ExecutionError
	}

	content := executor.FormatToolResult(result.ToolResult)

	return ToolResultMessage{
		Role:       "tool",
		ToolCallID: toolCall.ID,
		Content:    content,
	}, nil
}

// HasToolCalls checks if the response contains tool calls.
func HasToolCalls(finishReason string, toolCalls []ToolCallMessage) bool {
	return finishReason == "tool_calls" || finishReason == "tool_use" || len(toolCalls) > 0
}

// GenerateToolCallID generates a unique tool call ID.
func GenerateToolCallID() string {
	return "call_" + uuid.New().String()[:8]
}

// toolErrorContent is the tool result the model is given for a call that
// failed: {"error": message} as JSON, whatever the message contains. It used
// to be formatted by hand, so a message with a quote, a backslash or a
// newline gave the model invalid JSON.
func toolErrorContent(message string) string {
	out, err := json.Marshal(map[string]string{"error": message})
	if err != nil {
		return `{"error":"tool call failed"}`
	}
	return string(out)
}
