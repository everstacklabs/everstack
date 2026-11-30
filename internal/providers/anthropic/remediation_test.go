package anthropic

import (
	"connectrpc.com/connect"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

func intPtr(v int) *int { return &v }

// System messages go to the top-level system parameter, in order, and never
// appear as user turns. A system message placed between an assistant tool_use
// turn and its tool result is hoisted too, so the tool result still directly
// follows the tool_use turn.
func TestToClaudeSendsSystemMessagesAsTopLevelSystem(t *testing.T) {
	p := &Provider{apiKey: "k"}
	out, err := p.toClaude(gw.ChatCompletionRequest{
		Model: "claude",
		Messages: []gw.Message{
			gw.NewMessage(gw.RoleSystem, gw.Text("be brief")),
			gw.NewMessage(gw.RoleSystem, gw.Text("answer in French")),
			gw.NewMessage(gw.RoleUser, gw.Text("weather?")),
			{Role: gw.RoleAssistant, ToolCalls: []gw.ToolCall{{ID: "toolu_1", Type: "function", Function: gw.ToolCallFunction{Name: "weather", Arguments: `{"city":"Paris"}`}}}},
			gw.NewMessage(gw.RoleSystem, gw.Text("tools are slow today")),
			{Role: gw.RoleTool, ToolCallID: "toolu_1", Content: []gw.ContentPart{gw.Text("sunny")}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(out)
	var wire struct {
		System []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"system"`
		Messages []struct {
			Role    string           `json:"role"`
			Content []map[string]any `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		t.Fatal(err)
	}
	if len(wire.System) != 3 || wire.System[0].Text != "be brief" || wire.System[1].Text != "answer in French" || wire.System[2].Text != "tools are slow today" {
		t.Fatalf("system = %+v\nbody=%s", wire.System, body)
	}
	for _, s := range wire.System {
		if s.Type != "text" {
			t.Fatalf("system block type = %q", s.Type)
		}
	}
	if len(wire.Messages) != 3 {
		t.Fatalf("messages = %s", body)
	}
	roles := []string{wire.Messages[0].Role, wire.Messages[1].Role, wire.Messages[2].Role}
	if roles[0] != "user" || roles[1] != "assistant" || roles[2] != "user" {
		t.Fatalf("roles = %v", roles)
	}
	if len(wire.Messages[0].Content) != 1 || wire.Messages[0].Content[0]["text"] != "weather?" {
		t.Fatalf("first user turn = %+v", wire.Messages[0].Content)
	}
	if len(wire.Messages[2].Content) != 1 || wire.Messages[2].Content[0]["type"] != "tool_result" {
		t.Fatalf("tool result turn = %+v", wire.Messages[2].Content)
	}
}

func TestToClaudeRejectsNonTextSystemContent(t *testing.T) {
	p := &Provider{apiKey: "k"}
	_, err := p.toClaude(gw.ChatCompletionRequest{Model: "claude", Messages: []gw.Message{
		gw.NewMessage(gw.RoleSystem, gw.ImageURL("data:image/png;base64,aW1hZ2U=")),
		gw.NewMessage(gw.RoleUser, gw.Text("hi")),
	}})
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("expected invalid argument for a system image, got %v", err)
	}
}

func TestToClaudeRaisesDefaultMaxTokensAboveThinkingBudget(t *testing.T) {
	p := &Provider{apiKey: "k"}
	out, err := p.toClaude(gw.ChatCompletionRequest{Model: "claude", Sampling: gw.SamplingParams{ReasoningBudget: intPtr(16000)}, Messages: []gw.Message{gw.NewMessage(gw.RoleUser, gw.Text("hi"))}})
	if err != nil {
		t.Fatal(err)
	}
	if out.MaxTokens <= 16000 {
		t.Fatalf("max_tokens = %d, must exceed budget 16000", out.MaxTokens)
	}
	// A caller-set max_tokens is never changed: the upstream error is the
	// caller's to see.
	out, err = p.toClaude(gw.ChatCompletionRequest{Model: "claude", Sampling: gw.SamplingParams{MaxTokens: 4000, ReasoningBudget: intPtr(16000)}, Messages: []gw.Message{gw.NewMessage(gw.RoleUser, gw.Text("hi"))}})
	if err != nil {
		t.Fatal(err)
	}
	if out.MaxTokens != 4000 {
		t.Fatalf("explicit max_tokens changed to %d", out.MaxTokens)
	}
	// Small budgets keep the default.
	out, _ = p.toClaude(gw.ChatCompletionRequest{Model: "claude", Sampling: gw.SamplingParams{ReasoningBudget: intPtr(2048)}, Messages: []gw.Message{gw.NewMessage(gw.RoleUser, gw.Text("hi"))}})
	if out.MaxTokens != 8192 {
		t.Fatalf("max_tokens = %d, want default 8192", out.MaxTokens)
	}
}

func TestClaudeFinishReasonMapping(t *testing.T) {
	cases := map[string]string{
		"end_turn":                      "stop",
		"stop_sequence":                 "stop",
		"tool_use":                      "tool_calls",
		"max_tokens":                    "length",
		"model_context_window_exceeded": "length",
		"refusal":                       "content_filter",
		"pause_turn":                    "length",
	}
	for stop, want := range cases {
		for _, stream := range []bool{false, true} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if stream {
					w.Write([]byte("data: {\"type\":\"message_start\",\"message\":{\"id\":\"m\",\"model\":\"c\",\"usage\":{\"input_tokens\":1}}}\n\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"" + stop + "\"},\"usage\":{\"output_tokens\":1}}\n\ndata: {\"type\":\"message_stop\"}\n\n"))
					return
				}
				w.Write([]byte(`{"id":"m","content":[{"type":"text","text":"x"}],"stop_reason":"` + stop + `","usage":{"input_tokens":1,"output_tokens":1}}`))
			}))
			p := NewProvider(Config{BaseURL: srv.URL, APIKey: "k"})
			req := gw.ChatCompletionRequest{Model: "c", Messages: []gw.Message{gw.NewMessage(gw.RoleUser, gw.Text("hi"))}}
			got := ""
			var err error
			if stream {
				err = p.ChatStream(context.Background(), req, func(c gw.ChatResponseChunk) error {
					for _, ch := range c.Choices {
						if ch.FinishReason != "" {
							got = ch.FinishReason
						}
					}
					return nil
				})
			} else {
				var resp gw.ChatCompletionResponse
				resp, err = p.Chat(context.Background(), req)
				if err == nil {
					got = resp.Choices[0].FinishReason
				}
			}
			srv.Close()
			if err != nil || got != want {
				t.Errorf("stop_reason %s stream=%v: got %q err=%v, want %q", stop, stream, got, err, want)
			}
		}
	}
}

func TestClaudeUpstreamErrorsAreTyped(t *testing.T) {
	for _, status := range []int{400, 401, 429, 529} {
		for _, stream := range []bool{false, true} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				w.Write([]byte(`{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: too large"}}`))
			}))
			p := NewProvider(Config{BaseURL: srv.URL, APIKey: "k"})
			req := gw.ChatCompletionRequest{Model: "c", Messages: []gw.Message{gw.NewMessage(gw.RoleUser, gw.Text("hi"))}}
			var err error
			if stream {
				err = p.ChatStream(context.Background(), req, func(gw.ChatResponseChunk) error { return nil })
			} else {
				_, err = p.Chat(context.Background(), req)
			}
			srv.Close()
			up, ok := gw.AsUpstreamError(err)
			if !ok {
				t.Fatalf("status %d stream=%v: untyped error %v", status, stream, err)
			}
			if up.StatusCode != status || up.Provider != "anthropic" || up.Message != "max_tokens: too large" || up.Type != "invalid_request_error" {
				t.Fatalf("status %d stream=%v: got %+v", status, stream, up)
			}
		}
	}
}

func TestStreamErrorBeforeFirstOutput(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte("event: error\ndata: " + `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}` + "\n\n"))
	}))
	defer srv.Close()
	p := NewProvider(Config{BaseURL: srv.URL, APIKey: "k"})
	err := p.ChatStream(context.Background(), gw.ChatCompletionRequest{Model: "claude", Messages: []gw.Message{gw.NewMessage(gw.RoleUser, gw.Text("hi"))}}, func(gw.ChatResponseChunk) error { t.Fatal("unexpected output"); return nil })
	up, ok := gw.AsUpstreamError(err)
	if !ok || up.StatusCode != 529 || up.Type != "overloaded_error" || up.Message != "busy" {
		t.Fatalf("unexpected stream error: %v", err)
	}
}
