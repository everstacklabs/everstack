package tracing

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/everstacklabs/everstack/internal/inferenceusage"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
)

func TestUnmeteredProviderAndParentKeepOneDispatchPrice(t *testing.T) {
	exporter := traceProviderReceipts(t)
	cat := anthropicCatalogCache(t)
	metrics.SetGlobalCalculator(metrics.NewCostCalculatorFromCache(cat))
	t.Cleanup(func() { metrics.SetGlobalCalculator(nil) })
	p := NewMiddlewareWithCatalog(failedMeasuredUsage{onCall: func() {
		require.NoError(t, cat.Refresh([]byte(strings.Replace(anthropicCatalogYAML, "0.005", "0.05", 1)), []byte("providers: {}")))
	}}, cat)
	ctx, attempt := inferenceusage.Capture(t.Context())
	c, err := p.Chat(ctx, gw.ChatCompletionRequest{Model: "alias"})
	require.ErrorIs(t, err, context.Canceled)
	calls := attempt.FinishChat(p.Name(), c.Model, &c.Usage, false)
	attrs := map[string]any{}
	for _, span := range exporter.GetSpans() {
		for _, a := range span.Attributes {
			attrs[string(a.Key)] = a.Value.AsInterface()
		}
	}
	require.Equal(t, .0075, attrs["llm.cost.total"])
	require.Len(t, calls, 1)
	require.Equal(t, .0075, calls[0].USD)
	require.Equal(t, calls[0].RateVersion, attrs["cost.rate_version"])
}
