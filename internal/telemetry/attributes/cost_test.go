package attributes

import (
	"context"
	"testing"

	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

func TestRootAndGenerationUseSameSplit(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	cost := metrics.CostDetails{Priceable: true, InputTokens: 30, InputCost: 0.25, CachedCost: 0.5, OutputCost: 0.25, EstimatedUSD: 1, RateVersion: "fixture"}
	for _, write := range []func(trace.Span, metrics.CostDetails){SetCatalogCost, SetLLMCatalogCost} {
		for _, price := range []metrics.CostDetails{cost, {InputTokens: 30}} {
			_, span := tp.Tracer("test").Start(context.Background(), "fixture")
			write(span, price)
			span.End()
			a := map[string]any{}
			for _, k := range rec.Ended()[len(rec.Ended())-1].Attributes() {
				a[string(k.Key)] = k.Value.AsInterface()
			}
			if !price.Priceable {
				if a["cost.unpriced"] != true || a[CostEstimatedUSD] != nil || a[LLMCostTotal] != nil {
					t.Fatalf("unpriced=%v", a)
				}
				continue
			}
			if a["cost.rate_version"] != "fixture" || a[CostActualUSD] != nil {
				t.Fatal(a)
			}
			i, o, total := CostInputUSD, CostOutputUSD, CostEstimatedUSD
			if a[LLMCostTotal] != nil {
				i, o, total = LLMCostInput, LLMCostOutput, LLMCostTotal
			}
			if a[i] != 0.75 || a[o] != 0.25 || a[total] != float64(1) {
				t.Errorf("wrong native split: %v", a)
			}
		}
	}
}
