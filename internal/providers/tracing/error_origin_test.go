package tracing

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/outboundguard"
	"github.com/everstacklabs/everstack/internal/telemetry"
	attrs "github.com/everstacklabs/everstack/internal/telemetry/attributes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type statusTransport int

func (s statusTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: int(s), Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
}

type timeoutError struct{}

func (timeoutError) Error() string   { return "i/o timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

func TestErrorOrigin(t *testing.T) {
	t.Parallel()
	live := context.Background()
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	timedOut, stop := context.WithTimeout(context.Background(), 0)
	defer stop()
	<-timedOut.Done()
	recorded := func(status int) context.Context {
		ctx, _ := attrs.WithUpstreamStatus(context.Background())
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.example", nil)
		transport := attrs.NewInstrumentedTransport(statusTransport(status), "gemini")
		if resp, err := transport.RoundTrip(req); err == nil {
			resp.Body.Close()
		}
		return ctx
	}

	for _, tc := range []struct {
		name     string
		ctx      context.Context
		err      error
		callback bool
		want     string
	}{
		{"no error", live, nil, false, ""},
		{"client refused a chunk", live, errors.New("write: broken pipe"), true, OriginCaller},
		{"caller cancelled", cancelled, errors.New("anything"), false, OriginCaller},
		{"gateway step timeout: the provider hung", timedOut, errors.New("anything"), false, OriginProvider},
		{"gemini 503 folded into text", recorded(503), errors.New(`google error: {"error":{"status":"UNAVAILABLE"}}`), false, OriginProvider},
		{"gemini 400 folded into text", recorded(400), errors.New(`google error: {"error":{"status":"INVALID_ARGUMENT"}}`), false, OriginCaller},
		{"200 then a bad body", recorded(200), errors.New("invalid character 'T' looking for beginning of value"), false, OriginUnknown},
		{"bad key", live, gw.NewUpstreamError("openai", 401, []byte(`{"error":{"message":"Incorrect API key"}}`)), false, OriginCaller},
		{"rate limited on their key", live, gw.NewUpstreamError("openai", 429, nil), false, OriginCaller},
		{"bad request", live, gw.NewUpstreamError("openai", 400, nil), false, OriginCaller},
		{"provider 503", live, gw.NewUpstreamError("openai", 503, nil), false, OriginProvider},
		{"wrapped provider 500", live, fmt.Errorf("call: %w", gw.NewUpstreamError("groq", 500, nil)), false, OriginProvider},
		{"status in text", live, errors.New("cohere returned 502: bad gateway"), false, OriginProvider},
		{"status 4xx in text", live, errors.New("openai returned 401: Incorrect API key"), false, OriginCaller},
		{"guard refusal", live, fmt.Errorf("Post: %w", outboundguard.ErrBlocked), false, OriginCaller},
		{"guard dns", live, errors.New(`Post "http://postgres:5432": outbound guard: resolve "postgres": no such host`), false, OriginCaller},
		{"no bedrock credentials", live, errors.New("get credentials: failed to refresh cached credentials, no EC2 IMDS role found"), false, OriginCaller},
		{"anthropic overloaded", live, errors.New(`anthropic chat error: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`), false, OriginProvider},
		{"anthropic bad request", live, errors.New(`anthropic chat error: {"type":"error","error":{"type":"invalid_request_error"}}`), false, OriginCaller},
		{"stream cut", live, fmt.Errorf("read: %w", io.ErrUnexpectedEOF), false, OriginProvider},
		{"upstream timeout", live, fmt.Errorf("Post: %w", timeoutError{}), false, OriginProvider},
		{"gateway deadline", live, fmt.Errorf("Post: %w", context.DeadlineExceeded), false, OriginProvider},
		{"unusable base url", live, errors.New(`vertex-ai base_url must be a concrete Vertex AI project/location root, got ""`), false, OriginCaller},
		{"undecodable 200", live, errors.New("invalid character 'T' looking for beginning of value"), false, OriginUnknown},
	} {
		if got := ErrorOrigin(tc.ctx, tc.err, tc.callback); got != tc.want {
			t.Errorf("%s: ErrorOrigin = %q, want %q", tc.name, got, tc.want)
		}
	}
}

type failingStreamProvider struct {
	fakeStreamProvider
	err error
}

func (p failingStreamProvider) ChatStream(ctx context.Context, req gw.ChatCompletionRequest, onChunk func(gw.ChatResponseChunk) error) error {
	text := "hi"
	if err := onChunk(gw.ChatResponseChunk{Choices: []gw.ChoiceDelta{{Delta: gw.Message{Content: []gw.ContentPart{{Type: "text", Text: &text}}}}}}); err != nil {
		return fmt.Errorf("stream aborted: %w", err)
	}
	return p.err
}

func TestProviderSpansCarryEndpointAndErrorOrigin(t *testing.T) {
	prevCfg := telemetry.GetGlobalTracingConfig()
	telemetry.SetGlobalTracingConfig(&telemetry.TracingConfig{TraceProviderCalls: true})
	defer telemetry.SetGlobalTracingConfig(prevCfg)
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	prevTP := telemetry.GetGlobalTracerProvider()
	telemetry.SetGlobalTracerProvider(tp)
	defer telemetry.SetGlobalTracerProvider(prevTP)

	attrOf := func(span tracetest.SpanStub, key string) string {
		for _, kv := range span.Attributes {
			if string(kv.Key) == key {
				return kv.Value.AsString()
			}
		}
		return ""
	}
	req := gw.ChatCompletionRequest{Model: "gpt-4o"}

	// The provider fails with a 503 while the client is still reading.
	mw := NewMiddlewareWithKey(failingStreamProvider{err: gw.NewUpstreamError("openai", 503, nil)}, nil, "", "", "")
	mw.(*TracingMiddleware).SetEndpoint(EndpointOfficial)
	if err := mw.ChatStream(context.Background(), req, func(gw.ChatResponseChunk) error { return nil }); err == nil {
		t.Fatal("expected the provider error")
	}
	// The client goes away: the adapter returns our own callback's error.
	mw = NewMiddlewareWithKey(failingStreamProvider{}, nil, "", "", "")
	mw.(*TracingMiddleware).SetEndpoint(EndpointCustom)
	if err := mw.ChatStream(context.Background(), req, func(gw.ChatResponseChunk) error { return io.ErrClosedPipe }); err == nil {
		t.Fatal("expected the callback error")
	}

	spans := exporter.GetSpans()
	if len(spans) != 2 {
		t.Fatalf("got %d spans, want 2", len(spans))
	}
	for i, want := range []struct{ endpoint, origin string }{
		{EndpointOfficial, OriginProvider},
		{EndpointCustom, OriginCaller},
	} {
		if got := attrOf(spans[i], AttrEndpoint); got != want.endpoint {
			t.Errorf("span %d endpoint = %q, want %q", i, got, want.endpoint)
		}
		if got := attrOf(spans[i], AttrErrorOrigin); got != want.origin {
			t.Errorf("span %d error origin = %q, want %q", i, got, want.origin)
		}
	}
}
