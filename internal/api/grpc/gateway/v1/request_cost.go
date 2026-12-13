package v1

import (
	"context"

	"github.com/everstacklabs/everstack/internal/billingmeter"
	"github.com/everstacklabs/everstack/internal/inferenceusage"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	fpmetrics "github.com/everstacklabs/everstack/internal/lib/handlers/gateway/metrics"
	attrs "github.com/everstacklabs/everstack/internal/telemetry/attributes"
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// Keep a race leg's usage with its response. Only the winning leg is served
// by this handler. Each leg still has its own provider span and settlement.
type chatAttempt struct {
	response gw.ChatCompletionResponse
	calls    []inferenceusage.Call
}

func dispatchChat(ctx context.Context, router *gw.Router, req gw.ChatCompletionRequest) (chatAttempt, error) {
	ctx, observed := inferenceusage.Capture(ctx)
	resp, err := handleChatOn(ctx, router, req)
	return chatAttempt{response: resp, calls: observed.FinishChat(resp.Usage.Provider, resp.Model, &resp.Usage, false)}, err
}

// The license monitor counts gateway requests. A tool loop incurs multiple
// model costs but only one such request. The response keeps its final call's
// usage, and each call is valued separately before adding the amounts.
type chatRequestUsage struct {
	calls    inferenceusage.Recorder
	reported bool
}

func (r *chatRequestUsage) chat(ctx context.Context, router *gw.Router, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	a, err := dispatchChat(ctx, router, req)
	r.calls.Add(a.calls...)
	return a.response, err
}

func (r *chatRequestUsage) report(ctx context.Context, s *Server, span trace.Span) {
	if r.reported {
		return
	}
	r.reported = true
	calls := r.calls.Calls()
	if len(calls) == 0 {
		return
	}
	last := calls[len(calls)-1]
	t := inferenceusage.Sum(calls)
	span.SetAttributes(attribute.String("model.served", last.Model), attribute.String("provider", last.Provider))
	in, out := int64(t.Input), int64(t.Output)
	attrs.SetLLMTokens(span, in, out, in+out)
	attrs.SetRootSpanBusinessMetrics(span, 0, 0, 0, 0, 0, 0, in, out, in+out, 0, 0, 0)
	if t.CacheRead+t.CacheWrite > 0 {
		attrs.SetLLMTokenBreakdown(span, &attrs.TokenBreakdown{CachedTokens: int64(t.CacheRead + t.CacheWrite), CacheReadTokens: int64(t.CacheRead), CacheWriteTokens: int64(t.CacheWrite), CacheWrite1hTokens: int64(t.CacheWrite1h)}, nil, nil)
	}
	var savings float64
	cacheHit := true
	for _, c := range calls {
		if c.Source != inferenceusage.SourceCache {
			cacheHit = false
			continue
		}
		savings += metrics.CalculateUsageCost(c.Provider, c.Model, c.Tokens()).EstimatedUSD
	}
	if cacheHit {
		attrs.SetCostDetails(span, 0, 0, savings, 0, "cached")
		span.SetAttributes(attribute.String("cost.source", inferenceusage.SourceCache))
	} else if len(calls) == 1 {
		attrs.SetCatalogCost(span, last.Cost())
		if last.Estimated {
			span.SetAttributes(attribute.Bool("cost.usage_estimated", true))
		}
	} else if t.Unpriced > 0 {
		span.SetAttributes(attribute.Bool("cost.unpriced", true), attribute.Int("cost.unpriced_calls", t.Unpriced), attribute.Float64("cost.known_subtotal_usd", t.USD))
	} else {
		span.SetAttributes(attribute.String("cost.source", "catalog.aggregate"), attribute.Float64(attrs.CostEstimatedUSD, t.USD), attribute.Float64(attrs.CostInputUSD, t.InputUSD), attribute.Float64(attrs.CostOutputUSD, t.OutputUSD))
	}
	if t.Unpriced == 0 {
		reportEvaluationCost(ctx, metrics.CostDetails{Priceable: true, EstimatedUSD: t.USD})
	}
	fpmetrics.RecordTokens(in, out)
	fpmetrics.RecordCost(t.InputUSD, t.OutputUSD, savings)
	s.recordUsageMetrics(in, out, t.USD, savings, cacheHit)
}

type embeddingAttempt struct {
	gw.EmbeddingsResponse
	call inferenceusage.Call
}

// dispatchEmbedding uses exactly the price and token count the metering
// middleware observed. Unmetered routes fall back to their served identity.
func dispatchEmbedding(ctx context.Context, router *gw.Router, req gw.EmbeddingsRequest) (embeddingAttempt, error) {
	ctx, observed := inferenceusage.Capture(ctx)
	resp, err := handleEmbeddingsOn(ctx, router, req)
	if err != nil {
		return embeddingAttempt{}, err
	}
	for _, c := range observed.Calls() {
		if c.Modality == billingmeter.MetricEmbeddings {
			return embeddingAttempt{resp, c}, nil
		}
	}
	c := inferenceusage.FromUsage(resp.Usage.Provider, resp.Model, metrics.TokenUsage{Input: resp.Usage.PromptTokens}, false)
	c.Estimated = resp.Usage.Estimated
	return embeddingAttempt{resp, c}, nil
}

func (a embeddingAttempt) report(s *Server, span trace.Span) *gatewaypb.EmbeddingsUsage {
	c := a.call
	span.SetAttributes(attribute.String("provider", c.Provider), attribute.String("model.served", c.Model))
	if c.Estimated {
		span.SetAttributes(attribute.Bool("cost.usage_estimated", true))
	}
	attrs.SetLLMTokens(span, int64(c.Input), 0, int64(c.Input))
	attrs.SetCatalogCost(span, c.Cost())
	s.recordUsageMetrics(int64(c.Input), 0, c.USD, 0, false)
	u := &gatewaypb.EmbeddingsUsage{PromptTokens: int32(c.Input), TotalTokens: int32(c.Input)}
	if c.Priceable() {
		u.Cost = &c.USD
	}
	return u
}
