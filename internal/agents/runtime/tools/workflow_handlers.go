package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/agents/trigger"
	"github.com/everstacklabs/everstack/internal/channels"
	"github.com/everstacklabs/everstack/internal/commands"
	workflowscmd "github.com/everstacklabs/everstack/internal/commands/handlers/workflows"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/query"
)

var ErrWorkflowNotFound = errors.New("workflow not found")

const (
	maxListWorkflowsResult           = 100
	maxWorkflowNodeConfigStringChars = 2000
	maxGetWorkflowResultBytes        = 60 * 1024
)

var WorkflowToolNames = []string{
	"list_workflows", "get_workflow", "update_workflow", "publish_workflow",
	"run_workflow", "get_workflow_run", "schedule_workflow", "list_notify_targets",
}

type RunWorkflowParams struct {
	WorkflowID      string
	TenantID        string
	Input           string
	TriggerType     string
	TriggerMetadata map[string]string
	UsePublished    bool
}

type WorkflowNodeSummary struct {
	NodeID     string
	NodeType   string
	NodeLabel  string
	Status     string
	Error      string
	DurationMs int64
	Data       map[string]string
}

type WorkflowRunResult struct {
	ExecutionID string
	Status      string
	Output      string
	Error       string
	DurationMs  int64
	StartedAt   time.Time
	CompletedAt *time.Time
	NodeTimings map[string]int64
	Nodes       []WorkflowNodeSummary
}

type Workflow struct {
	ID          string
	TenantID    string
	Name        string
	Description string
	Nodes       json.RawMessage
	Edges       json.RawMessage
	Enabled     bool
	Version     int32
	UpdatedAt   string
}

type WorkflowService interface {
	StartWorkflowRun(context.Context, RunWorkflowParams) (string, error)
	WaitWorkflowRun(context.Context, string, string, time.Duration) (*WorkflowRunResult, error)
	GetWorkflowRun(context.Context, string, string) (*WorkflowRunResult, error)
	ListWorkflowsForTenant(context.Context, string) ([]*Workflow, error)
	GetWorkflowForTenant(context.Context, string, string) (*Workflow, error)
	PublishWorkflowForTenant(context.Context, string, string) (int32, error)
}

type NotifyChannel = channels.NotifyChannel
type NotifyTarget = channels.NotifyTarget

type ChannelDirectory interface {
	ListNotifyTargets(context.Context, string) ([]NotifyTarget, error)
}

type WorkflowToolContext struct {
	TenantID   string
	AgentID    string
	UserID     string
	SessionID  string
	CommandBus commands.CommandBus
	QueryBus   query.QueryBus
	Workflows  WorkflowService
	Triggers   trigger.Store
	Channels   ChannelDirectory
}

func NewWorkflowHandlers(ctx *WorkflowToolContext) []SyntheticToolHandler {
	return []SyntheticToolHandler{
		&ListWorkflowsHandler{Ctx: ctx}, &GetWorkflowHandler{Ctx: ctx},
		&UpdateWorkflowHandler{Ctx: ctx}, &PublishWorkflowHandler{Ctx: ctx},
		&RunWorkflowHandler{Ctx: ctx}, &GetWorkflowRunHandler{Ctx: ctx},
		&ScheduleWorkflowHandler{Ctx: ctx}, &ListNotifyTargetsHandler{Ctx: ctx},
	}
}

func requireWorkflow(ctx context.Context, toolCtx *WorkflowToolContext, workflowID string) (*Workflow, error) {
	if workflowID == "" {
		return nil, fmt.Errorf("workflow_id is required")
	}
	if toolCtx == nil || toolCtx.Workflows == nil {
		return nil, fmt.Errorf("workflow service is not available")
	}
	workflow, err := toolCtx.Workflows.GetWorkflowForTenant(ctx, toolCtx.TenantID, workflowID)
	if errors.Is(err, ErrWorkflowNotFound) || workflow == nil || workflow.TenantID != toolCtx.TenantID {
		return nil, ErrWorkflowNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get workflow: %w", err)
	}
	return workflow, nil
}

func toolDefinition(name, description string, properties map[string]interface{}, required ...string) gw.ToolDefinition {
	parameters := map[string]interface{}{"type": "object", "properties": properties}
	if len(required) > 0 {
		parameters["required"] = required
	}
	return gw.ToolDefinition{Type: "function", Function: gw.ToolFunctionDef{Name: name, Description: description, Parameters: parameters}}
}

func marshalResult(value interface{}) (string, error) {
	b, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func decodeWorkflowEdges(raw json.RawMessage) ([]map[string]interface{}, error) {
	var edges []map[string]interface{}
	if err := json.Unmarshal(raw, &edges); err != nil {
		return nil, err
	}
	for _, edge := range edges {
		if _, ok := edge["source_handle"]; !ok {
			if value, legacy := edge["sourceHandle"]; legacy {
				edge["source_handle"] = value
			}
		}
		if _, ok := edge["target_handle"]; !ok {
			if value, legacy := edge["targetHandle"]; legacy {
				edge["target_handle"] = value
			}
		}
		delete(edge, "sourceHandle")
		delete(edge, "targetHandle")
	}
	return edges, nil
}

type ListWorkflowsHandler struct{ Ctx *WorkflowToolContext }

func (h *ListWorkflowsHandler) Name() string { return "list_workflows" }
func (h *ListWorkflowsHandler) Definition() gw.ToolDefinition {
	return toolDefinition(h.Name(), "List this tenant's Studio workflows.", map[string]interface{}{})
}
func (h *ListWorkflowsHandler) Execute(ctx context.Context, _ map[string]interface{}) (string, error) {
	workflows, err := h.Ctx.Workflows.ListWorkflowsForTenant(ctx, h.Ctx.TenantID)
	if err != nil {
		return "", fmt.Errorf("list workflows: %w", err)
	}
	result := make([]map[string]interface{}, 0, min(len(workflows), maxListWorkflowsResult))
	truncated := false
	for _, workflow := range workflows {
		if workflow == nil || workflow.TenantID != h.Ctx.TenantID {
			continue
		}
		if len(result) == maxListWorkflowsResult {
			truncated = true
			break
		}
		result = append(result, map[string]interface{}{
			"id": workflow.ID, "name": workflow.Name, "enabled": workflow.Enabled,
			"version": workflow.Version, "updated_at": workflow.UpdatedAt,
		})
	}
	return marshalResult(map[string]interface{}{"workflows": result, "truncated": truncated})
}

type GetWorkflowHandler struct{ Ctx *WorkflowToolContext }

func (h *GetWorkflowHandler) Name() string { return "get_workflow" }
func (h *GetWorkflowHandler) Definition() gw.ToolDefinition {
	return toolDefinition(h.Name(), "Get a tenant-owned workflow, including its schedules.", map[string]interface{}{"workflow_id": map[string]interface{}{"type": "string"}}, "workflow_id")
}
func (h *GetWorkflowHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	workflowID, _ := args["workflow_id"].(string)
	workflow, err := requireWorkflow(ctx, h.Ctx, workflowID)
	if err != nil {
		return "", err
	}
	var nodes []interface{}
	if err := json.Unmarshal(workflow.Nodes, &nodes); err != nil {
		return "", fmt.Errorf("decode workflow nodes: %w", err)
	}
	truncated := false
	for _, rawNode := range nodes {
		node, ok := rawNode.(map[string]interface{})
		if !ok {
			continue
		}
		if config, ok := node["config"]; ok {
			node["config"] = truncateJSONStrings(config, maxWorkflowNodeConfigStringChars, &truncated)
		}
	}
	edges, err := decodeWorkflowEdges(workflow.Edges)
	if err != nil {
		return "", fmt.Errorf("decode workflow edges: %w", err)
	}
	triggerResults := []map[string]interface{}{}
	if h.Ctx.Triggers != nil {
		triggers, err := h.Ctx.Triggers.ListTriggersByWorkflow(ctx, workflow.ID, h.Ctx.TenantID)
		if err != nil {
			return "", fmt.Errorf("list workflow triggers: %w", err)
		}
		for _, item := range triggers {
			triggerResults = append(triggerResults, map[string]interface{}{"id": item.ID, "cron": item.CronExpression, "timezone": item.CronTimezone, "enabled": item.Enabled})
		}
	}
	result := map[string]interface{}{
		"id": workflow.ID, "name": workflow.Name, "description": workflow.Description,
		"nodes": nodes, "edges": edges, "enabled": workflow.Enabled,
		"version": workflow.Version, "triggers": triggerResults, "truncated": truncated,
	}
	return marshalBoundedWorkflowResult(result)
}

func truncateJSONStrings(value interface{}, maxChars int, truncated *bool) interface{} {
	switch typed := value.(type) {
	case string:
		runes := []rune(typed)
		if len(runes) <= maxChars {
			return typed
		}
		*truncated = true
		return string(runes[:maxChars]) + "..."
	case []interface{}:
		for i := range typed {
			typed[i] = truncateJSONStrings(typed[i], maxChars, truncated)
		}
		return typed
	case map[string]interface{}:
		for key, item := range typed {
			typed[key] = truncateJSONStrings(item, maxChars, truncated)
		}
		return typed
	default:
		return value
	}
}

func marshalBoundedWorkflowResult(result map[string]interface{}) (string, error) {
	b, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	if len(b) <= maxGetWorkflowResultBytes {
		return string(b), nil
	}
	result["truncated"] = true
	for len(b) > maxGetWorkflowResultBytes {
		reduced := false
		for _, key := range []string{"nodes", "edges", "triggers"} {
			switch items := result[key].(type) {
			case []interface{}:
				if len(items) > 1 {
					result[key] = items[:(len(items)+1)/2]
					reduced = true
				}
			case []map[string]interface{}:
				if len(items) > 1 {
					result[key] = items[:(len(items)+1)/2]
					reduced = true
				}
			}
		}
		b, err = json.Marshal(result)
		if err != nil {
			return "", err
		}
		if !reduced {
			break
		}
	}
	if len(b) <= maxGetWorkflowResultBytes {
		return string(b), nil
	}

	// A single pathological node or edge can still exceed the envelope. Keep
	// the workflow identity and execution metadata, but omit oversized arrays.
	result["nodes"] = []interface{}{}
	result["edges"] = []interface{}{}
	result["triggers"] = []interface{}{}
	if description, ok := result["description"].(string); ok {
		wasTruncated := false
		result["description"] = truncateJSONStrings(description, maxWorkflowNodeConfigStringChars, &wasTruncated)
	}
	for _, key := range []string{"id", "name"} {
		if value, ok := result[key].(string); ok {
			wasTruncated := false
			result[key] = truncateJSONStrings(value, maxWorkflowNodeConfigStringChars, &wasTruncated)
		}
	}
	b, err = json.Marshal(result)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

type UpdateWorkflowHandler struct{ Ctx *WorkflowToolContext }

func (h *UpdateWorkflowHandler) Name() string { return "update_workflow" }
func (h *UpdateWorkflowHandler) Definition() gw.ToolDefinition {
	nodes, edges := workflowDefinitionSchema()
	return toolDefinition(h.Name(), "Update a workflow draft. Publish it again before schedules use the changes.", map[string]interface{}{
		"workflow_id": map[string]interface{}{"type": "string"}, "name": map[string]interface{}{"type": "string"}, "description": map[string]interface{}{"type": "string"}, "nodes": nodes, "edges": edges,
	}, "workflow_id")
}
func (h *UpdateWorkflowHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	workflowID, _ := args["workflow_id"].(string)
	before, err := requireWorkflow(ctx, h.Ctx, workflowID)
	if err != nil {
		return "", err
	}
	parsed, err := parseWorkflowDefinition(ctx, h.Ctx.QueryBus, h.Ctx.TenantID, args, false)
	if err != nil {
		return "", err
	}
	cmd := workflowscmd.NewUpdateWorkflowCommand(workflowID, h.Ctx.TenantID, h.Ctx.UserID, "")
	changed := false
	if name, ok := args["name"].(string); ok {
		cmd.Name = &name
		changed = true
	}
	if description, ok := args["description"].(string); ok {
		cmd.Description = &description
		changed = true
	}
	if _, ok := args["nodes"]; ok {
		cmd.Nodes = parsed.NodesJSON
		changed = true
	}
	if _, ok := args["edges"]; ok {
		cmd.Edges = parsed.EdgesJSON
		changed = true
	}
	if !changed {
		return "", fmt.Errorf("provide at least one field to update")
	}
	if err := h.Ctx.CommandBus.Dispatch(ctx, cmd); err != nil {
		return "", fmt.Errorf("update workflow: %w", err)
	}
	stored, err := waitForWorkflow(ctx, h.Ctx.QueryBus, workflowID, h.Ctx.TenantID, before.Version, before.UpdatedAt, 5*time.Second, 100*time.Millisecond)
	if err != nil {
		return "", fmt.Errorf("confirm workflow update: %w", err)
	}
	if stored == nil {
		return "", fmt.Errorf("workflow update was not saved")
	}
	var nodes, edges []interface{}
	if err := json.Unmarshal(stored.Nodes, &nodes); err != nil {
		return "", fmt.Errorf("decode stored workflow nodes: %w", err)
	}
	if err := json.Unmarshal(stored.Edges, &edges); err != nil {
		return "", fmt.Errorf("decode stored workflow edges: %w", err)
	}
	return marshalResult(map[string]interface{}{"workflow_id": workflowID, "version": stored.Version, "node_count": len(nodes), "edge_count": len(edges), "note": "Triggers run the published version. Call publish_workflow for this change to take effect on schedules."})
}

type PublishWorkflowHandler struct{ Ctx *WorkflowToolContext }

func (h *PublishWorkflowHandler) Name() string { return "publish_workflow" }
func (h *PublishWorkflowHandler) Definition() gw.ToolDefinition {
	return toolDefinition(h.Name(), "Publish the current workflow draft for scheduled runs.", map[string]interface{}{"workflow_id": map[string]interface{}{"type": "string"}}, "workflow_id")
}
func (h *PublishWorkflowHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	workflowID, _ := args["workflow_id"].(string)
	if _, err := requireWorkflow(ctx, h.Ctx, workflowID); err != nil {
		return "", err
	}
	version, err := h.Ctx.Workflows.PublishWorkflowForTenant(ctx, h.Ctx.TenantID, workflowID)
	if err != nil {
		return "", fmt.Errorf("publish workflow: %w", err)
	}
	return marshalResult(map[string]interface{}{"workflow_id": workflowID, "version": version})
}

type RunWorkflowHandler struct{ Ctx *WorkflowToolContext }

func (h *RunWorkflowHandler) Name() string { return "run_workflow" }
func (h *RunWorkflowHandler) Definition() gw.ToolDefinition {
	return toolDefinition(h.Name(), "Run a workflow draft and optionally wait for its result.", map[string]interface{}{
		"workflow_id": map[string]interface{}{"type": "string"}, "input": map[string]interface{}{"type": "string"}, "wait_seconds": map[string]interface{}{"type": "integer", "minimum": 0, "maximum": 120},
	}, "workflow_id")
}
func (h *RunWorkflowHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	workflowID, _ := args["workflow_id"].(string)
	if _, err := requireWorkflow(ctx, h.Ctx, workflowID); err != nil {
		return "", err
	}
	input, _ := args["input"].(string)
	waitSeconds := 90
	if raw, ok := args["wait_seconds"].(float64); ok {
		waitSeconds = int(raw)
	}
	if waitSeconds < 0 {
		waitSeconds = 0
	}
	if waitSeconds > 120 {
		waitSeconds = 120
	}
	runID, err := h.Ctx.Workflows.StartWorkflowRun(ctx, RunWorkflowParams{WorkflowID: workflowID, TenantID: h.Ctx.TenantID, Input: input, TriggerType: "agent", TriggerMetadata: map[string]string{"agent_id": h.Ctx.AgentID, "session_id": h.Ctx.SessionID, "user_id": h.Ctx.UserID}, UsePublished: false})
	if err != nil {
		return "", fmt.Errorf("start workflow: %w", err)
	}
	result, err := h.Ctx.Workflows.WaitWorkflowRun(ctx, h.Ctx.TenantID, runID, time.Duration(waitSeconds)*time.Second)
	if err != nil {
		return "", fmt.Errorf("wait for workflow: %w", err)
	}
	return formatWorkflowRun(result)
}

type GetWorkflowRunHandler struct{ Ctx *WorkflowToolContext }

func (h *GetWorkflowRunHandler) Name() string { return "get_workflow_run" }
func (h *GetWorkflowRunHandler) Definition() gw.ToolDefinition {
	return toolDefinition(h.Name(), "Get the current result of a workflow run.", map[string]interface{}{"run_id": map[string]interface{}{"type": "string"}}, "run_id")
}
func (h *GetWorkflowRunHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	runID, _ := args["run_id"].(string)
	if runID == "" {
		return "", fmt.Errorf("run_id is required")
	}
	result, err := h.Ctx.Workflows.GetWorkflowRun(ctx, h.Ctx.TenantID, runID)
	if err != nil {
		return "", fmt.Errorf("get workflow run: %w", err)
	}
	return formatWorkflowRun(result)
}

func truncateToolValue(value string, max int) string {
	if len(value) <= max {
		return value
	}
	return value[:max] + "..."
}

func formatWorkflowRun(result *WorkflowRunResult) (string, error) {
	if result == nil {
		return "", fmt.Errorf("workflow run result is unavailable")
	}
	status := result.Status
	if status != "running" && status != "completed" {
		status = "failed"
	}
	nodes := make([]map[string]interface{}, 0, len(result.Nodes))
	for _, node := range result.Nodes {
		data := make(map[string]string, len(node.Data))
		for key, value := range node.Data {
			data[key] = truncateToolValue(value, 1000)
		}
		nodes = append(nodes, map[string]interface{}{"id": node.NodeID, "type": node.NodeType, "status": node.Status, "duration_ms": node.DurationMs, "error": truncateToolValue(node.Error, 1000), "values": data})
	}
	response := map[string]interface{}{"run_id": result.ExecutionID, "status": status, "output": truncateToolValue(result.Output, 4000), "error": truncateToolValue(result.Error, 4000), "duration_ms": result.DurationMs, "nodes": nodes}
	if status == "running" {
		response["message"] = "The workflow is still running. Call get_workflow_run with this run_id."
	}
	return marshalResult(response)
}

type ScheduleWorkflowHandler struct{ Ctx *WorkflowToolContext }

func (h *ScheduleWorkflowHandler) Name() string { return "schedule_workflow" }
func (h *ScheduleWorkflowHandler) Definition() gw.ToolDefinition {
	return toolDefinition(h.Name(), "Create a five-field cron schedule for a published workflow.", map[string]interface{}{
		"workflow_id": map[string]interface{}{"type": "string"}, "cron_expression": map[string]interface{}{"type": "string"}, "timezone": map[string]interface{}{"type": "string"}, "name": map[string]interface{}{"type": "string"}, "input": map[string]interface{}{"type": "string"},
	}, "workflow_id", "cron_expression")
}
func (h *ScheduleWorkflowHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	workflowID, _ := args["workflow_id"].(string)
	workflow, err := requireWorkflow(ctx, h.Ctx, workflowID)
	if err != nil {
		return "", err
	}
	if !workflow.Enabled || workflow.Version <= 0 {
		return "", fmt.Errorf("workflow is not published; call publish_workflow first")
	}
	if h.Ctx.Triggers == nil {
		return "", fmt.Errorf("trigger service is not available")
	}
	existing, err := h.Ctx.Triggers.ListTriggersByWorkflow(ctx, workflowID, h.Ctx.TenantID)
	if err != nil {
		return "", fmt.Errorf("list workflow triggers: %w", err)
	}
	if len(existing) >= 5 {
		return "", fmt.Errorf("workflow already has the maximum of 5 triggers")
	}
	cronExpression, _ := args["cron_expression"].(string)
	timezone, _ := args["timezone"].(string)
	if timezone == "" {
		timezone = "UTC"
	}
	name, _ := args["name"].(string)
	if strings.TrimSpace(name) == "" {
		name = workflow.Name + " schedule"
	}
	input, _ := args["input"].(string)
	candidate := &trigger.Trigger{TenantID: h.Ctx.TenantID, AgentID: h.Ctx.AgentID, WorkflowID: workflowID, Name: name, Type: trigger.TriggerCron, Enabled: true, CronExpression: cronExpression, CronTimezone: timezone, InputTemplate: input, TimeoutSeconds: 300, MaxConcurrent: 1, RetryDelaySeconds: 60}
	if err := trigger.ValidateConfiguration(candidate); err != nil {
		return "", err
	}
	next, err := trigger.NextRunWithTimezone(cronExpression, timezone, time.Now())
	if err != nil {
		return "", err
	}
	if err := h.Ctx.Triggers.CreateTrigger(ctx, candidate); err != nil {
		return "", fmt.Errorf("create workflow trigger: %w", err)
	}
	return marshalResult(map[string]interface{}{"trigger_id": candidate.ID, "cron": cronExpression, "timezone": timezone, "next_run": next.Format(time.RFC3339)})
}

type ListNotifyTargetsHandler struct{ Ctx *WorkflowToolContext }

func (h *ListNotifyTargetsHandler) Name() string { return "list_notify_targets" }
func (h *ListNotifyTargetsHandler) Definition() gw.ToolDefinition {
	return toolDefinition(h.Name(), "List channel configurations and channels available to notify nodes.", map[string]interface{}{})
}
func (h *ListNotifyTargetsHandler) Execute(ctx context.Context, _ map[string]interface{}) (string, error) {
	if h.Ctx.Channels == nil {
		return marshalResult(map[string]interface{}{"targets": []NotifyTarget{}, "message": "No channel is connected. A notify node can use target \"webhook\" with a URL the user provides."})
	}
	targets, err := h.Ctx.Channels.ListNotifyTargets(ctx, h.Ctx.TenantID)
	if err != nil {
		return "", fmt.Errorf("list notify targets: %w", err)
	}
	result := map[string]interface{}{"targets": targets}
	if len(targets) == 0 {
		result["message"] = "No channel is connected. A notify node can use target \"webhook\" with a URL the user provides."
	}
	return marshalResult(result)
}
