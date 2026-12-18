package api

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"

	grpcserver "github.com/everstacklabs/everstack/internal/api/grpc/server"
	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1/gatewayconnect"
)

// Namespace and custom tools, as the Codex CLI declares them, through the
// real compat surface, transform and grpc-gateway, to a gateway handler that
// records what it is asked and answers with scripted function calls the way
// the chat-backed loop would: under the names the model was offered.

const (
	nsTools = `[{"type":"function","name":"shell","description":"run","strict":false,"parameters":{"type":"object","properties":{}}},` +
		`{"type":"namespace","name":"mcp__docs","description":"Tools in the mcp__docs namespace.","tools":[` +
		`{"type":"function","name":"search","description":"Search the docs.","strict":false,"parameters":{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}},` +
		`{"type":"function","name":"later","description":"Deferred.","defer_loading":true,"parameters":{"type":"object"}}]},` +
		`{"type":"custom","name":"apply_patch","description":"The apply_patch tool can be used to edit files. This is a FREEFORM tool, so do not wrap the patch in JSON.","format":{"type":"grammar","syntax":"lark","definition":"start: begin_patch hunk+ end_patch"}}]`
	patchText = "*** Begin Patch\n*** Add File: a.txt\n+hi\n*** End Patch"
)

// scriptedCalls answers every CreateResponse with an in-progress snapshot
// whose calls are partly generated, a delta frame for each call's arguments,
// and the completed response.
type scriptedCalls struct {
	gatewayconnect.UnimplementedGatewayServiceHandler
	mu   sync.Mutex
	reqs []*gatewaypb.CreateResponseRequest
}

func (g *scriptedCalls) CreateResponse(_ context.Context, req *connect.Request[gatewaypb.CreateResponseRequest], stream *connect.ServerStream[gatewaypb.CreateResponseResponse]) error {
	g.mu.Lock()
	g.reqs = append(g.reqs, req.Msg)
	g.mu.Unlock()
	patchArgs, _ := json.Marshal(map[string]string{"input": patchText})
	calls := func(status, searchArgs, patch string) []*gatewaypb.ResponseOutputItem {
		return []*gatewaypb.ResponseOutputItem{
			{Id: "c_search", Type: "function_call", Status: status, CallId: "c_search", Name: "mcp__docs__search", Arguments: searchArgs},
			{Id: "c_patch", Type: "function_call", Status: status, CallId: "c_patch", Name: "apply_patch", Arguments: patch},
		}
	}
	base := func(status string, out []*gatewaypb.ResponseOutputItem) *gatewaypb.CreateResponseResponse {
		return &gatewaypb.CreateResponseResponse{Id: "resp_1", Object: "response", CreatedAt: 1700000000, Status: status, Model: req.Msg.Model, Output: out}
	}
	if err := stream.Send(base("in_progress", calls("in_progress", `{"qu`, `{"input":"*** Be`))); err != nil {
		return err
	}
	for _, d := range []*gatewaypb.ResponseDelta{
		{ItemId: "c_search", OutputIndex: 0, ArgumentsDelta: `ery":"x"}`},
		{ItemId: "c_patch", OutputIndex: 1, ArgumentsDelta: string(patchArgs)[len(`{"input":"*** Be`):]},
	} {
		if err := stream.Send(&gatewaypb.CreateResponseResponse{Id: "resp_1", Object: "response", Delta: d}); err != nil {
			return err
		}
	}
	return stream.Send(base("completed", calls("completed", `{"query":"x"}`, string(patchArgs))))
}

func (g *scriptedCalls) last(t *testing.T) *gatewaypb.CreateResponseRequest {
	t.Helper()
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.reqs) == 0 {
		t.Fatal("the gateway handler was never reached")
	}
	return g.reqs[len(g.reqs)-1]
}

func scriptedCallsChain(t *testing.T) (http.Handler, *scriptedCalls) {
	t.Helper()
	g := &scriptedCalls{}
	path, handler := gatewayconnect.NewGatewayServiceHandler(g)
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	backend := httptest.NewUnstartedServer(mux)
	backend.EnableHTTP2 = true
	backend.StartTLS()
	t.Cleanup(backend.Close)
	u, _ := url.Parse(backend.URL)
	port, _ := strconv.Atoi(u.Port())
	roots := x509.NewCertPool()
	roots.AddCert(backend.Certificate())
	gwMux, err := grpcserver.NewGRPCJSONGateway(context.Background(), u.Hostname(), uint16(port), &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	v1, _ := responsesChain(newKeyStore(), withOpenAICompatTransform(gwMux), true)
	return v1, g
}

func nsBody(stream bool, input string) string {
	s := "false"
	if stream {
		s = "true"
	}
	return `{"model":"gpt-5.4","stream":` + s + `,"tools":` + nsTools + `,"input":` + input + `}`
}

// The model is offered functions only: the namespace's tool under its
// flattened name (the deferred one not at all), and the custom tool as a
// function taking its text as one string, told how to pass it, with its
// grammar.
func TestResponsesNamespaceAndCustomToolsAreOfferedAsFunctions(t *testing.T) {
	v1, g := scriptedCallsChain(t)
	resp := doResponses(t, v1, "/v1/responses", nsBody(false, `"hi"`), codexHeaders())
	if resp.Code != http.StatusOK {
		t.Fatalf("status %d: %s", resp.Code, resp.Body.String())
	}
	tools := g.last(t).GetTools()
	var got []string
	for _, tool := range tools {
		got = append(got, tool.GetType()+":"+tool.GetFunction().GetName())
	}
	if want := "function:shell,function:mcp__docs__search,function:apply_patch"; strings.Join(got, ",") != want {
		t.Fatalf("tools = %v, want %s", got, want)
	}
	search := tools[1].GetFunction()
	if search.GetDescription() != "Search the docs." || search.GetParameters().AsMap()["required"] == nil {
		t.Fatalf("namespace tool lost its definition: %v", search)
	}
	patch := tools[2].GetFunction()
	props, _ := patch.GetParameters().AsMap()["properties"].(map[string]interface{})
	if _, ok := props["input"]; !ok || len(props) != 1 {
		t.Fatalf("custom tool parameters = %v, want one string input", patch.GetParameters().AsMap())
	}
	desc := patch.GetDescription()
	if !strings.Contains(desc, "string argument `input`") || !strings.Contains(desc, "start: begin_patch hunk+ end_patch") {
		t.Fatalf("custom tool description = %q", desc)
	}
}

func outputByCallID(resp map[string]interface{}) map[string]map[string]interface{} {
	out := map[string]map[string]interface{}{}
	items, _ := resp["output"].([]interface{})
	for _, raw := range items {
		item, _ := raw.(map[string]interface{})
		id, _ := item["call_id"].(string)
		out[id] = item
	}
	return out
}

func assertMappedCalls(t *testing.T, where string, byID map[string]map[string]interface{}) {
	t.Helper()
	search, patch := byID["c_search"], byID["c_patch"]
	if search["type"] != "function_call" || search["name"] != "search" || search["namespace"] != "mcp__docs" || search["arguments"] != `{"query":"x"}` {
		t.Fatalf("%s: namespaced call = %v, want function_call search in mcp__docs", where, search)
	}
	if patch["type"] != "custom_tool_call" || patch["name"] != "apply_patch" || patch["input"] != patchText {
		t.Fatalf("%s: custom call = %v, want custom_tool_call apply_patch with the patch as input", where, patch)
	}
	if _, has := patch["arguments"]; has {
		t.Fatalf("%s: custom call carries arguments: %v", where, patch)
	}
	if _, has := patch["namespace"]; has {
		t.Fatalf("%s: top-level custom call has a namespace: %v", where, patch)
	}
}

// Unary: the calls come back in the shapes the client declared.
func TestResponsesUnaryMapsCallsBackToNamespaceAndCustom(t *testing.T) {
	v1, _ := scriptedCallsChain(t)
	resp := doResponses(t, v1, "/v1/responses", nsBody(false, `"hi"`), codexHeaders())
	var obj map[string]interface{}
	if err := json.Unmarshal(resp.Body.Bytes(), &obj); err != nil || resp.Code != http.StatusOK {
		t.Fatalf("status %d: %s", resp.Code, resp.Body.String())
	}
	assertMappedCalls(t, "response", outputByCallID(obj))
}

type parsedEvent struct {
	name string
	data map[string]interface{}
}

func parseSSE(t *testing.T, body string) []parsedEvent {
	t.Helper()
	var out []parsedEvent
	var name string
	for _, line := range strings.Split(body, "\n") {
		switch {
		case strings.HasPrefix(line, "event: "):
			name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			var data map[string]interface{}
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &data); err == nil {
				out = append(out, parsedEvent{name: name, data: data})
			}
		}
	}
	return out
}

// Streamed: every item event is in the client's shape. A custom call is
// announced with an empty input, never streams the wrapper's arguments, and
// arrives whole on its done events.
func TestResponsesStreamMapsCallsBackToNamespaceAndCustom(t *testing.T) {
	v1, _ := scriptedCallsChain(t)
	resp := doResponses(t, v1, "/v1/responses", nsBody(true, `"hi"`), codexHeaders())
	if resp.Code != http.StatusOK || !strings.HasPrefix(resp.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatalf("status %d: %s", resp.Code, resp.Body.String())
	}
	events := parseSSE(t, resp.Body.String())
	done := map[string]map[string]interface{}{}
	var completed map[string]interface{}
	var inputDone string
	for _, ev := range events {
		item, _ := ev.data["item"].(map[string]interface{})
		switch ev.name {
		case "response.output_item.added":
			if item["call_id"] == "c_patch" && (item["type"] != "custom_tool_call" || item["input"] != "" || item["arguments"] != nil) {
				t.Fatalf("custom call announced as %v", item)
			}
			if item["call_id"] == "c_search" && (item["name"] != "search" || item["namespace"] != "mcp__docs") {
				t.Fatalf("namespaced call announced as %v", item)
			}
		case "response.function_call_arguments.delta":
			if ev.data["output_index"] == float64(1) {
				t.Fatalf("the custom call streamed its wrapper arguments: %v", ev.data)
			}
		case "response.custom_tool_call_input.done":
			inputDone, _ = ev.data["input"].(string)
		case "response.output_item.done":
			id, _ := item["call_id"].(string)
			done[id] = item
		case "response.completed":
			completed, _ = ev.data["response"].(map[string]interface{})
		}
	}
	assertMappedCalls(t, "output_item.done", done)
	if completed == nil {
		t.Fatalf("no response.completed: %s", resp.Body.String())
	}
	assertMappedCalls(t, "response.completed", outputByCallID(completed))
	if inputDone != patchText {
		t.Fatalf("custom_tool_call_input.done input = %q", inputDone)
	}
}

// The next turn: Codex replays the calls in its own shapes, with their
// outputs. The model is given them under the names it was offered, so the
// conversation it sees is consistent with its own earlier calls.
func TestResponsesReplayedNamespaceAndCustomItemsReachTheModelAsFunctions(t *testing.T) {
	v1, g := scriptedCallsChain(t)
	input := `[{"type":"message","role":"user","content":[{"type":"input_text","text":"edit"}]},` +
		`{"type":"function_call","name":"search","namespace":"mcp__docs","arguments":"{\"query\":\"x\"}","call_id":"c_search"},` +
		`{"type":"function_call_output","call_id":"c_search","output":"found"},` +
		`{"type":"custom_tool_call","name":"apply_patch","input":"PATCH","call_id":"c_patch","status":"completed"},` +
		`{"type":"custom_tool_call_output","call_id":"c_patch","output":[{"type":"input_text","text":"Done!"}]}]`
	resp := doResponses(t, v1, "/v1/responses", nsBody(false, input), codexHeaders())
	if resp.Code != http.StatusOK {
		t.Fatalf("status %d: %s", resp.Code, resp.Body.String())
	}
	var got []string
	for _, in := range g.last(t).GetInput() {
		switch in.GetType() {
		case "function_call":
			got = append(got, "call:"+in.GetCallId()+":"+in.GetName()+":"+in.GetArguments())
		case "function_call_output":
			got = append(got, "output:"+in.GetCallId()+":"+in.GetOutput())
		default:
			got = append(got, in.GetType())
		}
	}
	want := []string{"message", `call:c_search:mcp__docs__search:{"query":"x"}`, "output:c_search:found", `call:c_patch:apply_patch:{"input":"PATCH"}`, "output:c_patch:Done!"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("input = %q, want %q", got, want)
	}
}

// A native caller (an explicit api-key header and no bearer, so not the
// OpenAI-compatible surface) is not rewritten: namespace and custom tools
// keep their type and are not offered, as before.
func TestResponsesNativeCallersKeepNamespaceAndCustomTools(t *testing.T) {
	v1, g := scriptedCallsChain(t)
	resp := doResponses(t, v1, "/v1/responses", nsBody(false, `[{"type":"message","role":"ROLE_USER","content":[{"type":"text","text":"hi"}]}]`), map[string]string{"x-evs-api-key": liveKey, "Accept": "application/json"})
	if resp.Code != http.StatusOK {
		t.Fatalf("status %d: %s", resp.Code, resp.Body.String())
	}
	var got []string
	for _, tool := range g.last(t).GetTools() {
		got = append(got, tool.GetType()+":"+tool.GetFunction().GetName())
	}
	if want := "function:shell,namespace:,custom:"; strings.Join(got, ",") != want {
		t.Fatalf("tools = %v, want %s", got, want)
	}
}

// A tool_choice naming the custom tool, or a namespace's tool, reaches the
// handler as the function the model is offered for it.
func TestResponsesToolChoiceNamesTheOfferedFunction(t *testing.T) {
	v1, g := scriptedCallsChain(t)
	for _, tc := range []struct{ choice, want string }{
		{`{"type":"custom","name":"apply_patch"}`, "apply_patch"},
		{`{"type":"function","name":"search","namespace":"mcp__docs"}`, "mcp__docs__search"},
	} {
		body := strings.TrimSuffix(nsBody(false, `"hi"`), "}") + `,"tool_choice":` + tc.choice + `}`
		resp := doResponses(t, v1, "/v1/responses", body, codexHeaders())
		if resp.Code != http.StatusOK {
			t.Fatalf("status %d: %s", resp.Code, resp.Body.String())
		}
		if got := g.last(t).GetToolChoice().GetSpecificTool().GetFunction().GetName(); got != tc.want {
			t.Fatalf("tool_choice %s reached the handler as %v, want function %s", tc.choice, g.last(t).GetToolChoice(), tc.want)
		}
	}
}
