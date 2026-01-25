package toolloop

import (
	"context"
	"encoding/json"

	"github.com/jmoiron/sqlx"
	"github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// LoopManager manages the tool execution loop for chat completions.
type LoopManager struct {
	handler *Handler
	enabled bool
}

// NewLoopManager creates a new tool loop manager.
func NewLoopManager(db *sqlx.DB, enabled bool) *LoopManager {
	if db == nil || !enabled {
		return &LoopManager{enabled: false}
	}

	lookup := NewDBFunctionLookup(db)
	handler := NewHandler(lookup, DefaultConfig())

	return &LoopManager{
		handler: handler,
		enabled: enabled,
	}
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
func (m *LoopManager) ExecuteToolLoop(
	ctx context.Context,
	execCtx *ExecutionContext,
	response *gateway.ChatCompletionResponse,
) ([]gateway.Message, error) {
	if !m.IsEnabled() {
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
	if !m.IsEnabled() {
		return nil, nil
	}

	tools := make([]gateway.ToolDefinition, 0, len(functionNames))

	for _, name := range functionNames {
		fn, err := m.handler.functionLookup.GetFunctionByName(ctx, name, tenantID)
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

// Helper to create string pointer
func stringPtr(s string) *string {
	return &s
}
