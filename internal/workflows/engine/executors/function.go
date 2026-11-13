package executors

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/functions/executor"
	functioninvoker "github.com/everstacklabs/everstack/internal/functions/invoker"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
	"github.com/google/uuid"
)

type FunctionExecutor struct {
	Invoker *functioninvoker.Invoker
}

func (e *FunctionExecutor) NodeType() string { return "function" }

func (e *FunctionExecutor) Execute(ctx context.Context, node *engine.GraphNode, ec *engine.ExecutionContext) engine.NodeResult {
	functionID := node.GetConfigString("functionId")
	if functionID == "" {
		return engine.NodeResult{Error: fmt.Errorf("function node has no functionId configured")}
	}
	tenantID := contextkeys.GetTenantID(ctx)
	if tenantID == "" {
		return engine.NodeResult{Error: fmt.Errorf("function execution requires tenant context")}
	}
	if ec == nil || ec.TenantID == "" || ec.TenantID != tenantID {
		return engine.NodeResult{Error: fmt.Errorf("workflow tenant context is missing or inconsistent")}
	}
	if e.Invoker == nil {
		return engine.NodeResult{Error: fmt.Errorf("function invocation is unavailable")}
	}

	args := e.buildArguments(node, ec)
	requestID := ec.ExecutionID
	if requestID == "" {
		requestID = uuid.NewString()
	}
	callCtx := ctx
	cancel := func() {}
	if timeoutMs := node.GetConfigInt("timeoutMs"); timeoutMs > 0 {
		callCtx, cancel = context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond+10*time.Second)
	}
	defer cancel()

	logger.WithFields(
		"function_id", functionID,
		"tenant_id", tenantID,
	).Debug("function executor: executing function")

	invocation, err := e.Invoker.Invoke(callCtx, functioninvoker.Request{
		TenantID:      tenantID,
		FunctionID:    functionID,
		Arguments:     args,
		Source:        functioninvoker.SourceWorkflow,
		RequestID:     requestID,
		CorrelationID: ec.CorrelationID,
	})
	if err != nil {
		logger.WithFields(
			"function_id", functionID,
			"error", err.Error(),
		).Error("function executor: execution failed")
		return engine.NodeResult{Error: fmt.Errorf("function execution failed: %w", err)}
	}
	if invocation == nil || invocation.Function == nil || invocation.ToolResult == nil {
		return engine.NodeResult{Error: fmt.Errorf("function invocation returned no result")}
	}

	fn := invocation.Function
	result := invocation.ToolResult
	if !result.Success {
		logger.WithFields(
			"function_id", functionID,
			"error", result.Error,
		).Warn("function executor: function returned error")
		return engine.NodeResult{Error: fmt.Errorf("function %s returned error: %s", fn.Name, result.Error)}
	}

	ec.SetVariable("function_name", fn.Name)
	ec.SetVariable("function_id", fn.ID)
	ec.SetVariable("function_mode", fn.Mode)
	ec.SetVariable("function_result", result.Content)
	ec.SetVariable("function_duration_ms", result.DurationMs)
	ec.SetVariable("function_result_text", executor.FormatToolResult(result))

	ec.SetNodeData("function_name", fn.Name)
	ec.SetNodeData("success", "true")
	preview := fmt.Sprintf("%v", result.Content)
	if len(preview) > 200 {
		preview = preview[:200]
	}
	ec.SetNodeData("result_preview", preview)

	logger.WithFields(
		"function_id", functionID,
		"function_name", fn.Name,
		"duration_ms", result.DurationMs,
	).Debug("function executor: execution completed")

	return engine.NodeResult{
		NextHandle: "out",
		Output: map[string]interface{}{
			"function_name": fn.Name,
			"function_id":   fn.ID,
			"success":       true,
			"result":        result.Content,
			"duration_ms":   result.DurationMs,
		},
	}
}

func (e *FunctionExecutor) buildArguments(node *engine.GraphNode, ec *engine.ExecutionContext) map[string]interface{} {
	args := make(map[string]interface{})
	if node.Config != nil {
		if mappingsRaw, ok := node.Config["parameterMappings"]; ok {
			if mappings, ok := mappingsRaw.(map[string]interface{}); ok {
				for paramName, sourceRaw := range mappings {
					source, ok := sourceRaw.(string)
					if !ok {
						continue
					}
					args[paramName] = resolveParameterSource(source, ec)
				}
			}
		}
	}
	if _, exists := args["messages"]; !exists {
		if query := extractUserQuery(ec); query != "" {
			args["input"] = query
		}
	}
	return args
}

func resolveParameterSource(source string, ec *engine.ExecutionContext) interface{} {
	switch source {
	case "$messages.last":
		return extractUserQuery(ec)
	case "$messages.all":
		return ec.Messages
	case "$auth.token":
		return ec.AuthToken
	case "$provider":
		return ec.ResolvedProvider
	case "$model":
		return ec.ResolvedModel
	default:
		if strings.HasPrefix(source, "$") && ec.Ledger != nil {
			resolved := ec.Ledger.Resolve(source, ec)
			if resolved != source {
				return resolved
			}
		}
		if len(source) > 5 && source[:5] == "$var." {
			if value, ok := ec.GetVariable(source[5:]); ok {
				return value
			}
		}
		return source
	}
}
