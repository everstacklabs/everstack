package azure_openai

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

// A streamed tool call arrives as several deltas that share an index: the
// first carries id and name, the rest carry argument fragments. The adapter
// must keep that index so the shared assembler joins them into one call.
func TestChatStreamToolCallFragmentsAssembleIntoOneCall(t *testing.T) {
	events := []string{
		`{"id":"c1","created":1,"model":"gpt-4o","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"lookup","arguments":""}}]}}]}`,
		`{"id":"c1","created":1,"model":"gpt-4o","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"q\":"}}]}}]}`,
		`{"id":"c1","created":1,"model":"gpt-4o","choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"call_b","type":"function","function":{"name":"other","arguments":"{}"}}]}}]}`,
		`{"id":"c1","created":1,"model":"gpt-4o","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"x\"}"}}]}}]}`,
		`{"id":"c1","created":1,"model":"gpt-4o","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range events {
			fmt.Fprintf(w, "data: %s\n\n", e)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer ts.Close()

	p := NewProvider(Config{APIKey: "secret", BaseURL: ts.URL, APIVersion: "2024-10-21"})
	var final gw.ChatResponseChunk
	err := gw.StreamToolAttempt(func(push func(gw.ChatResponseChunk) error) error {
		return p.ChatStream(context.Background(), gw.ChatCompletionRequest{
			Model:    "gpt-4o",
			Stream:   true,
			Messages: []gw.Message{{Role: gw.RoleUser, Content: []gw.ContentPart{gw.Text("hi")}}},
		}, push)
	}, func(c gw.ChatResponseChunk) error {
		for _, ch := range c.Choices {
			if len(ch.Delta.ToolCalls) > 0 {
				final = c
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if len(final.Choices) != 1 {
		t.Fatalf("expected one choice with tool calls, got %+v", final)
	}
	calls := final.Choices[0].Delta.ToolCalls
	if len(calls) != 2 {
		t.Fatalf("expected 2 assembled tool calls, got %d: %+v", len(calls), calls)
	}
	if calls[0].ID != "call_a" || calls[0].Function.Name != "lookup" || calls[0].Function.Arguments != `{"q":"x"}` {
		t.Fatalf("first call assembled wrong: %+v", calls[0])
	}
	if calls[1].ID != "call_b" || calls[1].Function.Name != "other" || calls[1].Function.Arguments != `{}` {
		t.Fatalf("second call assembled wrong: %+v", calls[1])
	}
	if final.Choices[0].FinishReason != "tool_calls" {
		t.Fatalf("finish reason = %q", final.Choices[0].FinishReason)
	}
}
