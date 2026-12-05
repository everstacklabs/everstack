package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	workflowscmd "github.com/everstacklabs/everstack/internal/commands/handlers/workflows"
	"github.com/everstacklabs/everstack/internal/cqrs"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/query"
	agentsquery "github.com/everstacklabs/everstack/internal/query/handlers/agents"
	workflowsquery "github.com/everstacklabs/everstack/internal/query/handlers/workflows"
)

var validNodeTypes = map[string]bool{
	"start": true, "response": true,
	"auth": true, "rateLimiter": true, "cache": true,
	"inputGuardrails": true, "outputGuardrails": true,
	"provider": true, "agent": true, "memory": true,
	"tts": true, "stt": true, "voiceClone": true,
	"router": true, "loadBalancer": true, "function": true,
	"httpRequest": true, "webhook": true, "ifElse": true,
	"state": true, "notify": true,
}

type workflowPosition struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type workflowNode struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Label    string           `json:"label"`
	Position workflowPosition `json:"position"`
	Config   interface{}      `json:"config"`
}

type workflowNodeStatus struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Label  string `json:"label"`
	Status string `json:"status"`
}

type workflowEdge struct {
	ID           string `json:"id"`
	Source       string `json:"source"`
	Target       string `json:"target"`
	SourceHandle string `json:"source_handle,omitempty"`
	TargetHandle string `json:"target_handle,omitempty"`
}

type parsedWorkflowDefinition struct {
	Nodes        []workflowNode
	NodeStatuses []workflowNodeStatus
	Edges        []workflowEdge
	NodesJSON    []byte
	EdgesJSON    []byte
}

func workflowDefinitionSchema() (map[string]interface{}, map[string]interface{}) {
	nodes := map[string]interface{}{
		"type": "array", "description": "Workflow nodes.",
		"items": map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"id":       map[string]interface{}{"type": "string"},
				"type":     map[string]interface{}{"type": "string", "description": "Node type."},
				"label":    map[string]interface{}{"type": "string"},
				"position": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"x": map[string]interface{}{"type": "number"}, "y": map[string]interface{}{"type": "number"}}},
				"config":   map[string]interface{}{"type": "object", "description": "Node-specific configuration."},
			},
			"required": []string{"id", "type"},
		},
	}
	edges := map[string]interface{}{
		"type": "array", "description": "Edges connecting nodes.",
		"items": map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"id":            map[string]interface{}{"type": "string"},
				"source":        map[string]interface{}{"type": "string"},
				"target":        map[string]interface{}{"type": "string"},
				"source_handle": map[string]interface{}{"type": "string", "description": "Source handle, such as out, changed, or unchanged."},
				"target_handle": map[string]interface{}{"type": "string", "description": "Target handle, usually in."},
			},
			"required": []string{"id", "source", "target"},
		},
	}
	return nodes, edges
}

func parseWorkflowDefinition(ctx context.Context, queryBus query.QueryBus, tenantID string, args map[string]interface{}, requireNodes bool) (*parsedWorkflowDefinition, error) {
	rawNodes, nodesPresent := args["nodes"].([]interface{})
	if requireNodes && (!nodesPresent || len(rawNodes) == 0) {
		return nil, fmt.Errorf("nodes array is required and must not be empty")
	}
	if nodesPresent && len(rawNodes) == 0 {
		return nil, fmt.Errorf("nodes array must not be empty")
	}
	rawEdges, edgesPresent := args["edges"].([]interface{})
	if _, supplied := args["edges"]; supplied && !edgesPresent {
		return nil, fmt.Errorf("edges must be an array")
	}

	parsed := &parsedWorkflowDefinition{}
	yOffset := 0.0
	for _, raw := range rawNodes {
		m, ok := raw.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("each node must be an object")
		}
		nodeID, _ := m["id"].(string)
		nodeType, _ := m["type"].(string)
		label, _ := m["label"].(string)
		if nodeID == "" || nodeType == "" {
			return nil, fmt.Errorf("each node requires id and type")
		}
		if !validNodeTypes[nodeType] {
			return nil, fmt.Errorf("invalid node type %q", nodeType)
		}
		if label == "" {
			label = nodeType
		}
		position := workflowPosition{X: 250, Y: yOffset}
		if pos, ok := m["position"].(map[string]interface{}); ok {
			if x, ok := pos["x"].(float64); ok {
				position.X = x
			}
			if y, ok := pos["y"].(float64); ok {
				position.Y = y
			}
		}
		yOffset += 150
		config := m["config"]
		if config == nil {
			config = map[string]interface{}{}
		}
		cfg, _ := config.(map[string]interface{})
		status := "ready"
		switch nodeType {
		case "provider":
			if cfg == nil || cfg["model"] == nil || cfg["model"] == "" {
				status = "needs_config"
			}
		case "agent":
			agentID, _ := cfg["agentId"].(string)
			if agentID == "" {
				status = "needs_config"
			} else if err := requireOwnedAgent(ctx, queryBus, tenantID, agentID); err != nil {
				return nil, err
			}
		case "function":
			if cfg == nil || cfg["functionId"] == nil || cfg["functionId"] == "" {
				status = "needs_config"
			}
		case "httpRequest":
			if cfg == nil || cfg["url"] == nil || cfg["url"] == "" {
				status = "needs_config"
			}
		case "webhook":
			if cfg == nil || cfg["url"] == nil || cfg["url"] == "" {
				status = "needs_config"
			}
		case "notify":
			if cfg == nil || cfg["target"] == nil || cfg["message"] == nil {
				status = "needs_config"
			}
		case "tts", "stt", "voiceClone":
			status = "needs_config"
		}
		parsed.Nodes = append(parsed.Nodes, workflowNode{ID: nodeID, Type: nodeType, Label: label, Position: position, Config: config})
		parsed.NodeStatuses = append(parsed.NodeStatuses, workflowNodeStatus{ID: nodeID, Type: nodeType, Label: label, Status: status})
	}

	for _, raw := range rawEdges {
		m, ok := raw.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("each edge must be an object")
		}
		id, _ := m["id"].(string)
		source, _ := m["source"].(string)
		target, _ := m["target"].(string)
		if id == "" || source == "" || target == "" {
			return nil, fmt.Errorf("each edge requires id, source, and target")
		}
		sourceHandle, _ := m["source_handle"].(string)
		targetHandle, _ := m["target_handle"].(string)
		if sourceHandle == "" {
			sourceHandle = "out"
		}
		if targetHandle == "" {
			targetHandle = "in"
		}
		parsed.Edges = append(parsed.Edges, workflowEdge{ID: id, Source: source, Target: target, SourceHandle: sourceHandle, TargetHandle: targetHandle})
	}
	var err error
	if nodesPresent {
		parsed.NodesJSON, err = json.Marshal(parsed.Nodes)
		if err != nil {
			return nil, fmt.Errorf("failed to serialize nodes: %w", err)
		}
	}
	if edgesPresent {
		parsed.EdgesJSON, err = json.Marshal(parsed.Edges)
		if err != nil {
			return nil, fmt.Errorf("failed to serialize edges: %w", err)
		}
	}
	return parsed, nil
}

func requireOwnedAgent(ctx context.Context, queryBus query.QueryBus, tenantID, agentID string) error {
	if queryBus == nil {
		return fmt.Errorf("cannot validate agent %q", agentID)
	}
	result, err := queryBus.Execute(ctx, agentsquery.NewGetAgentByIDQuery(agentID, tenantID))
	if err != nil {
		return fmt.Errorf("failed to validate agent: %w", err)
	}
	if response, ok := result.(*query.Response); ok {
		result = response.Data
	}
	agent, ok := result.(*agentsquery.AgentDefinitionReadModel)
	if !ok || agent == nil || agent.TenantID != tenantID {
		return fmt.Errorf("agent %q not found", agentID)
	}
	return nil
}

func queryWorkflow(ctx context.Context, queryBus query.QueryBus, workflowID, tenantID string) (*workflowsquery.WorkflowReadModel, error) {
	if queryBus == nil {
		return nil, nil
	}
	result, err := queryBus.Execute(ctx, workflowsquery.NewGetWorkflowByIDQuery(workflowID, tenantID))
	if err != nil {
		return nil, err
	}
	if response, ok := result.(*query.Response); ok {
		result = response.Data
	}
	workflow, _ := result.(*workflowsquery.WorkflowReadModel)
	return workflow, nil
}

func waitForWorkflow(ctx context.Context, queryBus query.QueryBus, workflowID, tenantID string, previousVersion int32, previousUpdatedAt string, timeout, interval time.Duration) (*workflowsquery.WorkflowReadModel, error) {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	if interval <= 0 {
		interval = 100 * time.Millisecond
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		workflow, err := queryWorkflow(ctx, queryBus, workflowID, tenantID)
		if err != nil {
			return nil, err
		}
		if workflow != nil && (previousUpdatedAt == "" || workflow.Version != previousVersion || workflow.UpdatedAt != previousUpdatedAt) {
			return workflow, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline.C:
			return nil, nil
		case <-ticker.C:
		}
	}
}

type CreateWorkflowHandler struct {
	TenantID     string
	AgentID      string
	UserID       string
	QueryBus     query.QueryBus
	ServerCtx    context.Context
	pollTimeout  time.Duration
	pollInterval time.Duration
}

func (h *CreateWorkflowHandler) Name() string { return "create_workflow" }

func (h *CreateWorkflowHandler) Definition() gw.ToolDefinition {
	nodes, edges := workflowDefinitionSchema()
	return gw.ToolDefinition{Type: "function", Function: gw.ToolFunctionDef{
		Name:        "create_workflow",
		Description: `Create a Studio workflow. Include exactly one start node and at least one response node. Node types include provider, agent, function, httpRequest, state, notify, ifElse, memory, and middleware nodes. state config: operation get|set|detect_change, key, value, normalize text|raw; detect_change leaves by source_handle changed or unchanged (the first run is unchanged and stores the baseline), get and set leave by out. A run with no model step still ends at a response node, which reports the steps that ran. notify config: target channel|webhook, channelConfigId, channelRef, webhookUrl, message. Edges use source_handle and target_handle.`,
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{
			"name": map[string]interface{}{"type": "string"}, "description": map[string]interface{}{"type": "string"}, "nodes": nodes, "edges": edges,
		}, "required": []string{"name", "nodes", "edges"}},
	}}
}

func (h *CreateWorkflowHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	name, _ := args["name"].(string)
	if name == "" {
		return "", fmt.Errorf("name is required")
	}
	description, _ := args["description"].(string)
	parsed, err := parseWorkflowDefinition(ctx, h.QueryBus, h.TenantID, args, true)
	if err != nil {
		return "", err
	}
	viewportJSON, _ := json.Marshal(map[string]interface{}{"x": 0, "y": 0, "zoom": 1})
	sys, sysErr := cqrs.GetSystemFromContext(ctx)
	if sysErr != nil && h.ServerCtx != nil {
		sys, sysErr = cqrs.GetSystemFromContext(h.ServerCtx)
	}
	if sysErr != nil {
		return "", fmt.Errorf("CQRS system not available: %w", sysErr)
	}
	queryBus := h.QueryBus
	if queryBus == nil {
		queryBus = sys.QueryBus
	}
	cmd := workflowscmd.NewCreateWorkflowCommand(h.TenantID, name, description, parsed.NodesJSON, parsed.EdgesJSON, viewportJSON, h.UserID, "")
	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return "", fmt.Errorf("failed to create workflow: %w", err)
	}
	stored, err := waitForWorkflow(ctx, queryBus, cmd.ID, h.TenantID, 0, "", h.pollTimeout, h.pollInterval)
	if err != nil {
		return "", fmt.Errorf("failed to confirm workflow save: %w", err)
	}
	if stored == nil {
		return "", fmt.Errorf("workflow was not saved (a workflow with this name may already exist)")
	}
	result := map[string]interface{}{
		"workflow_id": cmd.ID, "name": name, "description": description,
		"nodes": parsed.NodeStatuses, "edges": parsed.Edges,
		"studio_url": fmt.Sprintf("/deployments/studio/%s", cmd.ID),
	}
	resultJSON, _ := json.Marshal(result)
	return string(resultJSON), nil
}
