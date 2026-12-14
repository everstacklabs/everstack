package tracing

import (
	"context"
	"math"
	"testing"

	"github.com/everstacklabs/everstack/internal/billingmeter"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/services/catalog"
	"github.com/everstacklabs/everstack/internal/telemetry"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// Prices match the production gateway catalog row for claude-opus-4-7.
const anthropicCatalogYAML = `
providers:
  anthropic:
    name: anthropic
    models:
      - name: claude-opus-4-7
        display_name: Claude Opus 4.7
        publisher: anthropic
        canonical_model_id: anthropic/claude-opus-4-7
        input_cost_per_1k: 0.005
        output_cost_per_1k: 0.025
        capabilities: [chat]
        status: available
`

// fakeAnthropicProvider mirrors the shape of a real non-streaming Anthropic
// reply, using the token counts observed on a production span.
type fakeAnthropicProvider struct{}

func (fakeAnthropicProvider) Name() string                    { return "anthropic" }
func (fakeAnthropicProvider) SupportsModel(model string) bool { return true }

func (fakeAnthropicProvider) Chat(ctx context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	return gw.ChatCompletionResponse{
		ID:    "msg_test",
		Model: "claude-opus-4-7",
		Usage: gw.Usage{PromptTokens: 65, CompletionTokens: 226, TotalTokens: 291},
	}, nil
}

func (fakeAnthropicProvider) Embed(ctx context.Context, req gw.EmbeddingsRequest) (gw.EmbeddingsResponse, error) {
	return gw.EmbeddingsResponse{}, nil
}

func (fakeAnthropicProvider) ChatStream(ctx context.Context, req gw.ChatCompletionRequest, onChunk func(gw.ChatResponseChunk) error) error {
	return nil
}

func anthropicCatalogCache(t *testing.T) *catalog.Cache {
	t.Helper()
	cache := catalog.NewCache()
	if err := cache.Load([]byte(anthropicCatalogYAML), []byte("providers: {}\n")); err != nil {
		t.Fatalf("loading catalog: %v", err)
	}
	if _, ok := cache.GetModel("anthropic", "claude-opus-4-7"); !ok {
		t.Fatal("precondition: catalog must resolve claude-opus-4-7")
	}
	return cache
}

func chatSpanAttributes(t *testing.T, catalogCache *catalog.Cache) map[string]any {
	t.Helper()

	prevCfg := telemetry.GetGlobalTracingConfig()
	telemetry.SetGlobalTracingConfig(&telemetry.TracingConfig{TraceProviderCalls: true})
	defer telemetry.SetGlobalTracingConfig(prevCfg)

	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	prevTP := telemetry.GetGlobalTracerProvider()
	telemetry.SetGlobalTracerProvider(tp)
	defer telemetry.SetGlobalTracerProvider(prevTP)

	mw := NewMiddlewareWithKey(fakeAnthropicProvider{}, catalogCache, "key-id", "test", "manual")
	if _, err := mw.Chat(context.Background(), gw.ChatCompletionRequest{Model: "claude-opus-4-7"}); err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}

	attributes := map[string]any{}
	for _, s := range exporter.GetSpans() {
		for _, a := range s.Attributes {
			attributes[string(a.Key)] = a.Value.AsInterface()
		}
	}
	if len(attributes) == 0 {
		t.Fatal("no span attributes recorded")
	}
	return attributes
}

// With a catalog the Anthropic span must carry llm.cost.total, which is the
// attribute the public model-metrics view sums into total_cost_usd. Every
// production Anthropic span was missing it, so the catalog's Cost series read
// a flat zero for the whole publisher.
func TestChatStampsCostForAnthropicWhenCatalogPresent(t *testing.T) {
	attributes := chatSpanAttributes(t, anthropicCatalogCache(t))

	total, ok := attributes["llm.cost.total"].(float64)
	if !ok {
		t.Fatalf("llm.cost.total missing from Anthropic span; attributes: %v", attributes)
	}

	// 65 input @ $0.005/1k + 226 output @ $0.025/1k
	want := 65*0.005/1000 + 226*0.025/1000
	if math.Abs(total-want) > 1e-9 {
		t.Errorf("llm.cost.total = %v, want %v", total, want)
	}
	if _, ok := attributes["llm.usage_details"]; !ok {
		t.Error("llm.usage_details must accompany a priced span")
	}
}

func TestChatWithoutCatalogRecordsNoTotalCost(t *testing.T) {
	a := chatSpanAttributes(t, nil)
	if a["cost.unpriced"] != true || a["llm.cost"] != nil || a["llm.cost.total"] != nil {
		t.Error("a missing catalog must leave the measured tokens explicitly unpriced")
	}
}

func TestCatalogSpanPriceProvenance(t *testing.T) {
	a := chatSpanAttributes(t, anthropicCatalogCache(t))
	if a["cost.source"] != "catalog.native" || a["cost.provider"] != "anthropic" || a["cost.model"] != "claude-opus-4-7" || a["cost.rate_version"] == nil || a["cost.actual_usd"] != nil {
		t.Error("native estimate must identify provider, model and rate version")
	}
	a = chatSpanAttributes(t, catalog.NewCache())
	if a["cost.unpriced"] != true || a["llm.cost.total"] != nil || a["cost.estimated_usd"] != nil || a["llm.cost_details"] != nil {
		t.Errorf("missing catalog row represented as total=%v, unpriced=%v", a["llm.cost.total"], a["cost.unpriced"])
	}
}

// The billing adapter can price a partial stream before the upstream has
// emitted a final usage chunk. The trace needs the same immutable quote.
type interruptedProvider struct{ fakeAnthropicProvider }

func (interruptedProvider) ChatStream(ctx context.Context, _ gw.ChatCompletionRequest, _ func(gw.ChatResponseChunk) error) error {
	billingmeter.ObserveSettle(ctx, billingmeter.SettledUsage{
		AttemptID: "settled", Provider: "anthropic", Modality: billingmeter.MetricChat, Model: "snapshot",
		Estimated: true, InputTokens: 50, OutputTokens: 12, CacheReadTokens: 10, CacheWriteTokens: 30, CacheWrite1hTokens: 20,
		CatalogUSD: 0.001, InputUSD: .0004, OutputUSD: .0006, Priceable: true, RateVersion: "original", PricedModel: "tiered",
	})
	return context.Canceled
}
func TestInterruptedStreamMatchesSettlement(t *testing.T) {
	cfg := telemetry.GetGlobalTracingConfig()
	telemetry.SetGlobalTracingConfig(&telemetry.TracingConfig{TraceProviderCalls: true})
	defer telemetry.SetGlobalTracingConfig(cfg)
	exporter := tracetest.NewInMemoryExporter()
	prev := telemetry.GetGlobalTracerProvider()
	telemetry.SetGlobalTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter)))
	defer telemetry.SetGlobalTracerProvider(prev)
	p := NewMiddlewareWithKey(interruptedProvider{}, anthropicCatalogCache(t), "", "", "")
	if err := p.ChatStream(t.Context(), gw.ChatCompletionRequest{Model: "claude-opus-4-7"}, func(gw.ChatResponseChunk) error { return nil }); err == nil {
		t.Fatal("expected canceled stream")
	}
	a := map[string]any{}
	for _, s := range exporter.GetSpans() {
		for _, attr := range s.Attributes {
			a[string(attr.Key)] = attr.Value.AsInterface()
		}
	}
	for k, v := range map[string]any{"billing.attempt_id": "settled", "cost.usage_estimated": true, "llm.tokens.cache_write_1h": int64(20), "llm.tokens.input": int64(50), "llm.cost.total": .001, "llm.cost.input": .0004, "cost.rate_version": "original", "llm.response.model": "snapshot"} {
		if a[k] != v {
			t.Errorf("%s=%v, want %v", k, a[k], v)
		}
	}
}

type failedUnaryProvider struct{ fakeAnthropicProvider }

func (failedUnaryProvider) Chat(ctx context.Context, _ gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	billingmeter.ObserveSettle(ctx, billingmeter.SettledUsage{AttemptID: "partial", Provider: "anthropic", Model: "snapshot", Modality: billingmeter.MetricChat,
		InputTokens: 51, OutputTokens: 12, CacheReadTokens: 10, CacheWriteTokens: 12, CacheWrite1hTokens: 4,
		Priceable: true, RateVersion: "original", PricedModel: "priced", CatalogUSD: .012, InputUSD: .01, OutputUSD: .002})
	return gw.ChatCompletionResponse{}, context.Canceled
}
func (failedUnaryProvider) Embed(context.Context, gw.EmbeddingsRequest) (gw.EmbeddingsResponse, error) {
	return gw.EmbeddingsResponse{Model: "claude-opus-4-7", Usage: &gw.Usage{PromptTokens: 31}}, context.Canceled
}
func TestInterruptedUnaryKeepsReportedCosts(t *testing.T) {
	for _, chat := range []bool{true, false} {
		cfg := telemetry.GetGlobalTracingConfig()
		telemetry.SetGlobalTracingConfig(&telemetry.TracingConfig{TraceProviderCalls: true})
		defer telemetry.SetGlobalTracingConfig(cfg)
		exporter := tracetest.NewInMemoryExporter()
		prev := telemetry.GetGlobalTracerProvider()
		telemetry.SetGlobalTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter)))
		defer telemetry.SetGlobalTracerProvider(prev)
		p := NewMiddlewareWithKey(failedUnaryProvider{}, anthropicCatalogCache(t), "", "", "")
		var err error
		if chat {
			_, err = p.Chat(t.Context(), gw.ChatCompletionRequest{Model: "alias"})
		} else {
			_, err = p.Embed(t.Context(), gw.EmbeddingsRequest{Model: "alias", Input: "unavailable"})
		}
		if err != context.Canceled {
			t.Fatalf("expected cancellation, got %v", err)
		}
		a := map[string]any{}
		for _, span := range exporter.GetSpans() {
			for _, attr := range span.Attributes {
				a[string(attr.Key)] = attr.Value.AsInterface()
			}
		}
		want := map[string]any{"llm.tokens.input": int64(31), "llm.tokens.total": int64(31), "llm.response.model": "claude-opus-4-7"}
		if chat {
			want = map[string]any{"billing.attempt_id": "partial", "llm.tokens.cache_write_1h": int64(4), "llm.tokens.total": int64(63), "llm.tokens.input": int64(51), "llm.cost.total": .012, "cost.rate_version": "original", "llm.response.model": "snapshot"}
		}
		for k, v := range want {
			if a[k] != v {
				t.Errorf("chat=%v %s=%v, want %v", chat, k, a[k], v)
			}
		}
		if v, _ := a["llm.cost.total"].(float64); v <= 0 {
			t.Errorf("chat=%v: missing price", chat)
		}
	}
}
