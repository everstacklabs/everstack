package v1

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
)

// tool_choice on the Responses API. The handler used to drop it: the proto
// message was decoded and never copied to the request the model sees, so
// "required" and a named function were silently "auto".

func specificTool(typ, name string) *gatewaypb.ToolChoice {
	tool := &gatewaypb.Tool{Type: typ}
	if name != "" {
		tool.Function = &gatewaypb.ToolFunctionDef{Name: name}
	}
	return &gatewaypb.ToolChoice{Choice: &gatewaypb.ToolChoice_SpecificTool{SpecificTool: tool}}
}

func modeChoice(mode string) *gatewaypb.ToolChoice {
	return &gatewaypb.ToolChoice{Choice: &gatewaypb.ToolChoice_Mode{Mode: mode}}
}

func functionChoice(name string) map[string]interface{} {
	return map[string]interface{}{"type": "function", "function": map[string]interface{}{"name": name}}
}

func TestResponseToolChoiceConversion(t *testing.T) {
	cases := []struct {
		name string
		in   *gatewaypb.ToolChoice
		want interface{}
	}{
		{"unset", nil, nil},
		{"empty message", &gatewaypb.ToolChoice{}, nil},
		{"auto", modeChoice("auto"), "auto"},
		{"none", modeChoice("none"), "none"},
		{"required", modeChoice("required"), "required"},
		{"unknown mode", modeChoice("sometimes"), nil},
		{"empty mode", modeChoice(""), nil},
		{"function", specificTool("function", "f"), functionChoice("f")},
		{"untyped function", specificTool("", "f"), functionChoice("f")},
		{"function without a name", specificTool("function", ""), nil},
		{"hosted tool", specificTool("web_search", ""), nil},
		{"hosted tool with a name", specificTool("custom", "grep"), nil},
		{"nil specific tool", &gatewaypb.ToolChoice{Choice: &gatewaypb.ToolChoice_SpecificTool{}}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := responseToolChoice(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("responseToolChoice = %#v, want %#v", got, tc.want)
			}
			req := convertProtoToResponseRequest(&gatewaypb.CreateResponseRequest{Model: "m", ToolChoice: tc.in})
			if !reflect.DeepEqual(req.ToolChoice, tc.want) {
				t.Fatalf("request tool choice = %#v, want %#v", req.ToolChoice, tc.want)
			}
		})
	}
}

// choiceBody is a proto-shaped request (what the REST transform produces)
// with the given tool_choice JSON, with or without a function tool.
func choiceBody(stream, withTools bool, toolChoice string) string {
	tools := ""
	if withTools {
		tools = `"tools":[{"type":"function","function":{"name":"get_weather","description":"d","parameters":{"type":"object","properties":{}}}},{"type":"web_search"}],`
	}
	return fmt.Sprintf(`{"model":%q,"stream":%t,%s"tool_choice":%s,"input":[{"type":"message","role":"ROLE_USER","content":[{"type":"text","text":"hi"}]}]}`,
		streamModelName, stream, tools, toolChoice)
}

func offeredToolChoice(t *testing.T, p *scriptedStream) interface{} {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.requests) != 1 {
		t.Fatalf("provider saw %d requests, want 1", len(p.requests))
	}
	return p.requests[0].ToolChoice
}

// End to end, unary and streaming: the choice the caller made is the choice
// the model is given. With no function tool to choose from there is none,
// whatever was sent (providers refuse a tool choice without tools).
func TestResponsesFallbackHonoursToolChoice(t *testing.T) {
	cases := []struct {
		name, toolChoice string
		withTools        bool
		want             interface{}
	}{
		{"auto", `{"mode":"auto"}`, true, "auto"},
		{"none", `{"mode":"none"}`, true, "none"},
		{"required", `{"mode":"required"}`, true, "required"},
		{"function", `{"specific_tool":{"type":"function","function":{"name":"get_weather"}}}`, true, functionChoice("get_weather")},
		{"hosted tool", `{"specific_tool":{"type":"web_search"}}`, true, nil},
		{"openai object the gateway ignores", `{"type":"web_search"}`, true, nil},
		{"absent", `null`, true, nil},
		{"required without tools", `{"mode":"required"}`, false, nil},
		{"auto without tools", `{"mode":"auto"}`, false, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name+"/unary", func(t *testing.T) {
			p := &scriptedStream{}
			h := newStreamHarness(t, p)
			if final := h.postUnary(t, choiceBody(false, tc.withTools, tc.toolChoice)); final["status"] != "completed" {
				t.Fatalf("status = %v: %v", final["status"], final)
			}
			if got := offeredToolChoice(t, p); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("tool choice given to the model = %#v, want %#v", got, tc.want)
			}
		})
		t.Run(tc.name+"/stream", func(t *testing.T) {
			p := &scriptedStream{turns: [][]gw.ChatResponseChunk{{textChunk("Hello"), finishChunk("stop", 7, 3)}}}
			h := newStreamHarness(t, p)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			all := drain(t, h.postStreamBody(t, ctx, choiceBody(true, tc.withTools, tc.toolChoice)))
			if len(all) == 0 || all[len(all)-1].name != "response.completed" {
				t.Fatalf("events = %v, want a completed response", names(all))
			}
			if got := offeredToolChoice(t, p); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("tool choice given to the model = %#v, want %#v", got, tc.want)
			}
		})
	}
}
