package vertex_ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"golang.org/x/oauth2"
)

func TestPartnerChatOnVertex(t *testing.T) {
	for _, spec := range []struct{ model, path, bodyModel string }{
		{"publishers/anthropic/models/claude-test@default", "/v1/projects/p/locations/r/publishers/anthropic/models/claude-test:rawPredict", ""},
		{"meta/llama-test", "/v1beta1/projects/p/locations/r/endpoints/openapi/chat/completions", "meta/llama-test"},
		{"mistral-large", "/v1/projects/p/locations/r/publishers/mistralai/models/mistral-large:rawPredict", "mistral-large"},
	} {
		for _, mode := range []string{"unary", "stream", "error", "stream-error"} {
			t.Run(spec.model+"/"+mode, func(t *testing.T) {
				stream := strings.HasPrefix(mode, "stream")
				failed := strings.HasSuffix(mode, "error")
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					path := spec.path
					if stream {
						path = strings.Replace(path, ":rawPredict", ":streamRawPredict", 1)
					}
					if r.URL.Path != path || r.Header.Get("Authorization") != "Bearer vertex-token" || r.Header.Get("x-api-key") != "" {
						t.Errorf("incorrect request path or authentication on %s", r.URL.Path)
					}
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
						return
					}
					if body["temperature"] != 0.5 || body["generationConfig"] != nil || body["contents"] != nil || body["messages"] == nil || body["tools"] == nil || (body["stream"] == true) != stream {
						t.Errorf("request body = %v", body)
					}
					if spec.bodyModel == "" {
						if body["model"] != nil || body["anthropic_version"] != "vertex-2023-10-16" {
							t.Errorf("Claude request = %v", body)
						}
					} else if body["model"] != spec.bodyModel || body["anthropic_version"] != nil {
						t.Errorf("chat model = %v", body["model"])
					}
					if failed {
						http.Error(w, `{"error":{"message":"unavailable"}}`, 503)
						return
					}
					if spec.bodyModel == "" {
						if !stream {
							fmt.Fprint(w, `{"id":"x","content":[{"type":"tool_use","id":"c","name":"clock","input":{}}],"stop_reason":"tool_use"}`)
							return
						}
						for _, data := range []string{
							`{"type":"message_start","message":{"id":"x","model":"claude-test"}}`,
							`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"c","name":"clock","input":{}}}`,
							`{"type":"content_block_stop","index":0}`,
							`{"type":"message_delta","delta":{"stop_reason":"tool_use"}}`, `{"type":"message_stop"}`,
						} {
							fmt.Fprintf(w, "data: %s\n\n", data)
						}
					} else if stream {
						fmt.Fprint(w, "data: "+`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"c","function":{"name":"clock","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`+"\n\ndata: [DONE]\n\n")
					} else {
						fmt.Fprint(w, `{"choices":[{"index":0,"message":{"role":"assistant","tool_calls":[{"id":"c","type":"function","function":{"name":"clock","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`)
					}
				}))
				defer srv.Close()
				p, err := NewProvider(Config{BaseURL: srv.URL + "/v1/projects/p/locations/r", TokenSource: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "vertex-token"})})
				if err != nil {
					t.Fatal(err)
				}
				req := gw.ChatCompletionRequest{Model: spec.model, Sampling: gw.SamplingParams{Temperature: 0.5}, Messages: []gw.Message{user("time?")}, Tools: []gw.ToolDefinition{{Type: "function", Function: gw.ToolFunctionDef{Name: "clock"}}}}
				var calls []gw.ToolCall
				if stream {
					err = p.ChatStream(context.Background(), req, func(ch gw.ChatResponseChunk) error {
						if ch.Model != spec.model {
							t.Errorf("chunk model=%q, want %q", ch.Model, spec.model)
						}
						for _, choice := range ch.Choices {
							calls = append(calls, choice.Delta.ToolCalls...)
						}
						return nil
					})
				} else {
					got, e := p.Chat(context.Background(), req)
					err = e
					if err == nil && got.Model != spec.model {
						t.Errorf("response model=%q, want %q", got.Model, spec.model)
					}
					if len(got.Choices) > 0 {
						calls = got.Choices[0].Message.ToolCalls
					}
				}
				if failed {
					up, ok := gw.AsUpstreamError(err)
					if !ok || up.StatusCode != 503 || up.Provider != "vertex-ai" {
						t.Fatalf("provider error = %v", err)
					}
					return
				}
				if err != nil || len(calls) != 1 || calls[0].Function.Name != "clock" {
					t.Fatalf("calls=%v err=%v", calls, err)
				}
			})
		}
	}
}
