package tools

import (
	"context"
	"fmt"

	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

// CheckTaskHandler handles the check_task synthetic tool call.
type CheckTaskHandler struct {
	TaskQueue agentrt.TaskQueue
}

// Name returns the tool name.
func (h *CheckTaskHandler) Name() string { return "check_task" }

// Definition returns the tool definition.
func (h *CheckTaskHandler) Definition() gw.ToolDefinition {
	return gw.ToolDefinition{
		Type: "function",
		Function: gw.ToolFunctionDef{
			Name:        "check_task",
			Description: "Check the status of a background task that was spawned asynchronously. Returns the current status and result if completed.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"task_id": map[string]interface{}{
						"type":        "string",
						"description": "The ID of the task to check.",
					},
				},
				"required": []string{"task_id"},
			},
		},
	}
}

// Execute checks the status of an async task.
func (h *CheckTaskHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	taskID, _ := args["task_id"].(string)
	if taskID == "" {
		return "", fmt.Errorf("task_id is required")
	}

	if h.TaskQueue == nil {
		return "Async task queue is not available.", nil
	}

	status, detail, err := h.TaskQueue.Status(ctx, taskID)
	if err != nil {
		return fmt.Sprintf("Task not found: %s", err.Error()), nil
	}

	switch status {
	case agentrt.TaskStatusPending:
		return fmt.Sprintf("Task %s is pending (waiting for an execution slot).", taskID), nil
	case agentrt.TaskStatusRunning:
		return fmt.Sprintf("Task %s is still running.", taskID), nil
	case agentrt.TaskStatusCompleted:
		if detail != "" {
			return fmt.Sprintf("Task %s completed.\nResult: %s", taskID, detail), nil
		}
		return fmt.Sprintf("Task %s completed (no output).", taskID), nil
	case agentrt.TaskStatusFailed:
		return fmt.Sprintf("Task %s failed: %s", taskID, detail), nil
	case agentrt.TaskStatusCancelled:
		return fmt.Sprintf("Task %s was cancelled.", taskID), nil
	default:
		return fmt.Sprintf("Task %s has unknown status: %s", taskID, status), nil
	}
}
