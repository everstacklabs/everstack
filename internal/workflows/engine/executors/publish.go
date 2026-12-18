package executors

import (
	"fmt"
	"slices"
	"strings"

	"github.com/everstacklabs/everstack/internal/workflows/contract"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

// ValidateForPublish checks the locked draft without contacting a provider,
// resolving credentials, running an action or reading a user's pinned data.
// Disconnected scratch nodes are allowed. Runtime checks still apply to
// dynamic input, saved agent policies, permissions and resource availability.
func ValidateForPublish(graph *engine.Graph) error {
	start := graph.Nodes[graph.StartID]
	if start == nil {
		return fmt.Errorf("add a Start step")
	}
	ec := engine.NewExecutionContext()
	skills, err := skillLibrary(start.Config)
	if err != nil {
		return err
	}
	ec.Skills = skills
	if defaults, ok := start.Config["variables"].(map[string]any); ok {
		for name := range defaults {
			if err := contract.ValidateVariableName(name); err != nil {
				return err
			}
		}
	} else if start.Config["variables"] != nil {
		return fmt.Errorf("workflow variables must be an object")
	}

	seen, active := map[string]bool{}, map[string]bool{}
	reachedResponse := false
	var visit func(*engine.GraphNode) error
	visit = func(n *engine.GraphNode) error {
		label := n.Label
		if label == "" {
			label = n.ID
		}
		if active[n.ID] {
			return fmt.Errorf("cycle at %q, use a bounded child workflow instead", label)
		}
		if seen[n.ID] {
			return nil
		}
		active[n.ID], seen[n.ID] = true, true
		defer delete(active, n.ID)
		if n.Type == "response" {
			reachedResponse = true
			return nil
		}
		if err := validateStep(n, ec); err != nil {
			return fmt.Errorf("%s: %w", label, err)
		}
		if n.Type == "stop" {
			return nil
		}
		outputs, err := contract.OutputHandles(n.Type, n.Config)
		if err != nil {
			return fmt.Errorf("%s: %w", label, err)
		}
		handles := make(map[string]bool, len(n.OutEdges))
		for _, edge := range n.OutEdges {
			handle := edge.SourceHandle
			if handle == "" {
				handle = "out"
			}
			if !slices.Contains(outputs, handle) {
				return fmt.Errorf("%s: reconnect the unknown output %q", label, handle)
			}
			if handles[handle] {
				return fmt.Errorf("%s: connect only one step to %q", label, handle)
			}
			handles[handle] = true
			next := graph.Nodes[edge.Target]
			if next == nil {
				return fmt.Errorf("%s: missing target for %q", label, handle)
			}
			if err := visit(next); err != nil {
				return err
			}
		}
		// Legacy workflows may end a path implicitly (for example a cache
		// hit). The new Switch and error routes always need explicit targets.
		if n.Type == "switch" || n.GetConfigString("onError") == "branch" {
			if n.GetConfigString("onError") == "branch" && !contract.CanRouteError(n.Type) {
				return fmt.Errorf("%s: this step cannot route errors", label)
			}
			for _, output := range outputs {
				if !handles[output] {
					return fmt.Errorf("%s: connect the %s output", label, output)
				}
			}
		}
		return nil
	}
	if err := visit(start); err != nil {
		return err
	}
	if !reachedResponse {
		return fmt.Errorf("connect a path from Start to Response")
	}
	return nil
}

func validateStep(n *engine.GraphNode, ec *engine.ExecutionContext) error {
	switch n.Type {
	case "agent":
		return validateAgent(n, ec)
	case "httpRequest", "webhook":
		if _, err := readCredential(n); err != nil {
			return err
		}
	case "workspace":
		if n.GetConfigString("action") == "" {
			return fmt.Errorf("choose a workspace action")
		}
	case "mcpTool":
		if n.GetConfigString("serverId") == "" || n.GetConfigString("toolName") == "" {
			return fmt.Errorf("choose a connected MCP tool")
		}
	case "subWorkflow":
		if n.GetConfigString("workflowId") == "" {
			return fmt.Errorf("choose a published workflow")
		}
	case "wait":
		if seconds := n.GetConfigFloat("seconds"); seconds < 0.01 || seconds > 60 {
			return fmt.Errorf("choose a delay from 0.01 to 60 seconds")
		}
	case "setFields":
		fields, _ := n.Config["fields"].(map[string]any)
		if len(fields) == 0 {
			return fmt.Errorf("add a field")
		}
		for name := range fields {
			if err := contract.ValidateVariableName(name); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateAgent(n *engine.GraphNode, ec *engine.ExecutionContext) error {
	ec.ClearNodeData()
	projected, err := connectedAgent(n, ec)
	if err != nil {
		return err
	}
	if _, err = n.AgentOutputParser(); err != nil {
		return err
	}
	e := &AgentExecutor{}
	def := &agentConfig{ID: strings.TrimSpace(n.GetConfigString("agentId"))}
	if def.ID == "" || n.GetConfigBool("useInline") {
		def, err = e.parseInlineAgent(projected.Config["inlineAgent"])
		if err != nil {
			return err
		}
	}
	if n.Agent.Model != nil {
		def.Model = strings.TrimSpace(n.Agent.Model.GetConfigString("model"))
	}
	if _, err = agentFallback(n.Agent, def); err != nil {
		return err
	}
	if _, err = resolveAgentSkills(n, ec, def); err != nil {
		return err
	}
	_, err = e.connectedTools(n, ec, def)
	return err
}
