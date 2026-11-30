package cohere

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/retrypolicy"
)

func fakeCohere(t *testing.T, status int, body string, got *map[string]any) *Provider {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got != nil {
			*got = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(got)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return NewProvider(Config{BaseURL: srv.URL, APIKey: "k"})
}

// Cohere's error body is {"id":..,"message":..}. Every path returns a typed
// upstream error with the real status, so retry classification relies on
// the status, never on the "cohere error" text.
func TestCohereErrorsAreTyped(t *testing.T) {
	for _, status := range []int{302, 400, 401, 402, 429, 500} {
		p := fakeCohere(t, status, `{"id":"abc","message":"invalid request: model not found"}`, nil)
		req := gw.ChatCompletionRequest{Model: "command-a-03-2025", Messages: []gw.Message{gw.NewMessage(gw.RoleUser, gw.Text("hi"))}}
		_, chatErr := p.Chat(context.Background(), req)
		streamErr := p.ChatStream(context.Background(), req, func(gw.ChatResponseChunk) error { return nil })
		_, embedErr := p.Embed(context.Background(), gw.EmbeddingsRequest{Model: "embed-v4.0", Input: "x"})
		_, rerankErr := p.Rerank(context.Background(), gw.RerankRequest{Model: "rerank-v3.5", Query: "q", Documents: []string{"a"}})
		for name, err := range map[string]error{"chat": chatErr, "stream": streamErr, "embed": embedErr, "rerank": rerankErr} {
			up, ok := gw.AsUpstreamError(err)
			if !ok || up.StatusCode != status || up.Provider != "cohere" || up.Message != "invalid request: model not found" {
				t.Errorf("%s %d: err = %v (%+v)", name, status, err, up)
				continue
			}
			wantAuth := status == 401
			if got := retrypolicy.IsAuthenticationError(err); got != wantAuth {
				t.Errorf("%s %d: IsAuthenticationError = %v, want %v", name, status, got, wantAuth)
			}
		}
	}
}

func TestCohereSendsImageParts(t *testing.T) {
	var wire map[string]any
	p := fakeCohere(t, 200, `{"id":"r","finish_reason":"COMPLETE","message":{"role":"assistant","content":[{"type":"text","text":"a cat"}]}}`, &wire)
	_, err := p.Chat(context.Background(), gw.ChatCompletionRequest{Model: "command-a-vision-07-2025", Messages: []gw.Message{
		gw.NewMessage(gw.RoleSystem, gw.Text("be brief")),
		gw.NewMessage(gw.RoleUser, gw.Text("what is this"), gw.ImageURL("data:image/png;base64,aW1hZ2U="), gw.ImageURL("https://img.example/cat.jpg")),
	}})
	if err != nil {
		t.Fatal(err)
	}
	msgs := wire["messages"].([]any)
	if msgs[0].(map[string]any)["content"] != "be brief" {
		t.Fatalf("text-only messages must keep string content: %v", msgs[0])
	}
	parts, ok := msgs[1].(map[string]any)["content"].([]any)
	if !ok || len(parts) != 3 {
		t.Fatalf("parts = %v", parts)
	}
	if p0 := parts[0].(map[string]any); p0["type"] != "text" || p0["text"] != "what is this" {
		t.Fatalf("text part = %v", p0)
	}
	for i, want := range []string{"data:image/png;base64,aW1hZ2U=", "https://img.example/cat.jpg"} {
		part := parts[i+1].(map[string]any)
		if part["type"] != "image_url" || part["image_url"].(map[string]any)["url"] != want {
			t.Fatalf("image part %d = %v", i, part)
		}
	}
}

func TestCohereEmbedFloatResponse(t *testing.T) {
	for _, tc := range []struct {
		body  string
		valid bool
	}{
		{`{"embeddings":{"float":[[0.25,0.5]]}}`, true},
		{`{"embeddings":[[0.25,0.5]]}`, true},
		{`{}`, false}, {`{"embeddings":{"float":[[]]}}`, false},
	} {
		p := fakeCohere(t, 200, tc.body, nil)
		resp, err := p.Embed(context.Background(), gw.EmbeddingsRequest{Model: "embed-v4.0", Input: "hello"})
		if !tc.valid {
			if err == nil {
				t.Errorf("accepted empty vector: %s", tc.body)
			}
			continue
		}
		if err != nil || len(resp.Embedding) != 2 || resp.Embedding[0] != 0.25 || resp.Embedding[1] != 0.5 {
			t.Errorf("%s: embedding=%v err=%v", tc.body, resp.Embedding, err)
		}
	}
}
