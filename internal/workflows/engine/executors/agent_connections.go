package executors

import (
	"fmt"
	"maps"
	"strings"

	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

// Project only explicitly supported connector fields. Never merge arbitrary
// attachment configuration into a saved agent or its runtime permissions.
func connectedAgent(n *engine.GraphNode, ec *engine.ExecutionContext) (*engine.GraphNode, error) {
	node := *n
	node.Config = maps.Clone(n.Config)
	if node.Config == nil {
		node.Config = map[string]any{}
	}
	a := n.Agent
	if a.Model != nil {
		model := strings.TrimSpace(a.Model.GetConfigString("model"))
		if model == "" {
			return nil, fmt.Errorf("select a model for the connected chat model")
		}
		if n.GetConfigBool("useInline") || n.GetConfigString("agentId") == "" {
			inline := map[string]any{}
			if old, ok := n.Config["inlineAgent"].(map[string]any); ok {
				maps.Copy(inline, old)
			}
			inline["model"] = model
			node.Config["inlineAgent"] = inline
		}
		ec.SetNodeData("model_node", a.Model.ID)
	}
	if a.Fallback != nil {
		if strings.TrimSpace(a.Fallback.GetConfigString("model")) == "" {
			return nil, fmt.Errorf("select the connected fallback model")
		}
		ec.SetNodeData("fallback_node", a.Fallback.ID)
	}
	if m := a.Memory; m != nil {
		ec.SetNodeData("memory_node", m.ID)
		switch m.GetConfigString("mode") {
		case "history":
			if n.GetConfigString("contextMode") != "" && n.GetConfigString("contextMode") != "inherit" {
				return nil, fmt.Errorf("conversation memory needs inherited context")
			}
			if m.GetConfigInt("turns") < 1 || m.GetConfigInt("turns") > 50 || float64(m.GetConfigInt("turns")) != m.GetConfigFloat("turns") {
				return nil, fmt.Errorf("choose 1 to 50 conversation turns")
			}
			node.Config["memoryEnabled"] = false
		case "vector":
			if strings.TrimSpace(m.GetConfigString("collection")) == "" || m.GetConfigInt("topK") < 1 || m.GetConfigInt("topK") > 50 || float64(m.GetConfigInt("topK")) != m.GetConfigFloat("topK") || m.GetConfigFloat("minScore") < 0 || m.GetConfigFloat("minScore") > 1 {
				return nil, fmt.Errorf("choose a collection, a result count from 1 to 50 and a score from 0 to 1")
			}
			node.Config["memoryEnabled"] = true
			node.Config["memoryCollection"] = m.GetConfigString("collection")
			node.Config["memoryTopK"] = m.GetConfigInt("topK")
			node.Config["memoryMinScore"] = m.GetConfigFloat("minScore")
			node.Config["memoryStoreResponses"] = m.GetConfigBool("storeResponses")
		default:
			return nil, fmt.Errorf("choose a connected memory type")
		}
	}
	if a.Output != nil {
		ec.SetNodeData("output_node", a.Output.ID)
	}
	if len(a.Skills) > 0 {
		ids := make([]string, 0, len(a.Skills))
		for _, s := range a.Skills {
			ids = append(ids, s.ID)
		}
		ec.SetNodeData("skill_nodes", strings.Join(ids, ","))
	}
	return &node, nil
}

func agentFallback(a engine.AgentConnections, def *agentConfig) (*agentrt.FallbackConfig, error) {
	if a.Fallback == nil {
		return agentrt.ParseFallbackConfig(def.RuntimeConfig), nil
	}
	model := strings.TrimSpace(a.Fallback.GetConfigString("model"))
	attempts := a.Fallback.GetConfigInt("attempts")
	if a.Fallback.Config["attempts"] == nil {
		attempts = 1
	}
	if model == "" || model == def.Model || attempts < 1 || attempts > 3 || (a.Fallback.Config["attempts"] != nil && float64(attempts) != a.Fallback.GetConfigFloat("attempts")) {
		return nil, fmt.Errorf("choose a different fallback model with 1 to 3 attempts")
	}
	return &agentrt.FallbackConfig{Enabled: true, Models: []string{model}, MaxAttempts: attempts, BackoffMs: 250}, nil
}

// Keep system instructions and the last N complete user turns. Never send
// just the tool-result suffix of a truncated older turn.
func conversationWindow(messages []gw.Message, turns int) []gw.Message {
	if turns <= 0 {
		return messages
	}
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role != gw.RoleUser {
			continue
		}
		turns--
		if turns != 0 {
			continue
		}
		out := make([]gw.Message, 0, len(messages)-i+1)
		for _, msg := range messages[:i] {
			if msg.Role == gw.RoleSystem {
				out = append(out, msg)
			}
		}
		return append(out, messages[i:]...)
	}
	return messages
}
