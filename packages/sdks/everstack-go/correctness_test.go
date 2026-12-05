package everstack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSDKBaseURLResolution(t *testing.T) {
	for _, tc := range []struct{ name, explicit, baseEnv, gatewayEnv, want string }{
		{"explicit", "https://explicit.test/", "https://base.test", "https://gateway.test", "https://explicit.test"},
		{"base env", "", "https://base.test///", "https://gateway.test", "https://base.test"},
		{"gateway env", "", "", "https://gateway.test/", "https://gateway.test"},
		{"v1", "https://explicit.test/v1/", "", "", "https://explicit.test"},
		{"openai v1", "https://explicit.test/openai/v1///", "", "", "https://explicit.test"},
		{"env v1", "", "https://base.test/openai/v1/", "", "https://base.test"},
		{"strip once", "https://explicit.test/v1/v1", "", "", "https://explicit.test/v1"},
		{"unset", "", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("EVERSTACK_BASE_URL", tc.baseEnv)
			t.Setenv("EVERSTACK_GATEWAY_URL", tc.gatewayEnv)
			c := NewClient("", WithBaseURL(tc.explicit))
			if c.transport.baseURL != tc.want {
				t.Fatalf("base URL = %q, want %q", c.transport.baseURL, tc.want)
			}
			if tc.explicit == "" {
				c = NewClient("")
				if c.transport.baseURL != tc.want {
					t.Fatalf("without option = %q", c.transport.baseURL)
				}
			}
		})
	}
}

func TestSDKNoBaseURL(t *testing.T) {
	t.Setenv("EVERSTACK_BASE_URL", "")
	t.Setenv("EVERSTACK_GATEWAY_URL", "")
	c := NewClient("", WithBaseURL(""))
	checks := map[string]func() error{
		"request": func() error { _, err := c.Models.List(context.Background()); return err },
		"chat stream": func() error {
			_, err := c.Chat.Completions.CreateStream(context.Background(), &ChatCompletionParams{})
			return err
		},
		"responses": func() error { _, err := c.Responses.Create(context.Background(), &ResponseCreateParams{}); return err },
		"responses stream": func() error {
			_, err := c.Responses.CreateStream(context.Background(), &ResponseCreateParams{})
			return err
		},
		"openai agents": func() error { _, err := c.OpenAIAgents.Connections.List(context.Background()); return err },
		"openai raw":    func() error { _, err := openAIRaw(c.transport, context.Background(), "/raw"); return err },
	}
	for name, check := range checks {
		t.Run(name, func(t *testing.T) {
			err := check()
			const want = "everstack: no base URL configured. Pass WithBaseURL or set EVERSTACK_BASE_URL to your gateway URL, e.g. https://<instance>.<region>.everstack.ai"
			if !errors.Is(err, ErrNoBaseURL) || err.Error() != want {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestSDKAPIKeyResolutionAndHeaderMerging(t *testing.T) {
	t.Setenv("EVERSTACK_API_KEY", "env-key")
	for _, tc := range []struct{ key, want string }{{"", "env-key"}, {"explicit-key", "explicit-key"}} {
		t.Run(tc.want, func(t *testing.T) {
			headers := map[string]string{"X-Custom": "first"}
			srv := newMockServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				for key, want := range map[string]string{"x-evs-api-key": tc.want, "Authorization": "Bearer token", "X-Custom": "second", "X-Other": "retained"} {
					if got := r.Header.Get(key); got != want {
						t.Errorf("%s = %q, want %q", key, got, want)
					}
				}
				fmt.Fprint(w, `{"object":"list","data":[]}`)
			}))
			defer srv.Close()
			c := NewClient(tc.key, WithBaseURL(srv.URL), WithHTTPClient(srv.client), WithHeaders(headers), WithAccessToken("token"), WithHeaders(map[string]string{"x-custom": "second", "X-Other": "retained"}))
			if headers["X-Custom"] != "first" || len(headers) != 1 {
				t.Fatal("caller headers mutated")
			}
			if _, err := c.Models.List(context.Background()); err != nil {
				t.Fatal(err)
			}
		})
	}
	c := NewClient("", WithHeaders(map[string]string{"authorization": "first"}), WithAccessToken("second"), WithHeaders(map[string]string{"authorization": "third"}))
	if c.transport.headers["Authorization"] != "third" {
		t.Fatal(c.transport.headers)
	}
	t.Setenv("EVERSTACK_API_KEY", "")
	if got := NewClient("").transport.apiKey; got != "" {
		t.Fatalf("missing key = %q", got)
	}
}

func TestSDKOpenAIEndpointDecoding(t *testing.T) {
	for _, wrapped := range []bool{false, true} {
		t.Run(fmt.Sprintf("wrapped=%t", wrapped), func(t *testing.T) {
			srv := newMockServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("x-evs-api-key") != "key" {
					t.Error("missing key")
				}
				var body string
				switch r.URL.Path {
				case "/openai/v1/chat/completions":
					if r.Method != "POST" {
						t.Error(r.Method)
					}
					var params ChatCompletionParams
					if err := json.NewDecoder(r.Body).Decode(&params); err != nil || params.Model != "gpt" || len(params.Messages) != 1 {
						t.Errorf("params = %+v, err = %v", params, err)
					}
					body = `{"id":"chat1","object":"chat.completion","created":123,"model":"gpt","choices":[{"index":0,"message":{"role":"assistant","content":"Hello"},"finish_reason":"stop"}],"usage":{"total_tokens":3}}`
				case "/openai/v1/embeddings":
					if r.Method != "POST" {
						t.Error(r.Method)
					}
					body = `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.1,0.2]}],"model":"embed","usage":{"total_tokens":2}}`
				case "/openai/v1/models":
					if r.Method != "GET" {
						t.Error(r.Method)
					}
					body = `{"object":"list","data":[{"id":"gpt","object":"model","created":123,"owned_by":"openai"}]}`
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
				}
				if wrapped {
					body = `{"result":` + body + `}`
				}
				fmt.Fprint(w, body)
			}))
			defer srv.Close()
			c := NewClient("key", WithBaseURL(srv.URL+"/openai/v1/"), WithHTTPClient(srv.client))
			chat, err := c.Chat.Completions.Create(context.Background(), &ChatCompletionParams{Model: "gpt", Messages: []Message{{Role: "user", Content: "Hi"}}})
			if err != nil {
				t.Fatal(err)
			}
			if chat.ID != "chat1" || chat.Created != 123 || chat.Choices[0].Message.Content == nil || *chat.Choices[0].Message.Content != "Hello" {
				t.Fatalf("chat = %+v", chat)
			}
			embed, err := c.Embeddings.Create(context.Background(), &EmbeddingsParams{Model: "embed", Input: "Hi"})
			if err != nil {
				t.Fatal(err)
			}
			if len(embed.Data) != 1 || len(embed.Data[0].Embedding) != 2 {
				t.Fatalf("embeddings = %+v", embed)
			}
			models, err := c.Models.List(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(models.Data) != 1 || models.Data[0].Created != 123 || models.Data[0].OwnedBy != "openai" {
				t.Fatalf("models = %+v", models)
			}
		})
	}
}

func TestSDKChatStreamWireShapes(t *testing.T) {
	completion := `{"id":"c1","object":"chat.completion","model":"gpt","created":123,"choices":[{"index":2,"message":{"role":"assistant","content":"Hello"},"finish_reason":"stop"}],"usage":{"total_tokens":3}}`
	chunk := strings.ReplaceAll(strings.ReplaceAll(completion, `"chat.completion"`, `"chat.completion.chunk"`), `"message":`, `"delta":`)
	for _, tc := range []struct{ name, wire string }{
		{"sse", ": comment\nevent: completion\nid: 1\nretry: 1000\ndata:" + chunk + "\n\ndata: [DONE]\n\ndata: invalid\n"},
		{"wrapped sse", "event: completion\ndata: {\"result\":" + chunk + "}\n\ndata:[DONE]\n"},
		{"ndjson", "{\"result\":" + chunk + "}\n"},
		{"degraded", completion},
		{"wrapped degraded", "{\"result\":" + completion + "}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newMockServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/openai/v1/chat/completions" || r.Method != "POST" {
					t.Errorf("%s %s", r.Method, r.URL.Path)
				}
				var params ChatCompletionParams
				if err := json.NewDecoder(r.Body).Decode(&params); err != nil || !params.Stream {
					t.Errorf("stream params = %+v, err = %v", params, err)
				}
				fmt.Fprint(w, tc.wire)
			}))
			defer srv.Close()
			stream, err := NewClient("key", WithBaseURL(srv.URL), WithHTTPClient(srv.client)).Chat.Completions.CreateStream(context.Background(), &ChatCompletionParams{Model: "gpt"})
			if err != nil {
				t.Fatal(err)
			}
			defer stream.Close()
			if !stream.Next() {
				t.Fatalf("missing chunk: %v", stream.Err())
			}
			got := stream.Current()
			if got.Object != "chat.completion.chunk" || got.ID != "c1" || got.Model != "gpt" || got.Created != 123 || got.Usage == nil || got.Usage.TotalTokens != 3 {
				t.Fatalf("chunk = %+v", got)
			}
			if len(got.Choices) != 1 {
				t.Fatal(got.Choices)
			}
			choice := got.Choices[0]
			if choice.Index != 2 || choice.Delta.Content == nil || *choice.Delta.Content != "Hello" || choice.Delta.Role == nil || *choice.Delta.Role != "assistant" || choice.FinishReason == nil || *choice.FinishReason != "stop" {
				t.Fatalf("choice = %+v", choice)
			}
			if stream.Next() || stream.Err() != nil {
				t.Fatalf("unexpected next chunk or error: %v", stream.Err())
			}
		})
	}
}

func TestSDKResponseTimestampDecoding(t *testing.T) {
	for _, createdAt := range []string{`123`, `"123"`} {
		var response ResponseObject
		err := decodeResponseSnapshots([]byte(`{"result":{"id":"r1","created_at":`+createdAt+`}}`), 200, &response)
		if err != nil || response.CreatedAt != 123 {
			t.Fatalf("response = %+v, err = %v", response, err)
		}
	}
}

func TestSDKResponseSnapshots(t *testing.T) {
	for _, tc := range []struct{ name, wire, id, status, errMessage string }{
		{"three frames", "{\"result\":{\"id\":\"r1\",\"status\":\"in_progress\"}}\n{\"result\":{\"id\":\"r2\",\"status\":\"in_progress\"}}\n{\"result\":{\"id\":\"r3\",\"status\":\"completed\"}}\n", "r3", "completed", ""},
		{"plain", "{\n\"id\":\"plain\",\n\"status\":\"completed\"\n}", "plain", "completed", ""},
		{"single wrapped", `{"result":{"id":"wrapped","status":"completed"}}`, "wrapped", "completed", ""},
		{"error after snapshot", "{\"result\":{\"id\":\"r1\"}}\n{\"error\":{\"code\":9,\"message\":\"failed\"}}\n{\"result\":{\"id\":\"r3\"}}", "", "", "failed"},
		{"failed turn", "{\"result\":{\"id\":\"rf\",\"status\":\"in_progress\"}}\n{\"result\":{\"id\":\"rf\",\"status\":\"failed\",\"error\":{\"code\":\"chat_error\",\"message\":\"upstream 500\"}}}\n", "rf", "failed", ""},
		{"plain failed", `{"id":"pf","status":"failed","error":{"code":"chat_error","message":"upstream 500"}}`, "pf", "failed", ""},
		{"empty", "\n", "", "", "empty response stream"},
		{"null", "null", "", "", "empty response stream"},
		{"null result", `{"result":null}`, "", "", "empty response stream"},
		{"no results", "{}\n{}\n", "", "", "empty response stream"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newMockServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/responses" || r.Method != "POST" {
					t.Errorf("%s %s", r.Method, r.URL.Path)
				}
				fmt.Fprint(w, tc.wire)
			}))
			defer srv.Close()
			resp, err := NewClient("key", WithBaseURL(srv.URL), WithHTTPClient(srv.client)).Responses.Create(context.Background(), &ResponseCreateParams{})
			if tc.errMessage != "" {
				var apiErr *APIError
				if !errors.As(err, &apiErr) || apiErr.Message != tc.errMessage {
					t.Fatalf("error = %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if resp.ID != tc.id || resp.Status != tc.status {
				t.Fatalf("response = %+v", resp)
			}
		})
	}
}

func TestSDKResponsesStreamKeepsNativeFrames(t *testing.T) {
	frame := `{"result":{"id":"r1","object":"chat.completion","choices":[{"message":{"content":"native"}}]}}`
	for _, wire := range []string{"event: response\nid: 1\nretry: 5\n: comment\ndata:" + frame + "\n\ndata:[DONE]\n", frame + "\n"} {
		srv := newMockServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, wire) }))
		stream, err := NewClient("key", WithBaseURL(srv.URL), WithHTTPClient(srv.client)).Responses.CreateStream(context.Background(), &ResponseCreateParams{})
		if err != nil {
			srv.Close()
			t.Fatal(err)
		}
		if !stream.Next() {
			t.Fatalf("missing frame: %v", stream.Err())
		}
		var want map[string]any
		if err := json.Unmarshal([]byte(frame), &want); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(stream.Current(), want) {
			t.Fatalf("frame = %#v", stream.Current())
		}
		if stream.Next() || stream.Err() != nil {
			t.Fatalf("end error = %v", stream.Err())
		}
		stream.Close()
		srv.Close()
	}
}

func TestSDKResponseUnaryDecoding(t *testing.T) {
	srv := newMockServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "DELETE":
			fmt.Fprint(w, `{"result":{"id":"r1","deleted":true}}`)
		case r.URL.Path == "/v1/responses":
			fmt.Fprint(w, `{"result":{"data":[{"id":"r1"}]}}`)
		default:
			fmt.Fprint(w, `{"result":{"id":"r1","status":"completed"}}`)
		}
	}))
	defer srv.Close()
	c := NewClient("key", WithBaseURL(srv.URL), WithHTTPClient(srv.client))
	ctx := context.Background()
	if got, err := c.Responses.Get(ctx, "r1"); err != nil || got.ID != "r1" {
		t.Fatalf("get = %v, %v", got, err)
	}
	if got, err := c.Responses.Cancel(ctx, "r1"); err != nil || got.ID != "r1" {
		t.Fatalf("cancel = %v, %v", got, err)
	}
	if got, err := c.Responses.Delete(ctx, "r1"); err != nil || !got.Deleted {
		t.Fatalf("delete = %v, %v", got, err)
	}
	if got, err := c.Responses.List(ctx, nil); err != nil || len(got.Data) != 1 {
		t.Fatalf("list = %v, %v", got, err)
	}
}

func TestSDKErrorWireShapes(t *testing.T) {
	for _, tc := range []struct {
		name, body, code string
		status           int
	}{
		{"native", `{"error":{"code":9,"message":"failed"}}`, "9", 200},
		{"openai", `{"error":{"type":"invalid_request_error","message":"failed","code":null,"param":null}}`, "", 200},
		{"native http", `{"error":{"code":9,"message":"failed"}}`, "9", 400},
		{"openai http", `{"error":{"message":"failed","code":"invalid_key","param":"key"}}`, "invalid_key", 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newMockServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); fmt.Fprint(w, tc.body) }))
			defer srv.Close()
			c := NewClient("key", WithBaseURL(srv.URL), WithHTTPClient(srv.client))
			var apiErr *APIError
			_, err := c.Models.List(context.Background())
			if !errors.As(err, &apiErr) || apiErr.Message != "failed" || apiErr.Code != tc.code || apiErr.StatusCode != tc.status {
				t.Fatalf("error = %v", err)
			}
			if tc.status != 200 {
				return
			}
			for _, native := range []bool{false, true} {
				var err error
				if native {
					stream, e := c.Responses.CreateStream(context.Background(), &ResponseCreateParams{})
					if e != nil {
						t.Fatal(e)
					}
					if stream.Next() {
						t.Fatal("error frame yielded")
					}
					err = stream.Err()
					stream.Close()
				} else {
					stream, e := c.Chat.Completions.CreateStream(context.Background(), &ChatCompletionParams{})
					if e != nil {
						t.Fatal(e)
					}
					if stream.Next() {
						t.Fatal("error frame yielded")
					}
					err = stream.Err()
					stream.Close()
				}
				if !errors.As(err, &apiErr) || apiErr.Message != "failed" || apiErr.Code != tc.code {
					t.Fatalf("stream error = %v", err)
				}
			}
		})
	}
}

func TestSDKStreamErrorAfterData(t *testing.T) {
	srv := newMockServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "data:{\"result\":{\"id\":\"first\"}}\n\ndata:{\"error\":{\"code\":9,\"message\":\"failed\"}}\n")
	}))
	c := NewClient("key", WithBaseURL(srv.URL), WithHTTPClient(srv.client))
	stream, err := c.Responses.CreateStream(context.Background(), &ResponseCreateParams{})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if !stream.Next() {
		t.Fatalf("missing first frame: %v", stream.Err())
	}
	if stream.Next() {
		t.Fatal("error yielded as data")
	}
	var apiErr *APIError
	if !errors.As(stream.Err(), &apiErr) || apiErr.Code != "9" || apiErr.Message != "failed" {
		t.Fatalf("error = %v", stream.Err())
	}
}

func TestSDKUnwrapOnlySoleObjectResult(t *testing.T) {
	for _, wire := range []string{`{"result":{"id":"nested"},"id":"outer"}`, `{"result":null}`, `{"result":3}`} {
		var got map[string]any
		if err := decodeResponse([]byte(wire), 200, &got); err != nil {
			t.Fatal(err)
		}
		if _, ok := got["result"]; !ok {
			t.Fatalf("unexpected unwrap: %v", got)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSDKClientOwnershipAndTimeoutContext(t *testing.T) {
	original := http.DefaultClient.Timeout
	first, second := NewClient(""), NewClient("")
	if first.transport.timeout != 60*time.Second || first.transport.httpClient.Timeout != 0 {
		t.Fatal("incorrect default timeouts")
	}
	if first.transport.httpClient == http.DefaultClient || first.transport.httpClient == second.transport.httpClient || http.DefaultClient.Timeout != original {
		t.Fatal("default client reused or mutated")
	}
	for _, tc := range []struct {
		name                   string
		timeout, callerTimeout time.Duration
	}{
		{"fractional", 150 * time.Millisecond, 0},
		{"disabled", 0, 0},
		{"earlier caller", time.Second, 50 * time.Millisecond},
		{"later caller", 150 * time.Millisecond, time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var callerCtx context.Context = context.Background()
			custom := &http.Client{Timeout: 5 * time.Second, Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				deadline, ok := req.Context().Deadline()
				if tc.callerTimeout > 0 && tc.callerTimeout < tc.timeout {
					// The caller's earlier deadline must win untouched.
					if callerDeadline, _ := callerCtx.Deadline(); !ok || !deadline.Equal(callerDeadline) {
						t.Fatalf("deadline = %v, want caller's %v", deadline, callerDeadline)
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[]}`)), Header: make(http.Header)}, nil
				}
				expected := tc.timeout
				if expected == 0 {
					expected = 5 * time.Second
				}
				if tc.callerTimeout > 0 && (expected == 0 || tc.callerTimeout < expected) {
					expected = tc.callerTimeout
				}
				if expected == 0 {
					if ok {
						t.Fatal("unexpected SDK deadline")
					}
				} else if !ok || time.Until(deadline) > expected || time.Until(deadline) < expected-40*time.Millisecond {
					t.Fatalf("deadline = %v, want %v from now", deadline, expected)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[]}`)), Header: make(http.Header)}, nil
			})}
			ctx := context.Background()
			if tc.callerTimeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, tc.callerTimeout)
				defer cancel()
			}
			callerCtx = ctx
			c := NewClient("", WithBaseURL("https://test.invalid"), WithHTTPClient(custom), WithTimeout(tc.timeout))
			if c.transport.timeout != tc.timeout {
				t.Fatal("timeout lost precision")
			}
			if _, err := c.Models.List(ctx); err != nil {
				t.Fatal(err)
			}
			if custom.Timeout != 5*time.Second {
				t.Fatal("caller client mutated")
			}
		})
	}
}

func TestSDKTimeoutCoversRequestBodyAndStreamHeaders(t *testing.T) {
	for _, flushHeaders := range []bool{false, true} {
		t.Run(fmt.Sprintf("flush=%t", flushHeaders), func(t *testing.T) {
			srv := newMockServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if flushHeaders {
					w.WriteHeader(200)
					w.(http.Flusher).Flush()
				}
				<-r.Context().Done()
			}))
			defer srv.Close()
			c := NewClient("key", WithBaseURL(srv.URL), WithHTTPClient(srv.client), WithTimeout(50*time.Millisecond))
			var err error
			if flushHeaders {
				_, err = c.Models.List(context.Background())
			} else {
				_, err = c.Chat.Completions.CreateStream(context.Background(), &ChatCompletionParams{})
			}
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestSDKStreamBodyOutlivesSDKTimeout(t *testing.T) {
	srv := newMockServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		select {
		case <-time.After(150 * time.Millisecond):
			fmt.Fprint(w, "data: {\"id\":\"late\",\"choices\":[]}\n\ndata: [DONE]\n")
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	c := NewClient("key", WithBaseURL(srv.URL), WithHTTPClient(srv.client), WithTimeout(50*time.Millisecond))
	stream, err := c.Chat.Completions.CreateStream(context.Background(), &ChatCompletionParams{})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if !stream.Next() || stream.Current().ID != "late" {
		t.Fatalf("body failed: %v", stream.Err())
	}
	if stream.Next() || stream.Err() != nil {
		t.Fatalf("stream error = %v", stream.Err())
	}
}

func TestSDKStreamHonorsCallerCancellation(t *testing.T) {
	srv := newMockServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	for _, timeout := range []time.Duration{0, time.Second} {
		ctx, cancel := context.WithCancel(context.Background())
		stream, err := NewClient("key", WithBaseURL(srv.URL), WithHTTPClient(srv.client), WithTimeout(timeout)).Chat.Completions.CreateStream(ctx, &ChatCompletionParams{})
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		cancel()
		if stream.Next() || !errors.Is(stream.Err(), context.Canceled) {
			t.Fatalf("error = %v", stream.Err())
		}
		stream.Close()
	}
}

// mockServer exercises HTTP handlers and streaming bodies without local sockets.
type mockServer struct {
	URL    string
	client *http.Client
}

func (s *mockServer) Close() {}

func newMockServer(t *testing.T, handler http.Handler) *mockServer {
	t.Helper()
	return &mockServer{URL: "https://sdk.test", client: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		ctx, cancel := context.WithCancel(req.Context())
		t.Cleanup(cancel)
		reader, writer := io.Pipe()
		ready := make(chan *http.Response, 1)
		stop := context.AfterFunc(ctx, func() {
			writer.CloseWithError(ctx.Err())
		})
		body := &mockBody{PipeReader: reader, cancel: cancel, stop: stop}
		responseWriter := &mockResponseWriter{header: make(http.Header), body: writer, ready: ready, responseBody: body}
		go func() {
			handler.ServeHTTP(responseWriter, req.WithContext(ctx))
			responseWriter.sendHeaders()
			writer.Close()
		}()
		select {
		case response := <-ready:
			return response, nil
		case <-ctx.Done():
			body.Close()
			return nil, ctx.Err()
		}
	})}}
}

type mockBody struct {
	*io.PipeReader
	cancel context.CancelFunc
	stop   func() bool
}

func (b *mockBody) Close() error {
	b.stop()
	b.cancel()
	return b.PipeReader.Close()
}

type mockResponseWriter struct {
	header       http.Header
	body         *io.PipeWriter
	ready        chan *http.Response
	responseBody io.ReadCloser
	status       int
	once         sync.Once
}

func (w *mockResponseWriter) Header() http.Header { return w.header }
func (w *mockResponseWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.sendHeaders()
}
func (w *mockResponseWriter) sendHeaders() {
	w.once.Do(func() {
		if w.status == 0 {
			w.status = http.StatusOK
		}
		w.ready <- &http.Response{StatusCode: w.status, Header: w.header.Clone(), Body: w.responseBody}
	})
}
func (w *mockResponseWriter) Write(data []byte) (int, error) {
	w.sendHeaders()
	return w.body.Write(data)
}
func (w *mockResponseWriter) Flush() { w.sendHeaders() }

func TestSDKResponseOutputRoleNames(t *testing.T) {
	for raw, want := range map[string]string{`3`: "assistant", `"ROLE_USER"`: "user", `"assistant"`: "assistant", `9`: "9", `null`: ""} {
		var item ResponseOutputItem
		if err := json.Unmarshal([]byte(`{"id":"i","role":`+raw+`}`), &item); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if item.Role != want || item.ID != "i" {
			t.Fatalf("%s: role=%q id=%q, want %q", raw, item.Role, item.ID, want)
		}
	}
}

func TestSDKStreamErrorBodyIsBoundedByTimeout(t *testing.T) {
	srv := newMockServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	c := NewClient("key", WithBaseURL(srv.URL), WithHTTPClient(srv.client), WithTimeout(50*time.Millisecond))
	done := make(chan error, 1)
	go func() {
		_, err := c.Chat.Completions.CreateStream(context.Background(), &ChatCompletionParams{})
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stalled error body blocked CreateStream past the timeout")
	}
}

func TestSDKChatStreamKeepsToolCalls(t *testing.T) {
	completion := `{"id":"c1","object":"chat.completion","model":"gpt","created":1,"choices":[{"index":0,"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_a","type":"function","function":{"name":"lookup","arguments":"{\"q\":1}"}},{"id":"call_b","type":"function","function":{"name":"other","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`
	srv := newMockServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, completion)
	}))
	defer srv.Close()
	stream, err := NewClient("key", WithBaseURL(srv.URL), WithHTTPClient(srv.client)).Chat.Completions.CreateStream(context.Background(), &ChatCompletionParams{Model: "gpt"})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if !stream.Next() {
		t.Fatalf("no chunk: %v", stream.Err())
	}
	calls := stream.Current().Choices[0].Delta.ToolCalls
	if len(calls) != 2 || calls[0].Index != 0 || calls[1].Index != 1 || calls[0].ID != "call_a" || calls[1].Function.Name != "other" || calls[0].Function.Arguments != `{"q":1}` {
		t.Fatalf("tool calls = %+v", calls)
	}
}
