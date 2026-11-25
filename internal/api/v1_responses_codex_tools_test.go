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
	if want := "function:shell,namespace:,web_search:,function:update_plan"; strings.Join(got, ",") != want {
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
