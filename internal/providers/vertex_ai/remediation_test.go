package vertex_ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"golang.org/x/oauth2"
)

func fakeVertex(t *testing.T, status int, body string, got *map[string]any) *Provider {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got != nil {
			*got = map[string]any{}
			if err := json.NewDecoder(r.Body).Decode(got); err != nil {
				t.Errorf("decode request: %v", err)
			}
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	p, err := NewProvider(Config{BaseURL: srv.URL, TokenSource: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "tok"})})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

const okVertex = `{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2}}`

func user(s string) gw.Message { return gw.NewMessage(gw.RoleUser, gw.Text(s)) }

func TestVertexRequestShape(t *testing.T) {
	var wire map[string]any
	p := fakeVertex(t, 200, okVertex, &wire)
	_, err := p.Chat(context.Background(), gw.ChatCompletionRequest{
		Model:      "gemini-2.5-pro",
		Sampling:   gw.SamplingParams{Temperature: 0, TemperatureConfigured: true, TopP: 0, TopPConfigured: true, Stop: []string{"END"}},
		Tools:      []gw.ToolDefinition{{Type: "function", Function: gw.ToolFunctionDef{Name: "get_weather"}}},
		ToolChoice: map[string]interface{}{"type": "function", "function": map[string]interface{}{"name": "get_weather"}},
		Messages: []gw.Message{
			gw.NewMessage(gw.RoleSystem, gw.Text("be brief")),
			gw.NewMessage(gw.RoleUser, gw.Text("look"), gw.ImageURL("data:image/png;base64,aW1hZ2U="), gw.ImageURL("gs://bucket/cat.jpg")),
			{Role: gw.RoleAssistant, ToolCalls: []gw.ToolCall{{ID: "call_0", Type: "function", Function: gw.ToolCallFunction{Name: "get_weather", Arguments: `{}`}}}},
			{Role: gw.RoleTool, ToolCallID: "call_0", Content: []gw.ContentPart{gw.Text(`{"t":1}`)}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if sys := wire["systemInstruction"].(map[string]any)["parts"].([]any); len(sys) != 1 || sys[0].(map[string]any)["text"] != "be brief" {
		t.Fatalf("systemInstruction = %v", wire["systemInstruction"])
	}
	contents := wire["contents"].([]any)
	if len(contents) != 3 {
		t.Fatalf("contents = %v", contents)
	}
	parts := contents[0].(map[string]any)["parts"].([]any)
	if len(parts) != 3 || parts[1].(map[string]any)["inlineData"].(map[string]any)["mimeType"] != "image/png" ||
		parts[2].(map[string]any)["fileData"].(map[string]any)["fileUri"] != "gs://bucket/cat.jpg" ||
		parts[2].(map[string]any)["fileData"].(map[string]any)["mimeType"] != "image/jpeg" {
		t.Fatalf("user parts = %v", parts)
	}
	fr := contents[2].(map[string]any)["parts"].([]any)[0].(map[string]any)["functionResponse"].(map[string]any)
	if fr["name"] != "get_weather" {
		t.Fatalf("functionResponse.name = %v", fr["name"])
	}
	gen := wire["generationConfig"].(map[string]any)
	if gen["temperature"] != float64(0) || gen["topP"] != float64(0) {
		t.Fatalf("explicit zero sampling dropped: %v", gen)
	}
	if stops, _ := gen["stopSequences"].([]any); len(stops) != 1 || stops[0] != "END" {
		t.Fatalf("stopSequences = %v", gen["stopSequences"])
	}
	fcc := wire["toolConfig"].(map[string]any)["functionCallingConfig"].(map[string]any)
	if fcc["mode"] != "ANY" || fcc["allowedFunctionNames"].([]any)[0] != "get_weather" {
		t.Fatalf("toolConfig = %v", wire["toolConfig"])
	}
}

func TestVertexRejectsUntypedRemoteImage(t *testing.T) {
	p := fakeVertex(t, 200, okVertex, nil)
	_, err := p.Chat(context.Background(), gw.ChatCompletionRequest{Model: "gemini", Messages: []gw.Message{gw.NewMessage(gw.RoleUser, gw.ImageURL("https://img.example/render?id=1"))}})
	if connect.CodeOf(err) != connect.CodeInvalidArgument || strings.Contains(err.Error(), "img.example") {
		t.Fatalf("err = %v", err)
	}
}

func TestVertexUnaryFinishReason(t *testing.T) {
	for body, want := range map[string]string{
		`{"candidates":[{"content":{"parts":[{"text":"x"}]},"finishReason":"MAX_TOKENS"}]}`:               "length",
		`{"candidates":[{"content":{"parts":[{"text":"x"}]},"finishReason":"FINISH_REASON_MAX_TOKENS"}]}`: "length",
		`{"candidates":[{"content":{"parts":[{"text":"x"}]},"finishReason":"SAFETY"}]}`:                   "content_filter",
		`{"candidates":[{"content":{"parts":[{"functionCall":{"name":"f"}}]},"finishReason":"STOP"}]}`:    "tool_calls",
		`{"candidates":[{"content":{"parts":[{"text":"x"}]},"finishReason":"STOP"}]}`:                     "stop",
		`{"promptFeedback":{"blockReason":"SAFETY"}}`:                                                     "content_filter",
	} {
		p := fakeVertex(t, 200, body, nil)
		resp, err := p.Chat(context.Background(), gw.ChatCompletionRequest{Model: "gemini", Messages: []gw.Message{user("hi")}})
		if err != nil {
			t.Fatal(err)
		}
		if got := resp.Choices[0].FinishReason; got != want {
			t.Errorf("%s: finish = %q, want %q", body, got, want)
		}
	}
}

func TestVertexStreamFinishReasonAndTruncation(t *testing.T) {
	p := fakeVertex(t, 200, vertexStreamNoThoughts, nil)
	finish := ""
	err := p.ChatStream(context.Background(), gw.ChatCompletionRequest{Model: "gemini", Messages: []gw.Message{user("hi")}}, func(c gw.ChatResponseChunk) error {
		for _, ch := range c.Choices {
			if ch.FinishReason != "" {
				finish = ch.FinishReason
			}
		}
		return nil
	})
	if err != nil || finish != "stop" {
		t.Fatalf("finish=%q err=%v", finish, err)
	}

	p = fakeVertex(t, 200, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"Par\"}]}}]}\n\n", nil)
	err = p.ChatStream(context.Background(), gw.ChatCompletionRequest{Model: "gemini", Messages: []gw.Message{user("hi")}}, func(gw.ChatResponseChunk) error { return nil })
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated stream err = %v", err)
	}
}

func TestVertexUpstreamErrorsAreTyped(t *testing.T) {
	const body = `{"error":{"code":400,"message":"Request contains an invalid argument.","status":"INVALID_ARGUMENT"}}`
	p := fakeVertex(t, 400, body, nil)
	req := gw.ChatCompletionRequest{Model: "gemini", Messages: []gw.Message{user("hi")}}
	_, unaryErr := p.Chat(context.Background(), req)
	streamErr := p.ChatStream(context.Background(), req, func(gw.ChatResponseChunk) error { return nil })
	for name, err := range map[string]error{"unary": unaryErr, "stream": streamErr} {
		up, ok := gw.AsUpstreamError(err)
		if !ok || up.StatusCode != 400 || up.Type != "INVALID_ARGUMENT" || up.Provider != "vertex-ai" || up.Message != "Request contains an invalid argument." {
			t.Errorf("%s: err = %v (%+v)", name, err, up)
		}
	}
}

func TestStreamParallelToolCalls(t *testing.T) {
	body := "data: " + `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"weather","args":{}}}]}}]}` + "\n\n" +
		"data: " + `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"time","args":{}}}]}}]}` + "\n\n" +
		"data: " + `{"candidates":[{"finishReason":"STOP"}]}` + "\n\n"
	p := fakeVertex(t, 200, body, nil)
	var ids, finishes []string
	err := p.ChatStream(context.Background(), gw.ChatCompletionRequest{Model: "gemini", Messages: []gw.Message{gw.NewMessage(gw.RoleUser, gw.Text("weather and time"))}}, func(chunk gw.ChatResponseChunk) error {
		for _, choice := range chunk.Choices {
			for _, call := range choice.Delta.ToolCalls {
				ids = append(ids, call.ID)
			}
			if choice.FinishReason != "" {
				finishes = append(finishes, choice.FinishReason)
			}
		}
		return nil
	})
	if err != nil || len(ids) != 2 || ids[0] == "" || ids[1] == "" || ids[0] == ids[1] || len(finishes) != 1 || finishes[0] != "tool_calls" {
		t.Fatalf("ids=%v finish reasons=%v error=%v", ids, finishes, err)
	}
}

func TestParallelToolResultsReturnInCallOrder(t *testing.T) {
	var wire map[string]any
	p := fakeVertex(t, 200, okVertex, &wire)
	_, err := p.Chat(context.Background(), gw.ChatCompletionRequest{Model: "gemini", Messages: []gw.Message{
		gw.NewMessage(gw.RoleUser, gw.Text("weather")),
		{Role: gw.RoleAssistant, ToolCalls: []gw.ToolCall{
			{ID: "a", Function: gw.ToolCallFunction{Name: "weather", Arguments: "{}"}},
			{ID: "b", Function: gw.ToolCallFunction{Name: "weather", Arguments: "{}"}},
		}},
		{Role: gw.RoleTool, ToolCallID: "b", Content: []gw.ContentPart{gw.Text("rain")}},
		{Role: gw.RoleTool, ToolCallID: "a", Content: []gw.ContentPart{gw.Text("su"), gw.Text("n")}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	contents := wire["contents"].([]any)
	if len(contents) != 3 {
		t.Fatalf("sent %d turns, want 3", len(contents))
	}
	turn := contents[2].(map[string]any)
	parts := turn["parts"].([]any)
	if turn["role"] != "user" || len(parts) != 2 {
		t.Fatalf("result turn = %#v", turn)
	}
	for i, want := range []string{"sun", "rain"} {
		response := parts[i].(map[string]any)["functionResponse"].(map[string]any)
		if response["name"] != "weather" || response["response"].(map[string]any)["result"] != want {
			t.Fatalf("result %d = %#v", i, response)
		}
	}
}
