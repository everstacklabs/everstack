package v1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/providers/httpclient"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/workflows/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"
)

// This uses the real workflow graph, agent loop, gateway router, skill
// loader, HTTP client, argument mapping and streaming event adapter.
type connectedChat struct {
	studioChatProvider
	requests    []gw.ChatCompletionRequest
	reply       string
	failPrimary bool
}

func (*connectedChat) SupportsModel(model string) bool { return model == "studio-primary" }

type connectedBackup struct{ *connectedChat }

func (*connectedBackup) Name() string                    { return "backup-provider" }
func (*connectedBackup) SupportsModel(model string) bool { return model == "studio-secondary" }
func (p *connectedBackup) Chat(ctx context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	if req.Model != "studio-secondary" {
		return gw.ChatCompletionResponse{}, errors.New("primary model sent to fallback provider")
	}
	return p.connectedChat.Chat(ctx, req)
}

func (p *connectedChat) Chat(_ context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	p.requests = append(p.requests, req)
	if p.failPrimary && req.Model == "studio-primary" {
		return gw.ChatCompletionResponse{}, errors.New("temporarily unavailable")
	}
	p.calls++
	switch p.calls {
	case 1, 2:
		tool, args := "use_skill", `{"skill_name":"routing"}`
		if p.calls == 2 {
			// This expression must remain a literal string at the endpoint.
			tool, args = "wf_search", `{"query":"{{$meta.token}}","page":2}`
		}
		return gw.ChatCompletionResponse{Model: req.Model, Choices: []gw.Choice{{
			FinishReason: "tool_calls", Message: gw.Message{Role: gw.RoleAssistant, ToolCalls: []gw.ToolCall{{
				ID: fmt.Sprintf("call-%d", p.calls), Type: "function", Function: gw.ToolCallFunction{Name: tool, Arguments: args},
			}}},
		}}}, nil
	}
	return gw.ChatCompletionResponse{Model: req.Model, Choices: []gw.Choice{{
		FinishReason: "stop", Message: gw.Message{Role: gw.RoleAssistant, Content: []gw.ContentPart{{Type: "text", Text: &p.reply}}},
	}}}, nil
}

type connectedEvents []*pb.ExecuteWorkflowEvent

func (c *connectedEvents) Send(evt *pb.ExecuteWorkflowEvent) error { *c = append(*c, evt); return nil }
func (c connectedEvents) find(kind, id string) *pb.ExecuteWorkflowEvent {
	for _, evt := range c {
		if evt.Type == kind && (evt.NodeId == id || evt.Data["connector_id"] == id) {
			return evt
		}
	}
	return nil
}

func connectedRequest(t *testing.T, url string) *pb.TestWorkflowRequest {
	t.Helper()
	req := &pb.TestWorkflowRequest{}
	err := protojson.Unmarshal([]byte(`{
        "workflowId":"workflow-1", "allowExternalCalls":true, "metadata":{"token":"fixture-fixed-value"},
        "messages":[{"role":"user","content":"discarded-turn"},{"role":"assistant","content":"discarded-response"},
          {"role":"user","content":"recent-turn"},{"role":"assistant","content":"ack"},
          {"role":"user","content":"{\"subject\":\"Invoice\"}"}],
        "nodes":[
            {"id":"s","type":"start","config":{"variables":{"limit":7},"skills":[{"name":"routing","description":"Route an issue","content":"Instructions available on demand"}]}},
            {"id":"a","type":"agent","label":"Triage","config":{"onError":"branch","useInline":true,"contextMode":"inherit","inlineAgent":{"model":"unused","systemPrompt":"Use the tools."},"inputTemplate":"Ticket: {{$input.subject}}"}},
            {"id":"model","type":"agentModel","config":{"model":"studio-primary","temperature":0,"maxTokens":1024}},
            {"id":"fallback","type":"agentModel","config":{"model":"studio-secondary","attempts":1}},
            {"id":"memory","type":"agentMemory","config":{"mode":"history","turns":1}},
            {"id":"skill","type":"agentSkill","config":{"name":"routing"}},
            {"id":"tool","type":"agentTool","config":{"name":"search","kind":"httpRequest","description":"Search known issues",
               "inputs":[{"name":"query","description":"Error signature","type":"string","required":true},{"name":"page","type":"integer"}],
               "settings":{"method":"GET","url":"`+url+`","query":{"limit":"{{$var.limit}}"},"headers":{"X-Fixture":"{{$meta.token}}"}}}},
            {"id":"other","type":"agentTool","config":{"name":"docs","kind":"workspace","description":"List datasets","settings":{"action":"/everstack.datasets.v1.DatasetService/ListDatasets"}}},
            {"id":"parser","type":"agentOutput","config":{"schema":{"type":"object","properties":{"queue":{"type":"string","enum":["billing","support"]}},"required":["queue"],"additionalProperties":false}}},
            {"id":"recover","type":"setFields","config":{"fields":{"queue":"unclassified"}}},
            {"id":"accept","type":"setFields","config":{"fields":{"queue":"{{$prev.structured.queue}}"}}},
            {"id":"r","type":"response","config":{"template":"Queue: {{$var.queue}}","streaming":true}}
        ],
        "edges":[
          {"source":"s","target":"a"},{"source":"a","target":"accept"},{"source":"accept","target":"r"},
          {"source":"a","sourceHandle":"error","target":"recover"},{"source":"recover","target":"r"},
          {"source":"a","sourceHandle":"ai:model","target":"model","targetHandle":"binding"},
          {"source":"a","sourceHandle":"ai:fallback","target":"fallback","targetHandle":"binding"},
          {"source":"a","sourceHandle":"ai:memory","target":"memory","targetHandle":"binding"},
          {"source":"a","sourceHandle":"ai:skill","target":"skill","targetHandle":"binding"},
          {"source":"a","sourceHandle":"ai:tool","target":"tool","targetHandle":"binding"},
          {"source":"a","sourceHandle":"ai:tool","target":"other","targetHandle":"binding"},
          {"source":"a","sourceHandle":"ai:output","target":"parser","targetHandle":"binding"}
        ]
    }`), req)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func runConnected(t *testing.T, req *pb.TestWorkflowRequest, p *connectedChat) (connectedEvents, error) {
	t.Helper()
	ctx := contextkeys.WithTenantID(context.Background(), "workspace-a")
	test, mock := newRunnerTestServer(t)
	mock.ExpectQuery("SELECT .* FROM workflows WHERE id").WithArgs("workflow-1", "workspace-a").WillReturnRows(workflowRows(true))
	registry := gw.NewRegistry()
	registry.Register(p)
	backup := &connectedBackup{connectedChat: p}
	registry.Register(backup)
	source := studioProviderSource{registry, gw.NewRouter(registry, map[string]string{"studio-primary": p.Name(), "studio-secondary": backup.Name()})}
	s := CreateServerWithDeps(ctx, source, nil, test.db)
	var events connectedEvents
	err := s.testWorkflow(ctx, req, &events)
	if e := mock.ExpectationsWereMet(); e != nil {
		t.Fatal(e)
	}
	return events, err
}

func TestConnectedAgentToolLoop(t *testing.T) {
	t.Cleanup(httpclient.SetPublicEndpointsForTest(false))
	var calls atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.URL.Query().Get("query") != "{{$meta.token}}" || r.URL.Query().Get("page") != "2" ||
			r.URL.Query().Get("limit") != "7" || r.Header.Get("X-Fixture") != "fixture-fixed-value" {
			t.Error("wrong method, fixed arguments, model input or credential")
		}
		_, _ = w.Write([]byte(`{"status":"known-problem"}`))
	}))
	defer endpoint.Close()
	for _, scenario := range []string{"tool", "pinned tool", "invalid output", "fallback"} {
		t.Run(scenario, func(t *testing.T) {
			calls.Store(0)
			req := connectedRequest(t, endpoint.URL)
			provider := &connectedChat{reply: `{"queue":"billing"}`, failPrimary: scenario == "fallback"}
			expect, body, hits := "Queue: billing", "known-problem", int32(1)
			if scenario == "pinned tool" {
				pin, _ := structpb.NewStruct(map[string]any{"body": "offline-sample"})
				req.PinnedOutputs = map[string]*structpb.Struct{"tool": pin}
				body, hits = "offline-sample", 0
			}
			if scenario == "invalid output" {
				provider.reply = `{"queue":"invalid-reply-value"}`
				expect = "Queue: unclassified"
			}
			events, err := runConnected(t, req, provider)
			if err != nil {
				t.Fatal(err)
			}
			if nodeErr := events.find("node.error", "a"); nodeErr != nil && scenario != "invalid output" {
				t.Fatal(nodeErr.GetError())
			}
			if provider.calls != 3 || len(events) == 0 || events[len(events)-1].Data["response_content"] != expect || calls.Load() != hits {
				t.Fatalf("provider calls %d, http calls %d, events: %v", provider.calls, calls.Load(), events)
			}
			for i, r := range provider.requests {
				raw, _ := json.Marshal(r)
				if strings.Contains(string(raw), "fixture-fixed-value") || strings.Contains(string(raw), "discarded-") || !strings.Contains(string(raw), "recent-turn") || !strings.Contains(string(raw), "Ticket: Invoice") || !strings.Contains(string(raw), "JSON Schema") {
					t.Fatalf("request %d leaked fixed data, lost instructions or had incorrect memory", i)
				}
				if len(r.Tools) != 3 {
					t.Fatalf("expected skill and two tools, got %v", r.Tools)
				}
				if i == 0 {
					if strings.Contains(string(raw), "Instructions available on demand") || r.Model != "studio-primary" {
						t.Fatal("incorrect skill or primary model")
					}
					for _, tool := range r.Tools {
						if tool.Function.Name == "wf_search" {
							schema, _ := json.Marshal(tool.Function.Parameters)
							if !strings.Contains(string(schema), "query") || strings.Contains(string(schema), "limit") {
								t.Fatal("fixed input in tool schema")
							}
						}
					}
				}
			}
			raw, _ := json.Marshal(provider.requests[len(provider.requests)-1].Messages)
			if !strings.Contains(string(raw), "Instructions available on demand") || !strings.Contains(string(raw), body) {
				t.Fatalf("missing tool result: %s", raw)
			}
			for _, id := range []string{"skill", "tool"} {
				end := events.find("agent.tool_call.end", id)
				if end == nil || end.Data["tool_success"] != "true" || (id == "skill" && end.Data["tool_result"] != "") || (id == "tool" && (end.Data["pinned"] == "true") != (scenario == "pinned tool")) {
					t.Fatalf("invalid %s event %v", id, end)
				}
			}
			if scenario == "fallback" && events.find("agent.fallback.succeeded", "fallback") == nil {
				t.Fatal("missing fallback event")
			}
			if scenario == "fallback" {
				completed := events.find("node.completed", "a")
				if completed == nil || completed.Data["model"] != "studio-secondary" || completed.Data["provider"] != "backup-provider" {
					t.Fatalf("wrong fallback attribution: %v", completed)
				}
			}
			if events.find("node.started", "tool") != nil || events.find("node.started", "memory") != nil {
				t.Fatal("agent resource executed as a flow step")
			}
			if scenario == "invalid output" {
				raw, _ = json.Marshal(events)
				if strings.Contains(string(raw), "invalid-reply-value") || events.find("node.error", "a").GetData()["recovered"] != "true" {
					t.Fatal("unvalidated response escaped the parser")
				}
			}
		})
	}
}

func TestConnectedAgentIsolatedOutputAndErrorRoute(t *testing.T) {
	for _, text := range []string{`{"queue":"support"}`, `{"queue":"other"}`, "broken", ""} {
		req := connectedRequest(t, "https://example.invalid")
		req.AllowExternalCalls = false
		if text != "" {
			pin, _ := structpb.NewStruct(map[string]any{"content": text, "structured": map[string]any{"queue": "ignored"}})
			req.PinnedOutputs = map[string]*structpb.Struct{"a": pin}
		}
		provider := &connectedChat{}
		events, err := runConnected(t, req, provider)
		if len(provider.requests) != 0 {
			t.Fatal("isolated test called a provider")
		}
		if text == "" {
			if err == nil || !strings.Contains(err.Error(), "pin a sample") || events.find("node.started", "recover") != nil {
				t.Fatalf("isolation guard was bypassed: %v", err)
			}
			continue
		}
		want := "Queue: unclassified"
		if strings.Contains(text, "support") {
			want = "Queue: support"
		}
		if err != nil || events[len(events)-1].Data["response_content"] != want {
			t.Fatalf("%s: %v %v", text, err, events)
		}
	}
}

func TestToolTargetRunsOnlyUpstreamAndSelectedTool(t *testing.T) {
	t.Cleanup(httpclient.SetPublicEndpointsForTest(false))
	var hits atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Query().Get("limit") != "7" || r.URL.Query().Get("query") != "{{$meta.token}}" || r.Header.Get("X-Fixture") != "fixture-fixed-value" {
			t.Error("direct test did not bind fixed arguments and use literal model parameters")
		}
		fmt.Fprint(w, `{"status":"found"}`)
	}))
	defer endpoint.Close()
	for _, scenario := range []string{"isolated", "live", "pinned", "bad type", "extra key", "bad target", "no target", "missing arguments", "parent pin"} {
		t.Run(scenario, func(t *testing.T) {
			req := connectedRequest(t, endpoint.URL)
			req.StopAfterNodeId = "tool"
			req.AllowExternalCalls = scenario == "live" || scenario == "bad target" || scenario == "no target"
			input := map[string]any{"query": "{{$meta.token}}", "page": 2}
			pin, _ := structpb.NewStruct(map[string]any{"status_code": 200, "body": `{"status":"pinned"}`})
			if scenario == "pinned" || scenario == "bad type" || scenario == "extra key" {
				req.PinnedOutputs = map[string]*structpb.Struct{"tool": pin}
			}
			switch scenario {
			case "bad type":
				input["page"] = "2"
			case "extra key":
				input["limit"] = 12
			case "bad target":
				req.StopAfterNodeId = "a"
			case "no target":
				req.StopAfterNodeId = ""
			case "parent pin":
				req.PinnedOutputs = map[string]*structpb.Struct{"a": pin}
			}
			if scenario != "missing arguments" {
				req.ToolInputs, _ = structpb.NewStruct(input)
			}
			before := hits.Load()
			provider := &connectedChat{}
			events, err := runConnected(t, req, provider)
			if len(provider.requests) > 0 || events.find("node.started", "a") != nil || events.find("node.started", "accept") != nil {
				t.Fatal("ran parent agent or downstream path")
			}
			if scenario == "live" || scenario == "pinned" {
				if err != nil || events.find("node.completed", "s") == nil {
					t.Fatalf("direct tool: %v", err)
				}
				result := events.find("node.completed", "tool")
				if result == nil || result.NodeType != "agentTool" || result.Data["tool_success"] != "true" || result.Data["output_json"] == "" {
					t.Fatalf("missing tool result %v", result)
				}
				if (scenario == "pinned") != (result.Data["pinned"] == "true") {
					t.Fatal("pin not identified")
				}
				if len(events) == 0 || events[len(events)-1].Data["response_content"] != result.Data["output_json"] {
					t.Fatal("missing final JSON")
				}
			} else if err == nil {
				t.Fatal("unsafe direct tool run was accepted")
			}
			if (hits.Load() != before) != (scenario == "live") {
				t.Fatal("unexpected live request")
			}
		})
	}
}
