package openai

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/retention"
)

func TestZeroRetentionProviderWire(t *testing.T) {
	ctx := retention.WithPolicy(t.Context(), true)
	for _, model := range []string{"gpt-4o", "gpt-6-astra"} {
		for _, streaming := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%v", model, streaming), func(t *testing.T) {
				var calls atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
						return
					}
					if store, ok := body["store"].(bool); !ok || store {
						t.Errorf("store must be explicit false: %#v", body["store"])
					}
					if _, ok := body["metadata"]; ok {
						t.Error("request metadata sent upstream")
					}
					if streaming {
						w.Header().Set("Content-Type", "text/event-stream")
						if r.URL.Path == "/responses" {
							fmt.Fprintf(w, "event: response.completed\ndata: %s\n\n", reasoningFinalResponseJSON)
						} else {
							fmt.Fprint(w, "data: {\"id\":\"test\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"answer\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
						}
					} else {
						w.Header().Set("Content-Type", "application/json")
						if r.URL.Path == "/responses" {
							fmt.Fprint(w, reasoningFinalResponseJSON)
						} else {
							fmt.Fprint(w, `{"id":"test","choices":[{"index":0,"message":{"role":"assistant","content":"answer"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`)
						}
					}
				}))
				defer server.Close()
				provider := NewProvider(Config{APIKey: "test", BaseURL: server.URL})
				request := gw.ChatCompletionRequest{Model: model, Messages: []gw.Message{{Role: gw.RoleUser, Content: []gw.ContentPart{gw.Text("private-canary")}}}, Metadata: map[string]any{"note": "private-canary"}, Stream: streaming}
				var err error
				if streaming {
					err = provider.ChatStream(ctx, request, func(gw.ChatResponseChunk) error { return nil })
				} else {
					_, err = provider.Chat(ctx, request)
				}
				if err != nil {
					t.Fatal(err)
				}
				if calls.Load() != 1 {
					t.Fatalf("calls=%d", calls.Load())
				}
			})
		}
	}
	ctx = retention.WithPolicy(t.Context(), false)
	req := toOAChatRequest(ctx, gw.ChatCompletionRequest{Model: "gpt-4o", Metadata: map[string]any{"note": "unchanged"}})
	if req.Store == nil || !*req.Store || req.Metadata["note"] != "unchanged" {
		t.Fatal("default metadata behavior changed")
	}
}
