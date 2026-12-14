package executors

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	"github.com/everstacklabs/everstack/internal/cqrs"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/memory"
	"github.com/everstacklabs/everstack/internal/query"
	agentsquery "github.com/everstacklabs/everstack/internal/query/handlers/agents"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

type toolCapture struct {
	tenant, id string
	args       map[string]any
	calls      int
	call       ChildCall
}

func (c *toolCapture) Call(_ context.Context, tenant, id string, args map[string]any) (map[string]any, error) {
	c.tenant, c.id, c.args = tenant, id, args
	c.calls++
	return map[string]any{"result": map[string]any{"status": "MCP_TOOL_CALL_STATUS_SUCCESS", "output": `{"matched":true}`}}, nil
}
func (c *toolCapture) RunChildren(_ context.Context, call ChildCall) ([]ChildResult, error) {
	c.call = call
	c.calls++
	return []ChildResult{{ID: "child", Content: `{"x":true}`, Version: 2}}, nil
}
func configuredTool(kind string) *engine.GraphNode {
	return &engine.GraphNode{ID: "tool", Type: "agentTool", Config: map[string]any{
		"name": "lookup", "kind": kind, "description": "Search by keyword", "maxCalls": float64(1),
		"inputs": []any{map[string]any{"name": "key", "type": "string", "required": true}, map[string]any{"name": "page", "type": "integer"}},
		"settings": map[string]any{
			"action": "fixed", "serverId": "srv", "toolName": "search", "workflowId": "nested", "agentId": "helper", "functionId": "example",
			"arguments": map[string]any{"account": "{{$var.company}}"}, "parameterMappings": map[string]any{"company": "{{$var.company}}"},
		},
	}}
}

func TestConnectedToolArgumentBoundary(t *testing.T) {
	ec := makeEC("private message")
	ec.TenantID = "org"
	ec.SetVariable("company", "workspace")
	ec.SetVariable("secret", "sensitive")
	for _, kind := range []string{"workspace", "mcpTool", "subWorkflow"} {
		t.Run(kind, func(t *testing.T) {
			capture := &toolCapture{}
			e := &AgentExecutor{Actions: capture, Children: capture}
			tool, err := e.newConnectedTool(configuredTool(kind), ec)
			if err != nil {
				t.Fatal(err)
			}
			for _, bad := range []map[string]any{
				{}, {"key": 1}, {"key": "value", "account": "other"}, {"key": "value", "page": 1.2}, {"key": "ok", "extra": nil},
				{"key": strings.Repeat("x", 256<<10)},
			} {
				if _, err := tool.Execute(context.Background(), bad); err == nil {
					t.Fatal("accepted invalid arguments")
				}
			}
			if capture.calls != 0 {
				t.Fatal("sent invalid arguments")
			}
			input := map[string]any{"key": "{{$var.secret}}", "page": float64(5)}
			got, err := tool.Execute(context.Background(), input)
			if err != nil || !json.Valid([]byte(got)) {
				t.Fatalf("%v: %s", err, got)
			}
			want := map[string]any{"key": "{{$var.secret}}", "page": float64(5), "account": "workspace"}
			switch kind {
			case "workspace":
				if capture.tenant != "org" || capture.id != "fixed" || !reflect.DeepEqual(capture.args, want) {
					t.Fatal(capture)
				}
			case "mcpTool":
				if capture.tenant != "org" || capture.args["serverId"] != "srv" || capture.args["toolName"] != "search" || !reflect.DeepEqual(capture.args["arguments"], want) {
					t.Fatal(capture)
				}
			case "subWorkflow":
				var arg map[string]any
				if capture.call.TenantID != "org" || capture.call.WorkflowID != "nested" || len(capture.call.Inputs) != 1 || json.Unmarshal([]byte(capture.call.Inputs[0]), &arg) != nil || !reflect.DeepEqual(arg, want) {
					t.Fatal(capture)
				}
			}
			if _, err := tool.Execute(context.Background(), input); err == nil || capture.calls != 1 {
				t.Fatal("tool call limit not enforced")
			}
			if _, ok := ec.GetVariable("_toolArguments"); ok || len(ec.NodeData) != 0 {
				t.Fatal("tool changed workflow data")
			}
		})
	}
	f := &FunctionExecutor{ExplicitInputsOnly: true}
	args, err := f.buildArguments(configuredTool("function"), ec)
	if err != nil || len(args) != 0 {
		t.Fatalf("implicit message forwarded to connected function: %v %v", args, err)
	}
}

func TestConnectedToolConfigurationAndIsolation(t *testing.T) {
	e := &AgentExecutor{}
	ec := engine.NewExecutionContext()
	for name, mutate := range map[string]func(map[string]any){
		"duplicate": func(c map[string]any) {
			c["inputs"] = append(c["inputs"].([]any), map[string]any{"name": "key", "type": "string"})
		},
		"fixed": func(c map[string]any) {
			c["settings"].(map[string]any)["arguments"] = map[string]any{"key": "protected"}
		},
		"hidden": func(c map[string]any) {
			c["settings"].(map[string]any)["headers"] = map[string]any{"x": "{{$var._toolArguments.key}}"}
		},
		"type":        func(c map[string]any) { c["inputs"].([]any)[0].(map[string]any)["type"] = "secret" },
		"alias":       func(c map[string]any) { c["name"] = "my tool" },
		"limit":       func(c map[string]any) { c["maxCalls"] = 101 },
		"missing":     func(c map[string]any) { delete(c, "description") },
		"unsupported": func(c map[string]any) { c["kind"] = "unknown" },
	} {
		n := configuredTool("workspace")
		mutate(n.Config)
		if _, err := e.newConnectedTool(n, ec); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	n := configuredTool("workspace")
	c := &engine.GraphNode{Agent: engine.AgentConnections{Tools: []*engine.GraphNode{n, n}}}
	if _, err := e.connectedTools(c, ec, &agentConfig{}); err == nil {
		t.Fatal("accepted duplicate names")
	}
	c.Agent.Tools = []*engine.GraphNode{n}
	if _, err := e.connectedTools(c, ec, &agentConfig{RuntimeConfig: map[string]any{"disabled_runtime_tools": []string{"wf_lookup"}}}); err == nil {
		t.Fatal("accepted disabled tool")
	}
	c.Agent.Tools = []*engine.GraphNode{configuredTool("agent")}
	if _, err := e.connectedTools(c, ec, &agentConfig{ID: "helper"}); err == nil {
		t.Fatal("allowed direct self call")
	}
	ec.Test = &engine.TestOptions{}
	tool, err := e.newConnectedTool(n, ec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Execute(context.Background(), map[string]any{"key": "ok"}); err == nil || !strings.Contains(err.Error(), "isolated") {
		t.Fatal("missing isolation guard")
	}
}

type savedAgentLookup struct {
	tenant   string
	disabled bool
}

func (savedAgentLookup) QueryType() string { return "GetAgentByID" }
func (l savedAgentLookup) Handle(_ context.Context, q query.Query) (any, error) {
	r := q.(*agentsquery.GetAgentByIDQuery)
	if r.ID != "helper" || r.TenantID != "org" {
		return nil, errors.New("wrong lookup")
	}
	return &agentsquery.AgentDefinitionReadModel{ID: "helper", TenantID: l.tenant, Enabled: !l.disabled, Name: "Helper", Model: "chat", SystemPrompt: sql.NullString{Valid: true, String: "Specialist instructions"}}, nil
}

type scopedAgentProvider struct {
	gw.Provider
	requests []gw.ChatCompletionRequest
}

func (*scopedAgentProvider) Name() string                { return "studio" }
func (*scopedAgentProvider) SupportsModel(m string) bool { return m == "chat" }
func (p *scopedAgentProvider) Chat(_ context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	p.requests = append(p.requests, req)
	reply := "Handled."
	return gw.ChatCompletionResponse{Model: req.Model, Usage: gw.Usage{PromptTokens: 11, CompletionTokens: 4, TotalTokens: 15}, Choices: []gw.Choice{{FinishReason: "stop", Message: gw.Message{Role: gw.RoleAssistant, Content: []gw.ContentPart{{Type: "text", Text: &reply}}}}}}, nil
}
func agentRuntime(p *scopedAgentProvider) *engine.ExecutionContext {
	ec := makeEC("private parent message")
	ec.TenantID = "org"
	ec.WorkflowID = "workflow"
	ec.Test = &engine.TestOptions{AllowExternalCalls: true}
	ec.SetVariable("company", "workspace")
	ec.Metadata["token"] = "private token"
	ec.Skills = []agentrt.SkillEntry{{Name: "private", Content: "Do not share."}}
	registry := gw.NewRegistry()
	registry.Register(p)
	ec.Gateway = agentrt.NewEngine(registry, gw.NewRouter(registry, map[string]string{"chat": p.Name()}), nil)
	return ec
}
func TestAgentAsToolInheritsOnlyExplicitFields(t *testing.T) {
	for _, lookup := range []savedAgentLookup{{tenant: "org"}, {tenant: "other"}, {tenant: "org", disabled: true}} {
		p := &scopedAgentProvider{}
		ec := agentRuntime(p)
		bus := query.NewQueryBus()
		bus.RegisterHandler(lookup)
		ctx := cqrs.WithSystem(contextkeys.WithTenantID(context.Background(), "org"), &cqrs.System{QueryBus: bus})
		e := &AgentExecutor{}
		tool, err := e.newConnectedTool(configuredTool("agent"), ec)
		if err != nil {
			t.Fatal(err)
		}
		out, err := tool.Execute(ctx, map[string]any{"key": "Specific task"})
		if lookup.disabled || lookup.tenant != "org" {
			if err == nil || len(p.requests) != 0 {
				t.Fatal("disabled or foreign agent executed")
			}
			continue
		}
		if err != nil || out != `{"content":"Handled."}` || len(p.requests) != 1 {
			t.Fatalf("saved agent: %v, %s, requests %d", err, out, len(p.requests))
		}
		if calls := ec.Usage().Calls(); len(calls) != 1 || calls[0].Input != 11 || calls[0].Output != 4 {
			t.Fatalf("child agent usage=%+v", calls)
		}
		raw, _ := json.Marshal(p.requests[0])
		if strings.Contains(string(raw), "private") || !strings.Contains(string(raw), "Specific task") || !strings.Contains(string(raw), "workspace") || !strings.Contains(string(raw), "Specialist instructions") || ec.Response != nil || len(ec.Messages) != 1 {
			t.Fatalf("unexpected specialist data %s", raw)
		}
	}
}

func TestAgentVectorMemoryStaysLocal(t *testing.T) {
	for _, tenant := range []string{"org", "foreign"} {
		p := &scopedAgentProvider{}
		ec := agentRuntime(p)
		store := newMockVectorStore()
		store.collections["manual"] = &memory.Collection{TenantID: tenant, Name: "manual", ID: "collection"}
		store.queryResults = []memory.SearchResult{{Score: 1, ChunkText: "Reference data only."}}
		a := AgentExecutor{MemoryStore: store, MemoryEmbedder: &mockEmbedder{dimension: 3}}
		node := &engine.GraphNode{ID: "agent", Config: map[string]any{"inlineAgent": map[string]any{"model": "chat"}}, Agent: engine.AgentConnections{
			Memory: &engine.GraphNode{ID: "vector", Config: map[string]any{"mode": "vector", "collection": "manual", "topK": 2}},
		}}
		result := a.Execute(contextkeys.WithTenantID(context.Background(), "org"), node, ec)
		if tenant != "org" {
			if result.Error == nil || len(p.requests) != 0 {
				t.Fatal("foreign memory reached provider")
			}
			continue
		}
		if result.Error != nil || len(p.requests) != 1 {
			t.Fatalf("unexpected result %v", result.Error)
		}
		if calls := ec.Usage().Calls(); len(calls) != 1 || calls[0].Input != 11 || calls[0].Output != 4 {
			t.Fatalf("child agent usage=%+v", calls)
		}
		raw, _ := json.Marshal(p.requests[0])
		messages, _ := json.Marshal(ec.Messages)
		if !strings.Contains(string(raw), "Reference data only.") || strings.Contains(string(messages), "Reference data only.") || ec.NodeData["memory_results"] != "1" {
			t.Fatal(fmt.Sprintf("incorrect memory projection: %s", raw))
		}
	}
}
