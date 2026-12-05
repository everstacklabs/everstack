package api

import (
	"net/http"
	"testing"
)

// The OpenAI SDKs send Responses function tools flat (name on the tool);
// Chat Completions style nests them under "function". Both must reach the
// handler as the same tool, on both prefixes.
func TestResponsesAcceptsOpenAIFunctionTools(t *testing.T) {
	v1, alias, rec := realGatewayChain(t)
	cases := []struct{ name, tools string }{
		{"flat", `[{"type":"function","name":"get_time","description":"Current time.","strict":true,"parameters":{"type":"object","properties":{"zone":{"type":"string"}}}}]`},
		{"nested", `[{"type":"function","function":{"name":"get_time","description":"Current time.","strict":true,"parameters":{"type":"object","properties":{"zone":{"type":"string"}}}}}]`},
	}
	for _, tc := range cases {
		for _, ep := range []struct {
			name string
			h    http.Handler
			path string
		}{{"v1", v1, "/v1/responses"}, {"openai alias", alias, "/openai/v1/responses"}} {
			t.Run(tc.name+"/"+ep.name, func(t *testing.T) {
				body := `{"input":"Hello","model":"gpt-5.5","tools":` + tc.tools + `}`
				resp := doResponses(t, ep.h, ep.path, body, openAISDKHeaders())
				assertOpenAIResponseObject(t, resp)
				req := rec.last(t)
				assertOneUserMessage(t, req, "Hello")
				if len(req.Tools) != 1 {
					t.Fatalf("tools = %v, want one", req.Tools)
				}
				fn := req.Tools[0].GetFunction()
				if req.Tools[0].Type != "function" || fn.GetName() != "get_time" || fn.GetDescription() != "Current time." || !fn.GetStrict() {
					t.Fatalf("tool = %v", req.Tools[0])
				}
				props, _ := fn.GetParameters().AsMap()["properties"].(map[string]interface{})
				if _, ok := props["zone"]; !ok {
					t.Fatalf("parameters = %v", fn.GetParameters().AsMap())
				}
			})
		}
	}
}

func TestNormalizeResponsesToolLeavesOtherShapesAlone(t *testing.T) {
	for name, tool := range map[string]map[string]interface{}{
		"no name":      {"type": "function"},
		"not function": {"type": "web_search", "name": "x"},
		"nested":       {"type": "function", "name": "outer", "function": map[string]interface{}{"name": "inner"}},
	} {
		if normalizeResponsesTool(tool) {
			t.Fatalf("%s: tool was rewritten: %v", name, tool)
		}
	}
}

func TestResponsesAcceptsOpenAIToolChoice(t *testing.T) {
	v1, alias, rec := realGatewayChain(t)
	for _, ep := range []struct {
		path string
		h    http.Handler
	}{{"/v1/responses", v1}, {"/openai/v1/responses", alias}} {
		for _, tc := range []struct{ choice, mode, name string }{
			{`"none"`, "none", ""},
			{`{"type":"function","name":"get_time"}`, "", "get_time"},
			{`{"specific_tool":{"type":"function","function":{"name":"get_time"}}}`, "", "get_time"},
		} {
			t.Run(ep.path+"/"+tc.choice, func(t *testing.T) {
				body := `{"input":"Hello","model":"gpt-5.5","tools":[{"type":"function","name":"get_time"}],"tool_choice":` + tc.choice + `}`
				assertOpenAIResponseObject(t, doResponses(t, ep.h, ep.path, body, openAISDKHeaders()))
				got := rec.last(t).GetToolChoice()
				if got.GetMode() != tc.mode || got.GetSpecificTool().GetFunction().GetName() != tc.name {
					t.Fatalf("tool_choice = %v, want mode %q and name %q", got, tc.mode, tc.name)
				}
			})
		}
	}
}
