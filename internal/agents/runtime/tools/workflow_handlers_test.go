package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	"github.com/everstacklabs/everstack/internal/agents/skills"
	"github.com/everstacklabs/everstack/internal/agents/trigger"
	"github.com/everstacklabs/everstack/internal/commands"
	workflowscmd "github.com/everstacklabs/everstack/internal/commands/handlers/workflows"
	"github.com/everstacklabs/everstack/internal/cqrs"
	"github.com/everstacklabs/everstack/internal/query"
	workflowsquery "github.com/everstacklabs/everstack/internal/query/handlers/workflows"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

type fakeWorkflowService struct {
	workflow   *Workflow
	getErr     error
	lastTenant string
	lastParams RunWorkflowParams
	runResult  *WorkflowRunResult
	published  int32
	list       []*Workflow
}

func (f *fakeWorkflowService) StartWorkflowRun(_ context.Context, params RunWorkflowParams) (string, error) {
	f.lastParams = params
	return "run-1", nil
}
func (f *fakeWorkflowService) WaitWorkflowRun(_ context.Context, tenantID, _ string, _ time.Duration) (*WorkflowRunResult, error) {
	f.lastTenant = tenantID
	return f.runResult, nil
}
func (f *fakeWorkflowService) GetWorkflowRun(_ context.Context, tenantID, _ string) (*WorkflowRunResult, error) {
	f.lastTenant = tenantID
	return f.runResult, nil
}
func (f *fakeWorkflowService) ListWorkflowsForTenant(_ context.Context, tenantID string) ([]*Workflow, error) {
	f.lastTenant = tenantID
	return f.list, nil
}
func (f *fakeWorkflowService) GetWorkflowForTenant(_ context.Context, tenantID, _ string) (*Workflow, error) {
	f.lastTenant = tenantID
	return f.workflow, f.getErr
}
func (f *fakeWorkflowService) PublishWorkflowForTenant(_ context.Context, tenantID, _ string) (int32, error) {
	f.lastTenant = tenantID
	return f.published, nil
}

type fakeCommandBus struct{ dispatched commands.Command }

func (b *fakeCommandBus) Dispatch(_ context.Context, command commands.Command) error {
	b.dispatched = command
	return nil
}
func (*fakeCommandBus) RegisterHandler(commands.CommandHandler) {}

type fakeQueryBus struct {
	execute func(query.Query) (interface{}, error)
}

func (b *fakeQueryBus) Execute(_ context.Context, q query.Query) (interface{}, error) {
	return b.execute(q)
}
func (*fakeQueryBus) RegisterHandler(query.QueryHandler) {}

type fakeTriggerStore struct {
	workflowTriggers []*trigger.Trigger
	created          *trigger.Trigger
	getTrigger       *trigger.Trigger
}

type fakeChannelDirectory struct{ tenant string }

func (d *fakeChannelDirectory) ListNotifyTargets(_ context.Context, tenantID string) ([]NotifyTarget, error) {
	d.tenant = tenantID
	return []NotifyTarget{{ChannelConfigID: "channel-1", Platform: "slack", Name: "Workspace"}}, nil
}
func (s *fakeTriggerStore) CreateTrigger(_ context.Context, item *trigger.Trigger) error {
	s.created = item
	if item.ID == "" {
		item.ID = "trigger-1"
	}
	return nil
}
func (s *fakeTriggerStore) GetTrigger(context.Context, string, string) (*trigger.Trigger, error) {
	return s.getTrigger, nil
}
func (*fakeTriggerStore) ListTriggers(context.Context, string, string) ([]*trigger.Trigger, error) {
	return nil, nil
}
func (s *fakeTriggerStore) ListTriggersByWorkflow(context.Context, string, string) ([]*trigger.Trigger, error) {
	return s.workflowTriggers, nil
}
func (*fakeTriggerStore) UpdateTrigger(context.Context, *trigger.Trigger) error { return nil }
func (*fakeTriggerStore) DeleteTrigger(context.Context, string, string) error   { return nil }
func (*fakeTriggerStore) ListEnabledCronTriggers(context.Context) ([]*trigger.Trigger, error) {
	return nil, nil
}
func (*fakeTriggerStore) GetTriggerByWebhookPath(context.Context, string) (*trigger.Trigger, error) {
	return nil, nil
}
func (*fakeTriggerStore) ListEventTriggers(context.Context, string, string, string) ([]*trigger.Trigger, error) {
	return nil, nil
}
func (*fakeTriggerStore) IncrementFailures(context.Context, string) (int, error)    { return 0, nil }
func (*fakeTriggerStore) ResetFailures(context.Context, string) error               { return nil }
func (*fakeTriggerStore) OpenCircuit(context.Context, string) error                 { return nil }
func (*fakeTriggerStore) HalfOpenCircuit(context.Context, string) error             { return nil }
func (*fakeTriggerStore) CloseCircuit(context.Context, string) error                { return nil }
func (*fakeTriggerStore) RecordExecution(context.Context, *trigger.Execution) error { return nil }
func (*fakeTriggerStore) CompleteExecution(context.Context, string, trigger.ExecutionStatus, string, string, int) error {
	return nil
}
func (*fakeTriggerStore) ListExecutions(context.Context, string, string, int, int) ([]*trigger.Execution, int, error) {
	return nil, 0, nil
}
func (*fakeTriggerStore) CountRunningExecutions(context.Context, string) (int, error) { return 0, nil }

func ownedWorkflow() *Workflow {
	return &Workflow{ID: "wf-1", TenantID: "tenant-a", Name: "Monitor", Nodes: json.RawMessage(`[]`), Edges: json.RawMessage(`[]`), Enabled: true, Version: 2, UpdatedAt: "before"}
}

func TestWorkflowToolsAlwaysUseTenantFromContext(t *testing.T) {
	workflow := ownedWorkflow()
	workflow.Edges = json.RawMessage(`[{"id":"edge","source":"a","target":"b","sourceHandle":"changed","targetHandle":"in"}]`)
	service := &fakeWorkflowService{workflow: workflow}
	handler := &GetWorkflowHandler{Ctx: &WorkflowToolContext{TenantID: "tenant-a", Workflows: service}}
	result, err := handler.Execute(context.Background(), map[string]interface{}{"workflow_id": "wf-1", "tenant_id": "tenant-b"})
	if err != nil {
		t.Fatal(err)
	}
	if service.lastTenant != "tenant-a" {
		t.Fatalf("tenant = %q, want tenant-a", service.lastTenant)
	}
	if strings.Contains(result, "sourceHandle") || !strings.Contains(result, `"source_handle":"changed"`) {
		t.Fatalf("result = %s", result)
	}
}

func TestListWorkflowsBoundsAndMinimizesResult(t *testing.T) {
	workflows := make([]*Workflow, 0, 101)
	for i := 0; i < 101; i++ {
		workflows = append(workflows, &Workflow{
			ID: "workflow-" + strings.Repeat("x", i%3), TenantID: "tenant-a",
			Name: "Monitor", Description: "must not be returned", Enabled: i%2 == 0,
			Version: int32(i), UpdatedAt: "2026-12-02T00:00:00Z",
		})
	}
	handler := &ListWorkflowsHandler{Ctx: &WorkflowToolContext{TenantID: "tenant-a", Workflows: &fakeWorkflowService{list: workflows}}}
	result, err := handler.Execute(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Workflows []map[string]interface{} `json:"workflows"`
		Truncated bool                     `json:"truncated"`
	}
	if err := json.Unmarshal([]byte(result), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Workflows) != 100 || !got.Truncated {
		t.Fatalf("count = %d, truncated = %t", len(got.Workflows), got.Truncated)
	}
	for _, workflow := range got.Workflows {
		if _, exists := workflow["description"]; exists {
			t.Fatalf("description leaked into list result: %+v", workflow)
		}
		if _, exists := workflow["updated_at"]; !exists {
			t.Fatalf("updated_at missing from list result: %+v", workflow)
		}
	}
}

func TestGetWorkflowBoundsNodeConfigStringsAndWholeResult(t *testing.T) {
	longValue := strings.Repeat("s", 2500)
	nodes := make([]map[string]interface{}, 0, 160)
	for i := 0; i < 160; i++ {
		nodes = append(nodes, map[string]interface{}{
			"id": "node", "type": "httpRequest", "label": "Fetch",
			"config": map[string]interface{}{"body": longValue, "nested": map[string]interface{}{"secret": longValue}},
		})
	}
	nodesJSON, _ := json.Marshal(nodes)
	workflow := ownedWorkflow()
	workflow.Nodes = nodesJSON
	workflow.Edges = json.RawMessage(`[]`)
	handler := &GetWorkflowHandler{Ctx: &WorkflowToolContext{TenantID: "tenant-a", Workflows: &fakeWorkflowService{workflow: workflow}}}
	result, err := handler.Execute(context.Background(), map[string]interface{}{"workflow_id": "wf-1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) > maxGetWorkflowResultBytes {
		t.Fatalf("result size = %d, cap = %d", len(result), maxGetWorkflowResultBytes)
	}
	var got struct {
		Nodes []struct {
			Config map[string]interface{} `json:"config"`
		} `json:"nodes"`
		Truncated bool `json:"truncated"`
	}
	if err := json.Unmarshal([]byte(result), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Truncated || len(got.Nodes) == 0 {
		t.Fatalf("truncated = %t, retained nodes = %d", got.Truncated, len(got.Nodes))
	}
	body, _ := got.Nodes[0].Config["body"].(string)
	nested, _ := got.Nodes[0].Config["nested"].(map[string]interface{})
	secret, _ := nested["secret"].(string)
	if len(body) > maxWorkflowNodeConfigStringChars+3 || len(secret) > maxWorkflowNodeConfigStringChars+3 {
		t.Fatalf("config strings were not bounded: body=%d nested=%d", len(body), len(secret))
	}
}

func TestListNotifyTargetsUsesTenantFromContext(t *testing.T) {
	directory := &fakeChannelDirectory{}
	handler := &ListNotifyTargetsHandler{Ctx: &WorkflowToolContext{TenantID: "tenant-a", Channels: directory}}
	result, err := handler.Execute(context.Background(), map[string]interface{}{"tenant_id": "tenant-b"})
	if err != nil {
		t.Fatal(err)
	}
	if directory.tenant != "tenant-a" || !strings.Contains(result, "channel-1") {
		t.Fatalf("tenant = %q, result = %s", directory.tenant, result)
	}
}

func TestWorkflowIDToolsHideForeignWorkflowAsNotFound(t *testing.T) {
	service := &fakeWorkflowService{getErr: ErrWorkflowNotFound}
	ctx := &WorkflowToolContext{TenantID: "tenant-a", Workflows: service}
	tests := []SyntheticToolHandler{
		&GetWorkflowHandler{Ctx: ctx}, &UpdateWorkflowHandler{Ctx: ctx},
		&PublishWorkflowHandler{Ctx: ctx}, &RunWorkflowHandler{Ctx: ctx},
		&ScheduleWorkflowHandler{Ctx: ctx},
	}
	for _, handler := range tests {
		t.Run(handler.Name(), func(t *testing.T) {
			_, err := handler.Execute(context.Background(), map[string]interface{}{"workflow_id": "foreign", "cron_expression": "0 9 * * *"})
			if !errors.Is(err, ErrWorkflowNotFound) || err.Error() != "workflow not found" {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestScheduleWorkflowRefusesUnpublishedDraft(t *testing.T) {
	workflow := ownedWorkflow()
	workflow.Enabled = false
	handler := &ScheduleWorkflowHandler{Ctx: &WorkflowToolContext{TenantID: "tenant-a", Workflows: &fakeWorkflowService{workflow: workflow}, Triggers: &fakeTriggerStore{}}}
	_, err := handler.Execute(context.Background(), map[string]interface{}{"workflow_id": "wf-1", "cron_expression": "0 9 * * *"})
	if err == nil || !strings.Contains(err.Error(), "call publish_workflow first") {
		t.Fatalf("error = %v", err)
	}
}

func TestUpdateWorkflowDispatchesTenantScopedCommandAndReturnsStoredCounts(t *testing.T) {
	commandBus := &fakeCommandBus{}
	queryBus := &fakeQueryBus{execute: func(q query.Query) (interface{}, error) {
		lookup, ok := q.(*workflowsquery.GetWorkflowByIDQuery)
		if !ok || lookup.TenantID != "tenant-a" {
			t.Fatalf("query = %#v", q)
		}
		return &workflowsquery.WorkflowReadModel{ID: "wf-1", TenantID: "tenant-a", Version: 3, UpdatedAt: "after", Nodes: []byte(`[{"id":"start"},{"id":"response"}]`), Edges: []byte(`[{"id":"edge"}]`)}, nil
	}}
	handler := &UpdateWorkflowHandler{Ctx: &WorkflowToolContext{TenantID: "tenant-a", UserID: "user-1", Workflows: &fakeWorkflowService{workflow: ownedWorkflow()}, CommandBus: commandBus, QueryBus: queryBus}}
	result, err := handler.Execute(context.Background(), map[string]interface{}{"workflow_id": "wf-1", "description": "updated"})
	if err != nil {
		t.Fatal(err)
	}
	command, ok := commandBus.dispatched.(*workflowscmd.UpdateWorkflowCommand)
	if !ok || command.TenantID != "tenant-a" || command.UserID != "user-1" {
		t.Fatalf("command = %#v", commandBus.dispatched)
	}
	if !strings.Contains(result, `"node_count":2`) || !strings.Contains(result, `"edge_count":1`) || !strings.Contains(result, "publish_workflow") {
		t.Fatalf("result = %s", result)
	}
}

func TestRunWorkflowReturnsRunningStateAndAgentMetadata(t *testing.T) {
	service := &fakeWorkflowService{workflow: ownedWorkflow(), runResult: &WorkflowRunResult{ExecutionID: "run-1", Status: "running"}}
	handler := &RunWorkflowHandler{Ctx: &WorkflowToolContext{TenantID: "tenant-a", AgentID: "agent-1", SessionID: "session-1", UserID: "user-1", Workflows: service}}
	got, err := handler.Execute(context.Background(), map[string]interface{}{"workflow_id": "wf-1", "wait_seconds": float64(0)})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, `"status":"running"`) || !strings.Contains(strings.ToLower(got), "call get_workflow_run") {
		t.Fatalf("result = %s", got)
	}
	if service.lastParams.TenantID != "tenant-a" || service.lastParams.TriggerType != "agent" || service.lastParams.UsePublished {
		t.Fatalf("params = %+v", service.lastParams)
	}
	if service.lastParams.TriggerMetadata["session_id"] != "session-1" {
		t.Fatalf("metadata = %+v", service.lastParams.TriggerMetadata)
	}
}

func TestCreateWorkflowWritesSnakeCaseEdgesAndFailsIfProjectionNeverAppears(t *testing.T) {
	commandBus := &fakeCommandBus{}
	queryBus := &fakeQueryBus{execute: func(q query.Query) (interface{}, error) { return nil, nil }}
	sys := &cqrs.System{CommandBus: commandBus, QueryBus: queryBus}
	ctx := cqrs.WithSystem(context.Background(), sys)
	handler := &CreateWorkflowHandler{TenantID: "tenant-a", UserID: "user-1", QueryBus: queryBus, pollTimeout: time.Millisecond, pollInterval: time.Millisecond}
	_, err := handler.Execute(ctx, map[string]interface{}{
		"name":  "Monitor",
		"nodes": []interface{}{map[string]interface{}{"id": "start", "type": "start"}, map[string]interface{}{"id": "response", "type": "response"}},
		"edges": []interface{}{map[string]interface{}{"id": "edge", "source": "start", "target": "response", "source_handle": "out", "target_handle": "in"}},
	})
	if err == nil || err.Error() != "workflow was not saved (a workflow with this name may already exist)" {
		t.Fatalf("error = %v", err)
	}
	command, ok := commandBus.dispatched.(*workflowscmd.CreateWorkflowCommand)
	if !ok {
		t.Fatalf("command = %T", commandBus.dispatched)
	}
	if strings.Contains(string(command.Edges), "sourceHandle") || !strings.Contains(string(command.Edges), `"source_handle":"out"`) {
		t.Fatalf("edges = %s", command.Edges)
	}
	if command.UserID != "user-1" {
		t.Fatalf("user id = %q", command.UserID)
	}
}

func TestCreateTriggerRefusesForeignWorkflow(t *testing.T) {
	handler := &TriggerCreateHandler{Store: &fakeTriggerStore{}, Workflows: &fakeWorkflowService{getErr: ErrWorkflowNotFound}, TenantID: "tenant-a", AgentID: "agent-1", AllowWorkflowTarget: true}
	_, err := handler.Execute(context.Background(), map[string]interface{}{"name": "daily", "trigger_type": "cron", "cron_expression": "0 9 * * *", "workflow_id": "foreign"})
	if !errors.Is(err, ErrWorkflowNotFound) {
		t.Fatalf("error = %v", err)
	}
}

func TestTriggerToolsRejectWorkflowTargetsWithoutWorkflowWritePermission(t *testing.T) {
	store := &fakeTriggerStore{}
	create := &TriggerCreateHandler{Store: store, TenantID: "tenant-a", AgentID: "agent-1"}
	_, err := create.Execute(context.Background(), map[string]interface{}{
		"name": "daily", "trigger_type": "cron", "cron_expression": "0 9 * * *", "workflow_id": "wf-1",
	})
	if err == nil || !strings.Contains(err.Error(), "workflows.write") {
		t.Fatalf("create error = %v", err)
	}

	store.workflowTriggers = []*trigger.Trigger{{ID: "trigger-1", TenantID: "tenant-a", AgentID: "agent-1", WorkflowID: "wf-1"}}
	store.getTrigger = store.workflowTriggers[0]
	deleteHandler := &TriggerDeleteHandler{Store: store, TenantID: "tenant-a", AgentID: "agent-1"}
	_, err = deleteHandler.Execute(context.Background(), map[string]interface{}{"trigger_id": "trigger-1"})
	if err == nil || !strings.Contains(err.Error(), "workflows.write") {
		t.Fatalf("delete error = %v", err)
	}
}

func TestWorkflowMutationHandlersRequireApprovalEnabledInterceptor(t *testing.T) {
	ctx := &WorkflowToolContext{}
	for _, handler := range NewWorkflowHandlers(ctx) {
		if !agentrt.IsBuiltinApprovalTool(handler.Name()) {
			continue
		}
		blocked := NewToolInterceptor(nil)
		blocked.RegisterHandler(handler)
		if blocked.IsSyntheticTool(handler.Name()) {
			t.Fatalf("%s registered without approval opt-in", handler.Name())
		}
		allowed := NewToolInterceptor(nil).AllowApprovalTools()
		allowed.RegisterHandler(handler)
		if !allowed.IsSyntheticTool(handler.Name()) {
			t.Fatalf("%s missing with approval opt-in", handler.Name())
		}
	}
}

func TestWorkflowBuilderMonitorRecipeParsesAndBuildsBranches(t *testing.T) {
	var content string
	for _, skill := range skills.BuiltinSkills() {
		if skill.Name == "workflow-builder" {
			content = skill.Content
			break
		}
	}
	start := strings.Index(content, "```json\n")
	end := strings.Index(content[start+8:], "\n```")
	if start < 0 || end < 0 {
		t.Fatal("monitor recipe JSON block not found")
	}
	recipeJSON := content[start+8 : start+8+end]
	var args map[string]interface{}
	if err := json.Unmarshal([]byte(recipeJSON), &args); err != nil {
		t.Fatalf("parse recipe: %v", err)
	}
	parsed, err := parseWorkflowDefinition(context.Background(), nil, "tenant-a", args, true)
	if err != nil {
		t.Fatal(err)
	}
	graph, err := engine.BuildGraph(parsed.NodesJSON, parsed.EdgesJSON)
	if err != nil {
		t.Fatal(err)
	}
	if got := graph.ResolveNextNode("detect", "changed"); got == nil || got.ID != "notify" {
		t.Fatalf("changed branch = %+v", got)
	}
	if got := graph.ResolveNextNode("detect", "unchanged"); got == nil || got.ID != "response" {
		t.Fatalf("unchanged branch = %+v", got)
	}
}

var _ commands.CommandBus = (*fakeCommandBus)(nil)
var _ query.QueryBus = (*fakeQueryBus)(nil)
var _ trigger.Store = (*fakeTriggerStore)(nil)
var _ ChannelDirectory = (*fakeChannelDirectory)(nil)
