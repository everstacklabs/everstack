package tracing

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/telemetry"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type failedMeasuredUsage struct {
	fakeAnthropicProvider
	estimated bool
	onCall    func()
}

func (p failedMeasuredUsage) Chat(context.Context, gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	if p.onCall != nil {
		p.onCall()
	}
	return gw.ChatCompletionResponse{ID: "partial", Choices: []gw.Choice{{FinishReason: "stop"}}, Model: "claude-opus-4-7", Usage: gw.Usage{PromptTokens: 1000, CompletionTokens: 100, TotalTokens: 1100, Estimated: p.estimated}}, context.Canceled
}

func (p failedMeasuredUsage) Embed(context.Context, gw.EmbeddingsRequest) (gw.EmbeddingsResponse, error) {
	return gw.EmbeddingsResponse{Embedding: []float64{.5}, Model: "claude-opus-4-7", Usage: &gw.Usage{TotalTokens: 12, Estimated: p.estimated}}, context.Canceled
}

func traceProviderReceipts(t *testing.T) *tracetest.InMemoryExporter {
	t.Helper()
	cfg := telemetry.GetGlobalTracingConfig()
	telemetry.SetGlobalTracingConfig(&telemetry.TracingConfig{TraceProviderCalls: true})
	prev := telemetry.GetGlobalTracerProvider()
	exporter := tracetest.NewInMemoryExporter()
	telemetry.SetGlobalTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter)))
	t.Cleanup(func() { telemetry.SetGlobalTracingConfig(cfg); telemetry.SetGlobalTracerProvider(prev) })
	return exporter
}

func TestTracingReturnsOnlyMeasuredUsageOnFailure(t *testing.T) {
	traceProviderReceipts(t)
	for _, estimated := range []bool{false, true} {
		p := NewMiddlewareWithCatalog(failedMeasuredUsage{estimated: estimated}, anthropicCatalogCache(t))
		c, err := p.Chat(t.Context(), gw.ChatCompletionRequest{Model: "alias"})
		require.ErrorIs(t, err, context.Canceled)
		require.Empty(t, c.Choices)
		require.Empty(t, c.ID)
		e, err := p.Embed(t.Context(), gw.EmbeddingsRequest{Model: "alias", Input: "hidden"})
		require.ErrorIs(t, err, context.Canceled)
		require.Empty(t, e.Embedding)
		if estimated {
			require.Zero(t, c.Usage)
			require.Nil(t, e.Usage)
			continue
		}
		require.NotNil(t, e.Usage)
		require.Equal(t, "claude-opus-4-7", e.Model)
		require.Equal(t, 12, e.Usage.PromptTokens)
		require.Equal(t, "claude-opus-4-7", c.Model)
		require.Equal(t, 1100, c.Usage.TotalTokens)
	}
}
