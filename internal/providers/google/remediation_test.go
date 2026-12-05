package google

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
)

// fakeGemini records the last request body and answers with body/status.
func fakeGemini(t *testing.T, status int, body string, got *map[string]any) *httptest.Server {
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
	return srv
}

const okUnary = `{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2}}`

func userText(s string) gw.Message { return gw.NewMessage(gw.RoleUser, gw.Text(s)) }

// Two rounds of tool use with the same synthetic id (call_0): each function
// response must carry the function name of the call it answers, taken from
// the nearest preceding assistant turn.
func TestFunctionResponseUsesDeclaredFunctionName(t *testing.T) {
	var wire map[string]any
	srv := fakeGemini(t, 200, okUnary, &wire)
	p := NewProvider(Config{BaseURL: srv.URL, APIKey: "k"})
	msgs := []gw.Message{
		userText("weather then time"),
		{Role: gw.RoleAssistant, ToolCalls: []gw.ToolCall{{ID: "call_0", Type: "function", Function: gw.ToolCallFunction{Name: "get_weather", Arguments: `{"city":"Paris"}`}}}},
		{Role: gw.RoleTool, ToolCallID: "call_0", Content: []gw.ContentPart{gw.Text(`{"temp":20}`)}},
		{Role: gw.RoleAssistant, ToolCalls: []gw.ToolCall{{ID: "call_0", Type: "function", Function: gw.ToolCallFunction{Name: "get_time", Arguments: `{}`}}}},
		{Role: gw.RoleTool, ToolCallID: "call_0", Content: []gw.ContentPart{gw.Text("noon")}},
	}
	if _, err := p.Chat(context.Background(), gw.ChatCompletionRequest{Model: "gemini-2.5-flash", Messages: msgs}); err != nil {
		t.Fatal(err)
	}
	contents := wire["contents"].([]any)
	if len(contents) != 5 {
		t.Fatalf("contents = %v", contents)
	}
	names := []string{}
	for _, i := range []int{2, 4} {
		part := contents[i].(map[string]any)["parts"].([]any)[0].(map[string]any)
		fr := part["functionResponse"].(map[string]any)
		names = append(names, fr["name"].(string))
	}
	if names[0] != "get_weather" || names[1] != "get_time" {
		t.Fatalf("functionResponse names = %v", names)
	}
	second := contents[4].(map[string]any)["parts"].([]any)[0].(map[string]any)["functionResponse"].(map[string]any)["response"].(map[string]any)
	if second["result"] != "noon" {
		t.Fatalf("non-JSON tool output should be wrapped as result, got %v", second)
	}
}

func TestFunctionResponseWithoutMatchingCallIsRejected(t *testing.T) {
	srv := fakeGemini(t, 200, okUnary, nil)
	p := NewProvider(Config{BaseURL: srv.URL, APIKey: "k"})
	_, err := p.Chat(context.Background(), gw.ChatCompletionRequest{Model: "gemini", Messages: []gw.Message{
		userText("hi"),
		{Role: gw.RoleTool, ToolCallID: "call_9", Content: []gw.ContentPart{gw.Text("x")}},
	}})
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("err = %v (code %v), want invalid argument", err, connect.CodeOf(err))
	}
}

func TestRequestCarriesSystemInstructionStopsTemperatureAndToolChoice(t *testing.T) {
	var wire map[string]any
	srv := fakeGemini(t, 200, okUnary, &wire)
	p := NewProvider(Config{BaseURL: srv.URL, APIKey: "k"})
	_, err := p.Chat(context.Background(), gw.ChatCompletionRequest{
		Model:      "gemini",
		Sampling:   gw.SamplingParams{Temperature: 0, TemperatureConfigured: true, Stop: []string{"END"}, MaxCompletionTokens: 64},
		Tools:      []gw.ToolDefinition{{Type: "function", Function: gw.ToolFunctionDef{Name: "f"}}},
		ToolChoice: "none",
		Messages: []gw.Message{
			gw.NewMessage(gw.RoleSystem, gw.Text("be brief")),
			userText("hi"),
			gw.NewMessage(gw.RoleSystem, gw.Text("and polite")),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sys := wire["systemInstruction"].(map[string]any)["parts"].([]any)
	if len(sys) != 2 || sys[0].(map[string]any)["text"] != "be brief" || sys[1].(map[string]any)["text"] != "and polite" {
		t.Fatalf("systemInstruction = %v", wire["systemInstruction"])
	}
	contents := wire["contents"].([]any)
	if len(contents) != 1 || contents[0].(map[string]any)["role"] != "user" {
		t.Fatalf("contents = %v", contents)
	}
	gen := wire["generationConfig"].(map[string]any)
	if gen["temperature"] != float64(0) {
		t.Fatalf("temperature = %v", gen["temperature"])
	}
	if stops := gen["stopSequences"].([]any); len(stops) != 1 || stops[0] != "END" {
		t.Fatalf("stopSequences = %v", gen["stopSequences"])
	}
	if gen["maxOutputTokens"] != float64(64) {
		t.Fatalf("maxOutputTokens = %v", gen["maxOutputTokens"])
	}
	if wire["toolConfig"].(map[string]any)["functionCallingConfig"].(map[string]any)["mode"] != "NONE" {
		t.Fatalf("toolConfig = %v", wire["toolConfig"])
	}
}

func TestImagesAreSentAsInlineDataOrFileData(t *testing.T) {
	var wire map[string]any
	srv := fakeGemini(t, 200, okUnary, &wire)
	p := NewProvider(Config{BaseURL: srv.URL, APIKey: "k"})
	_, err := p.Chat(context.Background(), gw.ChatCompletionRequest{Model: "gemini", Messages: []gw.Message{
		gw.NewMessage(gw.RoleUser, gw.Text("what is this"), gw.ImageURL("data:image/png;base64,aW1hZ2U="), gw.ImageURL("https://img.example/a.jpg")),
	}})
	if err != nil {
		t.Fatal(err)
	}
	parts := wire["contents"].([]any)[0].(map[string]any)["parts"].([]any)
	if len(parts) != 3 {
		t.Fatalf("parts = %v", parts)
	}
	inline := parts[1].(map[string]any)["inlineData"].(map[string]any)
	if inline["mimeType"] != "image/png" || inline["data"] != "aW1hZ2U=" {
		t.Fatalf("inlineData = %v", inline)
	}
	file := parts[2].(map[string]any)["fileData"].(map[string]any)
	if file["fileUri"] != "https://img.example/a.jpg" || file["mimeType"] != "image/jpeg" {
		t.Fatalf("fileData = %v", file)
	}

	for _, bad := range []string{"http://img.example/a.png", "ftp://x/y.png", "data:image/png,notbase64"} {
		_, err := p.Chat(context.Background(), gw.ChatCompletionRequest{Model: "gemini", Messages: []gw.Message{gw.NewMessage(gw.RoleUser, gw.ImageURL(bad))}})
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("%s: err = %v, want invalid argument", bad, err)
		}
		if strings.Contains(err.Error(), "img.example") {
			t.Fatalf("error echoes the image URL: %v", err)
		}
	}
}

func TestUnaryFinishReasons(t *testing.T) {
	cases := map[string]string{
		`{"candidates":[{"content":{"parts":[{"text":"x"}]},"finishReason":"MAX_TOKENS"}]}`:                      "length",
		`{"candidates":[{"content":{"parts":[{"text":"x"}]},"finishReason":"STOP"}]}`:                            "stop",
		`{"candidates":[{"content":{"parts":[{"text":"x"}]},"finishReason":"SAFETY"}]}`:                          "content_filter",
		`{"candidates":[{"content":{"parts":[{"functionCall":{"name":"f","args":{}}}]},"finishReason":"STOP"}]}`: "tool_calls",
		`{"promptFeedback":{"blockReason":"SAFETY"},"usageMetadata":{"promptTokenCount":3,"totalTokenCount":3}}`: "content_filter",
	}
	for body, want := range cases {
		srv := fakeGemini(t, 200, body, nil)
		p := NewProvider(Config{BaseURL: srv.URL, APIKey: "k"})
		resp, err := p.Chat(context.Background(), gw.ChatCompletionRequest{Model: "gemini", Messages: []gw.Message{userText("hi")}})
		if err != nil {
			t.Fatal(err)
		}
		if got := resp.Choices[0].FinishReason; got != want {
			t.Errorf("%s: finish = %q, want %q", body, got, want)
		}
	}
}

func TestUpstreamErrorsAreTyped(t *testing.T) {
	const body = `{"error":{"code":429,"message":"Resource exhausted","status":"RESOURCE_EXHAUSTED"}}`
	srv := fakeGemini(t, 429, body, nil)
	p := NewProvider(Config{BaseURL: srv.URL, APIKey: "k"})
	req := gw.ChatCompletionRequest{Model: "gemini", Messages: []gw.Message{userText("hi")}}
	_, unaryErr := p.Chat(context.Background(), req)
	streamErr := p.ChatStream(context.Background(), req, func(gw.ChatResponseChunk) error { return nil })
	_, embedErr := p.Embed(context.Background(), gw.EmbeddingsRequest{Model: "text-embedding-004", Input: "x"})
	for name, err := range map[string]error{"unary": unaryErr, "stream": streamErr, "embed": embedErr} {
		up, ok := gw.AsUpstreamError(err)
		if !ok || up.StatusCode != 429 || up.Message != "Resource exhausted" || up.Type != "RESOURCE_EXHAUSTED" || up.Provider != "gemini" {
			t.Errorf("%s: err = %v (%+v)", name, err, up)
		}
	}
}

func TestEmbedRejectsUnauthorizedAndEmptyVectors(t *testing.T) {
	srv := fakeGemini(t, 401, `{"error":{"code":401,"message":"API key not valid","status":"UNAUTHENTICATED"}}`, nil)
	p := NewProvider(Config{BaseURL: srv.URL, APIKey: "k"})
	if _, err := p.Embed(context.Background(), gw.EmbeddingsRequest{Model: "m", Input: "x"}); err == nil {
		t.Fatal("401 must be an error")
	} else if up, ok := gw.AsUpstreamError(err); !ok || up.StatusCode != 401 {
		t.Fatalf("401 err = %v", err)
	}
	srv2 := fakeGemini(t, 200, `{"embedding":{"values":[]}}`, nil)
	p2 := NewProvider(Config{BaseURL: srv2.URL, APIKey: "k"})
	if _, err := p2.Embed(context.Background(), gw.EmbeddingsRequest{Model: "m", Input: "x"}); err == nil {
		t.Fatal("empty embedding must be an error")
	}
	srv3 := fakeGemini(t, 200, `{"embedding":{"values":[0.5,0.25]}}`, nil)
	p3 := NewProvider(Config{BaseURL: srv3.URL, APIKey: "k"})
	resp, err := p3.Embed(context.Background(), gw.EmbeddingsRequest{Model: "m", Input: "x"})
	if err != nil || len(resp.Embedding) != 2 {
		t.Fatalf("resp=%+v err=%v", resp, err)
	}
}

func streamOf(events ...string) string {
	var b strings.Builder
	for _, e := range events {
		b.WriteString("data: " + e + "\n\n")
	}
	return b.String()
}

func TestStreamWithoutFinishReasonIsAnError(t *testing.T) {
	srv := fakeGemini(t, 200, streamOf(`{"candidates":[{"content":{"parts":[{"text":"hel"}]}}]}`), nil)
	p := NewProvider(Config{BaseURL: srv.URL, APIKey: "k"})
	err := p.ChatStream(context.Background(), gw.ChatCompletionRequest{Model: "gemini", Messages: []gw.Message{userText("hi")}}, func(gw.ChatResponseChunk) error { return nil })
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("err = %v, want unexpected EOF", err)
	}
}

func TestStreamFinishesNormallyAndOnBlockedPrompt(t *testing.T) {
	for body, want := range map[string]string{
		streamOf(`{"candidates":[{"content":{"parts":[{"text":"hi"}]}}]}`, `{"candidates":[{"content":{"parts":[{"text":"!"}]},"finishReason":"MAX_TOKENS"}]}`): "length",
		streamOf(`{"promptFeedback":{"blockReason":"PROHIBITED_CONTENT"}}`):                                                                                     "content_filter",
	} {
		srv := fakeGemini(t, 200, body, nil)
		p := NewProvider(Config{BaseURL: srv.URL, APIKey: "k"})
		finish := ""
		err := p.ChatStream(context.Background(), gw.ChatCompletionRequest{Model: "gemini", Messages: []gw.Message{userText("hi")}}, func(c gw.ChatResponseChunk) error {
			for _, ch := range c.Choices {
				if ch.FinishReason != "" {
					finish = ch.FinishReason
				}
			}
			return nil
		})
		if err != nil || finish != want {
			t.Fatalf("finish=%q err=%v, want %q", finish, err, want)
		}
	}
}

func TestStreamParallelToolCalls(t *testing.T) {
	body := "data: " + `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"weather","args":{}}}]}}]}` + "\n\n" +
		"data: " + `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"time","args":{}}}]}}]}` + "\n\n" +
		"data: " + `{"candidates":[{"finishReason":"STOP"}]}` + "\n\n"
	srv := fakeGemini(t, 200, body, nil)
	p := NewProvider(Config{BaseURL: srv.URL, APIKey: "k"})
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
	srv := fakeGemini(t, 200, okUnary, &wire)
	p := NewProvider(Config{BaseURL: srv.URL, APIKey: "k"})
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
