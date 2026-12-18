package executors

import (
	"context"
	"fmt"
	"strings"

	"github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/workflows/contract"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

// StartExecutor handles the start node -- applies system prompt and input template.
type StartExecutor struct{}

func (e *StartExecutor) NodeType() string { return "start" }

func (e *StartExecutor) Execute(ctx context.Context, node *engine.GraphNode, ec *engine.ExecutionContext) engine.NodeResult {
	// Snapshot original messages before any modification
	ec.SnapshotOriginalMessages()
	skills, err := skillLibrary(node.Config)
	if err != nil {
		return engine.NodeResult{Error: err}
	}
	ec.Skills = skills
	ec.SetNodeData("skill_count", fmt.Sprint(len(skills)))

	// Defaults are part of the Start config, so existing version snapshots,
	// clones and trigger runs carry the exact same inputs.
	defaults, _ := node.Config["variables"].(map[string]any)
	for key, value := range defaults {
		if err := contract.ValidateVariableName(key); err != nil {
			return engine.NodeResult{Error: err}
		}
		ec.SetVariable(key, value)
	}
	if ec.Test != nil {
		for key, value := range ec.Test.Variables {
			if err := contract.ValidateVariableName(key); err != nil {
				return engine.NodeResult{Error: err}
			}
			ec.SetVariable(key, value)
		}
	}

	systemPrompt := interpolateVariables(node.GetConfigString("systemPrompt"), ec)
	inputTemplate := node.GetConfigString("inputTemplate")

	// Prepend system prompt if configured
	if systemPrompt != "" {
		textContent := systemPrompt
		systemMsg := gateway.Message{
			Role: gateway.RoleSystem,
			Content: []gateway.ContentPart{
				{Type: "text", Text: &textContent},
			},
		}
		// Insert system message at the beginning
		ec.Messages = append([]gateway.Message{systemMsg}, ec.Messages...)
	}

	// Apply input template to the last user message if configured
	if inputTemplate != "" && len(ec.Messages) > 0 {
		for i := len(ec.Messages) - 1; i >= 0; i-- {
			if ec.Messages[i].Role == gateway.RoleUser && len(ec.Messages[i].Content) > 0 {
				if ec.Messages[i].Content[0].Text != nil {
					templated := interpolateVariables(strings.ReplaceAll(inputTemplate, "{{input}}", "{{$input}}"), ec)
					ec.Messages[i].Content[0].Text = &templated
				}
				break
			}
		}
	}

	// Populate per-node execution data
	ec.SetNodeData("variable_count", fmt.Sprint(len(ec.Variables)))
	ec.SetNodeData("message_count", fmt.Sprintf("%d", len(ec.Messages)))

	output := map[string]interface{}{
		"message_count":      len(ec.Messages),
		"has_input_template": inputTemplate != "",
	}
	output["variable_count"] = len(ec.Variables)

	return engine.NodeResult{NextHandle: "out", Output: output}
}
