package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// These tests post the tool shapes an OpenAI Responses client (the Codex
// CLI, the OpenAI SDKs) sends through the real compat wrappers, the real
// request transform and the real grpc-gateway, and look at the
// CreateResponseRequest the Connect handler receives.

// codexHeaders are what the Codex CLI authenticates with.
func codexHeaders() map[string]string {
	return map[string]string{"Authorization": "Bearer " + liveKey, "Accept": "application/json"}
}

// tool_choice is a string or an object in the Responses API; the proto field
// is a message. Every form has to decode, and the forms that name a mode or
// a function have to arrive as that mode or function.
func TestResponsesAcceptsEveryToolChoiceForm(t *testing.T) {
	v1, alias, rec := realGatewayChain(t)
	const tools = `"tools":[{"type":"function","function":{"name":"f","description":"d","parameters":{"type":"object","properties":{}}}}]`
	cases := []struct {
		name, toolChoice string
		wantMode         string
		wantFunction     string
	}{
		{"string auto", `"auto"`, "auto", ""},
		{"string none", `"none"`, "none", ""},
		{"string required", `"required"`, "required", ""},
		{"responses function object", `{"type":"function","name":"f"}`, "", "f"},
		{"chat function object", `{"type":"function","function":{"name":"f"}}`, "", "f"},
		{"allowed tools object", `{"type":"allowed_tools","mode":"required","tools":[{"type":"function","name":"f"}]}`, "required", ""},
		{"allowed tools object without a mode", `{"type":"allowed_tools","tools":[{"type":"function","name":"f"}]}`, "auto", ""},
		// The proto message, as the SDKs and existing clients send it.
		{"proto mode message", `{"mode":"required"}`, "required", ""},
		{"proto specific tool, proto name", `{"specific_tool":{"type":"function","function":{"name":"f"}}}`, "", "f"},
		{"proto specific tool, json name", `{"specificTool":{"type":"function","function":{"name":"f"}}}`, "", "f"},
		// A choice naming a tool the gateway does not run decodes, as it
		// always has, to no choice.
		{"hosted tool object", `{"type":"web_search"}`, "", ""},
		{"mcp tool object", `{"type":"mcp","server_label":"docs","name":"search"}`, "", ""},
		{"custom tool object", `{"type":"custom","name":"grep"}`, "", ""},
		{"empty object", `{}`, "", ""},
	}
	for _, tc := range cases {
		for _, ep := range []struct {
			name string
			h    http.Handler
			path string
		}{{"v1", v1, "/v1/responses"}, {"openai alias", alias, "/openai/v1/responses"}} {
			t.Run(tc.name+"/"+ep.name, func(t *testing.T) {
				body := `{"model":"gpt-5.4","input":"hi",` + tools + `,"tool_choice":` + tc.toolChoice + `}`
				resp := doResponses(t, ep.h, ep.path, body, codexHeaders())
				if resp.Code != http.StatusOK {
					t.Fatalf("status %d: %s", resp.Code, resp.Body.String())
				}
				got := rec.last(t).GetToolChoice()
				if got.GetMode() != tc.wantMode {
					t.Fatalf("mode = %q, want %q (tool_choice %v)", got.GetMode(), tc.wantMode, got)
				}
				if got.GetSpecificTool().GetFunction().GetName() != tc.wantFunction {
					t.Fatalf("specific tool = %v, want function %q", got.GetSpecificTool(), tc.wantFunction)
				}
				if tc.wantFunction != "" && got.GetSpecificTool().GetType() != "function" {
					t.Fatalf("specific tool type = %q, want function", got.GetSpecificTool().GetType())
				}
			})
		}
	}
}

// A request without tool_choice, or with a null one, carries none.
func TestResponsesAbsentToolChoiceStaysAbsent(t *testing.T) {
	v1, _, rec := realGatewayChain(t)
	for _, body := range []string{
		`{"model":"gpt-5.4","input":"hi"}`,
		`{"model":"gpt-5.4","input":"hi","tool_choice":null}`,
	} {
		resp := doResponses(t, v1, "/v1/responses", body, codexHeaders())
		if resp.Code != http.StatusOK {
			t.Fatalf("status %d: %s", resp.Code, resp.Body.String())
		}
		if tc := rec.last(t).GetToolChoice(); tc != nil {
			t.Fatalf("tool_choice = %v, want none (body %s)", tc, body)
		}
	}
}

// A tool_choice already in the proto shape, and one naming a tool the
// gateway does not run, are forwarded byte for byte.
func TestResponsesProtoShapedToolChoiceUnchanged(t *testing.T) {
	const head = `{"model":"gpt-5.5","input":[{"type":"message","role":"ROLE_USER","content":[{"type":"text","text":"Hello"}]}],"tool_choice":`
	for _, choice := range []string{
		`{"mode":"auto"}`,
		`{"specific_tool":{"type":"function","function":{"name":"f"}}}`,
		`{"specificTool":{"type":"function","function":{"name":"f"}}}`,
		`{"type":"web_search"}`,
		`{}`,
		`null`,
	} {
		body := head + choice + `}`
		req := newJSONRequest(t, body)
		if got := readBody(t, transformResponsesRequest(req)); got != body {
			t.Fatalf("body was rewritten:\n got %s\nwant %s", got, body)
		}
	}
}

// The request the Codex CLI makes: a string tool_choice next to flat
// function tools and hosted tools. Before, the string failed the decode with
// a 400 "unexpected token".
func TestResponsesCodexRequestDecodes(t *testing.T) {
	v1, alias, rec := realGatewayChain(t)
	body := `{"model":"gpt-5.4","instructions":"You are Codex.","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}],` +
		`"tool_choice":"auto","parallel_tool_calls":true,"store":false,"stream":true,"tools":[` +
		`{"type":"function","name":"shell","description":"run","strict":false,"parameters":{"type":"object","properties":{}}},` +
		`{"type":"namespace","name":"mcp__docs","description":"docs","tools":[{"type":"function","name":"search","parameters":{"type":"object"}}]},` +
		`{"type":"web_search","external_web_access":true}]}`
	for _, ep := range []struct {
		name string
		h    http.Handler
		path string
	}{{"v1", v1, "/v1/responses"}, {"openai alias", alias, "/openai/v1/responses"}} {
		t.Run(ep.name, func(t *testing.T) {
			resp := doResponses(t, ep.h, ep.path, body, codexHeaders())
			if resp.Code != http.StatusOK || !strings.HasPrefix(resp.Header().Get("Content-Type"), "text/event-stream") {
				t.Fatalf("status %d content-type %q: %s", resp.Code, resp.Header().Get("Content-Type"), resp.Body.String())
			}
			req := rec.last(t)
			if req.GetToolChoice().GetMode() != "auto" {
				t.Fatalf("tool_choice = %v, want mode auto", req.GetToolChoice())
			}
			var got []string
			for _, tool := range req.GetTools() {
				got = append(got, tool.GetType()+":"+tool.GetFunction().GetName())
			}
			// The namespace's function is offered under its flattened name.
			if want := "function:shell,function:mcp__docs__search,web_search:"; strings.Join(got, ",") != want {
				t.Fatalf("tools = %v, want %s", got, want)
			}
			assertOneUserMessage(t, req, "hi")
		})
	}
}

// The Responses API puts a function tool's name, description and parameters
// at the top level of the tool; Chat Completions nests them under
// "function". Both have to reach the handler as the same function tool.
func TestResponsesAcceptsFlatAndNestedFunctionTools(t *testing.T) {
	v1, alias, rec := realGatewayChain(t)
	cases := []struct{ name, tool string }{
		{"flat responses shape", `{"type":"function","name":"f","description":"d","strict":false,"parameters":{"type":"object","properties":{"q":{"type":"string"}}}}`},
		{"nested chat shape", `{"type":"function","function":{"name":"f","description":"d","parameters":{"type":"object","properties":{"q":{"type":"string"}}}}}`},
	}
	for _, tc := range cases {
		for _, ep := range []struct {
			name string
			h    http.Handler
			path string
		}{{"v1", v1, "/v1/responses"}, {"openai alias", alias, "/openai/v1/responses"}} {
			t.Run(tc.name+"/"+ep.name, func(t *testing.T) {
				body := `{"model":"gpt-5.4","input":"hi","tools":[` + tc.tool + `]}`
				resp := doResponses(t, ep.h, ep.path, body, codexHeaders())
				if resp.Code != http.StatusOK {
					t.Fatalf("status %d: %s", resp.Code, resp.Body.String())
				}
				tools := rec.last(t).GetTools()
				if len(tools) != 1 {
					t.Fatalf("tools = %v, want one", tools)
				}
				fn := tools[0].GetFunction()
				if tools[0].GetType() != "function" || fn.GetName() != "f" || fn.GetDescription() != "d" {
					t.Fatalf("tool = %v, want function f", tools[0])
				}
				props, _ := fn.GetParameters().AsMap()["properties"].(map[string]interface{})
				if _, ok := props["q"]; !ok {
					t.Fatalf("parameters = %v, want the q property", fn.GetParameters().AsMap())
				}
			})
		}
	}
}

// A request whose tools are already in the nested shape is forwarded byte
// for byte, and so is one with no tools.
func TestResponsesNestedToolsUnchanged(t *testing.T) {
	for _, body := range []string{
		`{"model":"gpt-5.5","input":[{"type":"message","role":"ROLE_USER","content":[{"type":"text","text":"Hello"}]}],"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object"}}}]}`,
		`{"model":"gpt-5.5","input":[{"type":"message","role":"ROLE_USER","content":[{"type":"text","text":"Hello"}]}],"builtin_tools":[{"type":"web_search","web_search":{"max_results":3}}]}`,
		`{"model":"gpt-5.5","input":[{"type":"message","role":"ROLE_USER","content":[{"type":"text","text":"Hello"}]}],"tools":[{"type":"web_search","external_web_access":true}]}`,
		`{"model":"gpt-5.5","input":[{"type":"message","role":"ROLE_USER","content":[{"type":"text","text":"Hello"}]}],"tools":"not a list"}`,
	} {
		req := newJSONRequest(t, body)
		if got := readBody(t, transformResponsesRequest(req)); got != body {
			t.Fatalf("body was rewritten:\n got %s\nwant %s", got, body)
		}
	}
}

// The tools the Codex CLI was seen sending: flat function tools next to
// hosted ones. The hosted tools keep their type and position and must not
// break the decode; the function tools arrive whole.
func TestResponsesCodexToolListDecodes(t *testing.T) {
	v1, _, rec := realGatewayChain(t)
	body := `{"model":"gpt-5.4","input":"hi","parallel_tool_calls":true,"tools":[` +
		`{"type":"function","name":"shell","description":"run","strict":false,"parameters":{"type":"object","properties":{}}},` +
		`{"type":"namespace","name":"mcp__docs","description":"docs","tools":[{"type":"function","name":"search","parameters":{"type":"object"}}]},` +
		`{"type":"web_search","external_web_access":true},` +
		`{"type":"function","name":"update_plan","description":"plan","parameters":{"type":"object","properties":{}}}]}`
	resp := doResponses(t, v1, "/v1/responses", body, codexHeaders())
	if resp.Code != http.StatusOK {
		t.Fatalf("status %d: %s", resp.Code, resp.Body.String())
	}
	var got []string
	for _, tool := range rec.last(t).GetTools() {
		got = append(got, tool.GetType()+":"+tool.GetFunction().GetName())
	}
	if want := "function:shell,function:mcp__docs__search,web_search:,function:update_plan"; strings.Join(got, ",") != want {
		t.Fatalf("tools = %v, want %s", got, want)
	}
}

// A flat function tool with no name keeps its position, so the handler's
// refusal names the tool the caller sent; and that refusal reaches an OpenAI
// client as a 400 invalid_request_error, streaming or not.
func TestResponsesNamelessFunctionToolIsAnOpenAI400(t *testing.T) {
	v1, _, rec := realGatewayChain(t)
	body := `{"model":"gpt-5.4","input":"hi","tools":[{"type":"web_search"},{"type":"function","description":"no name"}]}`
	if resp := doResponses(t, v1, "/v1/responses", body, codexHeaders()); resp.Code != http.StatusOK {
		t.Fatalf("status %d: %s", resp.Code, resp.Body.String())
	}
	tools := rec.last(t).GetTools()
	if len(tools) != 2 || tools[1].GetType() != "function" || tools[1].GetFunction().GetName() != "" {
		t.Fatalf("tools = %v, want the nameless function still at index 1", tools)
	}

	// What the gateway handler answers for it (see validateResponseTools).
	const refusal = `{"error":{"code":3,"message":"tools[1]: a function tool needs a name"}}`
	gateway := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, refusal)
	})
	chain, _ := responsesChain(newKeyStore(), gateway, true)
	for _, stream := range []string{"false", "true"} {
		resp := doResponses(t, chain, "/v1/responses", `{"model":"gpt-5.4","input":"hi","stream":`+stream+`,"tools":[{"type":"function"}]}`, bearer(liveKey))
		out := resp.Body.String()
		if resp.Code != http.StatusBadRequest || !strings.Contains(out, `"type":"invalid_request_error"`) || !strings.Contains(out, "tools[1]") {
			t.Fatalf("stream=%s: status %d body %s, want a 400 invalid_request_error naming tools[1]", stream, resp.Code, out)
		}
	}
}

func newJSONRequest(t *testing.T, body string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func readBody(t *testing.T, r *http.Request) string {
	t.Helper()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
