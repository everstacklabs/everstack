package contract

import (
	"fmt"
	"strings"
)

// Pinnable describes which actions may be substituted. Auth, routing, cache checks
// and guardrails cannot be bypassed with a pin.
func Pinnable(kind string) bool {
	switch kind {
	case "httpRequest", "webhook", "notify", "function", "provider", "agent", "memory",
		"mcpTool", "subWorkflow", "workspace", "agentTool", "stt", "tts", "voiceClone":
		return true
	}
	return false
}

func IsAgentResource(kind string) bool {
	switch kind {
	case "agentModel", "agentMemory", "agentTool", "agentSkill", "agentOutput":
		return true
	}
	return false
}

// AgentPort returns the compatible attachment and its maximum cardinality.
// Unknown handles never accept an attachment.
func AgentPort(handle string) (kind string, capacity int) {
	switch handle {
	case "ai:model", "ai:fallback":
		return "agentModel", 1
	case "ai:memory":
		return "agentMemory", 1
	case "ai:tool":
		return "agentTool", 32
	case "ai:skill":
		return "agentSkill", 32
	case "ai:output":
		return "agentOutput", 1
	}
	return "", 0
}

// CanRouteError names steps allowed to send a recoverable failure to another step.
func CanRouteError(kind string) bool {
	switch kind {
	case "agent", "httpRequest", "webhook", "function", "notify", "memory", "mcpTool", "subWorkflow", "workspace", "setFields", "merge", "items":
		return true
	}
	return false
}

// OutputHandles describes the control-flow ports for an instance. Agent
// resources are independent of control flow and have no execution output.
// Cases are returned in evaluation order followed by the fallback.
func OutputHandles(kind string, config map[string]any) ([]string, error) {
	switch kind {
	case "response", "stop":
		return nil, nil
	case "cache":
		return []string{"hit", "miss"}, nil
	case "inputGuardrails", "outputGuardrails":
		return []string{"pass", "block"}, nil
	case "ifElse":
		return []string{"true", "false"}, nil
	case "state":
		if config["operation"] == "detect_change" {
			return []string{"changed", "unchanged"}, nil
		}
	case "switch":
		cases, _ := config["cases"].([]any)
		if len(cases) == 0 || len(cases) > 8 {
			return nil, fmt.Errorf("switch requires between 1 and 8 conditions")
		}
		ids := make([]string, 0, len(cases)+1)
		seen := map[string]bool{"fallback": true}
		for i, raw := range cases {
			rule, _ := raw.(map[string]any)
			id, _ := rule["id"].(string)
			if strings.TrimSpace(id) == "" || strings.HasPrefix(id, "ai:") || seen[id] {
				return nil, fmt.Errorf("case %d requires a unique output", i+1)
			}
			seen[id] = true
			ids = append(ids, id)
		}
		return append(ids, "fallback"), nil
	}
	if IsAgentResource(kind) {
		return nil, nil
	}
	if CanRouteError(kind) && config["onError"] == "branch" {
		return []string{"out", "error"}, nil
	}
	return []string{"out"}, nil
}
