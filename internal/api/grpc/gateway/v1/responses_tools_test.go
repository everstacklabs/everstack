package v1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/structpb"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
)

// Tools on the Responses API. The function message of a tool is optional on
// the wire, and the flat OpenAI shape ({"type":"function","name":...})
// decodes to a tool without one wherever unknown JSON fields are discarded
// (the grpc-gateway, Connect's JSON codec). The handler used to dereference
// it: a nil pointer panic on a request any key holder could send.

func functionTool(name string) *gatewaypb.Tool {
	params, _ := structpb.NewStruct(map[string]interface{}{"type": "object", "properties": map[string]interface{}{}})
	return &gatewaypb.Tool{Type: "function", Function: &gatewaypb.ToolFunctionDef{Name: name, Description: "d", Parameters: params}}
}

func toolNames(tools []gw.ToolDefinition) []string {
	out := make([]string, len(tools))
	for i, tool := range tools {
		out[i] = tool.Function.Name
	}
	return out
}

func builtinTypes(tools []gw.BuiltInToolConfig) []string {
	out := make([]string, len(tools))
	for i, tool := range tools {
		out[i] = tool.Type
	}
	return out
}

// The conversion never dereferences a missing optional message, whatever the
// caller left out.
func TestConvertResponseRequestSurvivesMissingMessages(t *testing.T) {
	cases := map[string]*gatewaypb.CreateResponseRequest{
		"function tool without a function": {Model: "m", Tools: []*gatewaypb.Tool{{Type: "function"}}},
		"untyped tool without a function":  {Model: "m", Tools: []*gatewaypb.Tool{{}}},
		"hosted tool without a function":   {Model: "m", Tools: []*gatewaypb.Tool{{Type: "web_search"}}},
		"function without parameters":      {Model: "m", Tools: []*gatewaypb.Tool{{Type: "function", Function: &gatewaypb.ToolFunctionDef{Name: "f"}}}},
		"nil tool":                         {Model: "m", Tools: []*gatewaypb.Tool{nil}},
		"nil builtin tool":                 {Model: "m", BuiltinTools: []*gatewaypb.BuiltInToolConfig{nil}},
		"nil input item":                   {Model: "m", Input: []*gatewaypb.ResponseInput{nil}},
		"nil content part":                 {Model: "m", Input: []*gatewaypb.ResponseInput{{Type: "message", Content: []*gatewaypb.ContentPart{nil}}}},
		"empty optional configs": {Model: "m",
			Text: &gatewaypb.ResponseTextConfig{}, Reasoning: &gatewaypb.ReasoningConfig{}, Truncation: &gatewaypb.TruncationStrategy{},
			ToolChoice: &gatewaypb.ToolChoice{},
			BuiltinTools: []*gatewaypb.BuiltInToolConfig{{Type: "mcp", Mcp: &gatewaypb.McpServerConfig{}},
				{Type: "code_interpreter", CodeInterpreter: &gatewaypb.CodeInterpreterConfig{}},
				{Type: "web_search", WebSearch: &gatewaypb.WebSearchConfig{}},
				{Type: "file_search", FileSearch: &gatewaypb.FileSearchConfig{}}}},
	}
	for name, msg := range cases {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("panicked: %v", r)
				}
			}()
			_ = validateResponseTools(msg)
			_ = convertProtoToResponseRequest(msg)
		})
	}
}

// A function tool is offered to the model; a tool of another type is kept by
// type with the builtin tools, which the chat-backed loop does not offer; a
// function tool without a name is refused by position, never dropped.
func TestConvertResponseRequestClassifiesTools(t *testing.T) {
	msg := &gatewaypb.CreateResponseRequest{
		Model: "m",
		Tools: []*gatewaypb.Tool{
			functionTool("shell"),
			{Type: "namespace"},
			{Type: "web_search"},
			// Named but untyped: forwarded as it always was.
			{Function: &gatewaypb.ToolFunctionDef{Name: "untyped"}},
			functionTool("update_plan"),
		},
		BuiltinTools: []*gatewaypb.BuiltInToolConfig{{Type: "file_search"}},
	}
	if err := validateResponseTools(msg); err != nil {
		t.Fatalf("valid tools refused: %v", err)
	}
	req := convertProtoToResponseRequest(msg)
	if got := strings.Join(toolNames(req.Tools), ","); got != "shell,untyped,update_plan" {
		t.Fatalf("function tools = %s, want shell,untyped,update_plan", got)
	}
	if req.Tools[0].Type != "function" || req.Tools[0].Function.Description != "d" || req.Tools[0].Function.Parameters["type"] != "object" {
		t.Fatalf("function tool lost its definition: %+v", req.Tools[0])
	}
	if got := strings.Join(builtinTypes(req.BuiltinTools), ","); got != "file_search,namespace,web_search" {
		t.Fatalf("builtin tools = %s, want file_search,namespace,web_search", got)
	}

	for name, tools := range map[string][]*gatewaypb.Tool{
		"type only":       {functionTool("ok"), {Type: "function"}},
		"empty function":  {functionTool("ok"), {Type: "function", Function: &gatewaypb.ToolFunctionDef{Description: "no name"}}},
		"no type at all":  {functionTool("ok"), {}},
		"nil tool":        {functionTool("ok"), nil},
		"untyped unnamed": {functionTool("ok"), {Function: &gatewaypb.ToolFunctionDef{}}},
	} {
		err := validateResponseTools(&gatewaypb.CreateResponseRequest{Model: "m", Tools: tools})
		var ce *connect.Error
		if !errors.As(err, &ce) || ce.Code() != connect.CodeInvalidArgument || !strings.Contains(ce.Message(), "tools[1]") {
			t.Fatalf("%s: err = %v, want InvalidArgument naming tools[1]", name, err)
		}
	}
}

// toolsBody is a proto-shaped request (what the REST transform produces)
// offering one function next to the hosted tools the Codex CLI lists.
func toolsBody(stream bool) string {
	return fmt.Sprintf(`{"model":%q,"stream":%t,"input":[{"type":"message","role":"ROLE_USER","content":[{"type":"text","text":"hi"}]}],`+
		`"tools":[{"type":"function","function":{"name":"get_weather","description":"d","parameters":{"type":"object","properties":{"city":{"type":"string"}}}}},`+
		`{"type":"namespace"},{"type":"web_search"}]}`, streamModelName, stream)
}

func assertOnlyWeatherToolOffered(t *testing.T, p *scriptedStream) {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.requests) != 1 {
		t.Fatalf("provider saw %d requests, want 1", len(p.requests))
	}
	tools := p.requests[0].Tools
	if len(tools) != 1 || tools[0].Type != "function" || tools[0].Function.Name != "get_weather" || tools[0].Function.Description != "d" {
		t.Fatalf("tools offered to the model = %+v, want only get_weather", tools)
	}
	props, _ := tools[0].Function.Parameters["properties"].(map[string]interface{})
	if _, ok := props["city"]; !ok {
		t.Fatalf("parameters = %v, want the city property", tools[0].Function.Parameters)
	}
}

// Unary, end to end: the function tool reaches the model, the hosted tools
// do not, and the model's call comes back as a Responses function_call item.
func TestResponsesFallbackUnaryOffersFunctionTools(t *testing.T) {
	p := &scriptedStream{unary: []gw.ChatCompletionResponse{toolCallTurn()}}
	h := newStreamHarness(t, p)
	final := h.postUnary(t, toolsBody(false))
	assertOnlyWeatherToolOffered(t, p)
	if final["status"] != "completed" {
		t.Fatalf("status = %v", final["status"])
	}
	fc := functionCallItem(final)
	if fc == nil || fc["type"] != "function_call" || fc["call_id"] != "call_1" || fc["name"] != "get_weather" ||
		fc["arguments"] != `{"city":"Paris"}` || fc["status"] != "completed" || fc["id"] == "" {
		t.Fatalf("function_call item = %v", fc)
	}
}

// Streaming, end to end: the same request yields the OpenAI event sequence
// for a function call, each event in Responses shape.
func TestResponsesFallbackStreamOffersFunctionTools(t *testing.T) {
	p := &scriptedStream{turns: [][]gw.ChatResponseChunk{
		{toolChunk("call_1", "get_weather", ""), toolChunk("", "", `{"city":`), toolChunk("", "", `"Paris"}`), finishChunk("tool_calls", 5, 2)},
	}}
	h := newStreamHarness(t, p)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	all := drain(t, h.postStreamBody(t, ctx, toolsBody(true)))
	assertOnlyWeatherToolOffered(t, p)

	acc := &sdkAccumulator{t: t}
	var added, argsDone, itemDone map[string]interface{}
	var deltas []string
	for _, ev := range all {
		acc.apply(ev)
		var m map[string]interface{}
		_ = json.Unmarshal([]byte(ev.data), &m)
		item, _ := m["item"].(map[string]interface{})
		switch ev.name {
		case "response.output_item.added":
			if item["type"] == "function_call" {
				added = item
			}
		case "response.function_call_arguments.delta":
			deltas = append(deltas, m["delta"].(string))
		case "response.function_call_arguments.done":
			argsDone = m
		case "response.output_item.done":
			if item["type"] == "function_call" {
				itemDone = item
			}
		}
	}
	if acc.terminal != "response.completed" {
		t.Fatalf("terminal = %s, events %v", acc.terminal, names(all))
	}
	if added == nil || added["call_id"] != "call_1" || added["name"] != "get_weather" || added["arguments"] != "" || added["status"] != "in_progress" {
		t.Fatalf("output_item.added item = %v", added)
	}
	if strings.Join(deltas, "|") != `{"city":|"Paris"}` {
		t.Fatalf("argument deltas = %q", deltas)
	}
	if argsDone == nil || argsDone["arguments"] != `{"city":"Paris"}` || argsDone["name"] != "get_weather" || argsDone["item_id"] != added["id"] {
		t.Fatalf("function_call_arguments.done = %v", argsDone)
	}
	if itemDone == nil || itemDone["call_id"] != "call_1" || itemDone["name"] != "get_weather" ||
		itemDone["arguments"] != `{"city":"Paris"}` || itemDone["status"] != "completed" {
		t.Fatalf("output_item.done item = %v", itemDone)
	}
	fc := functionCallItem(acc.final)
	if fc == nil || fc["call_id"] != "call_1" || fc["name"] != "get_weather" || fc["arguments"] != `{"city":"Paris"}` {
		t.Fatalf("final function_call item = %v", fc)
	}
}

// The flat OpenAI shape, reaching the handler without the REST transform
// (this harness has none, as a Connect JSON client has none), is a function
// tool whose function was discarded. It used to panic the handler: a 500
// "stream terminated by RST_STREAM". It is now a 400 that names the tool.
func TestResponsesFlatToolWithoutTransformIsRefusedNotPanicked(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", stream), func(t *testing.T) {
			p := &scriptedStream{}
			h := newStreamHarness(t, p)
			body := fmt.Sprintf(`{"model":%q,"stream":%t,"input":[{"type":"message","role":"ROLE_USER","content":[{"type":"text","text":"hi"}]}],`+
				`"tools":[{"type":"function","name":"f","description":"d","parameters":{"type":"object","properties":{}}}]}`, streamModelName, stream)
			resp, err := http.Post(h.url+"/v1/responses", "application/json", strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400: %s", resp.StatusCode, raw)
			}
			if !strings.Contains(string(raw), "tools[0]") || strings.Contains(string(raw), "RST_STREAM") {
				t.Fatalf("error does not name the tool: %s", raw)
			}
			if sc, cc := p.counts(); sc != 0 || cc != 0 {
				t.Fatalf("provider was called (stream=%d chat=%d) for a refused request", sc, cc)
			}
		})
	}
}
