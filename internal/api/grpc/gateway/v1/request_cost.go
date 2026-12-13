package v1

import (
	"context"

	"github.com/everstacklabs/everstack/internal/inferenceusage"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	fpmetrics "github.com/everstacklabs/everstack/internal/lib/handlers/gateway/metrics"
	attrs "github.com/everstacklabs/everstack/internal/telemetry/attributes"
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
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
	if len(calls) == 1 {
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
	fpmetrics.RecordCost(t.InputUSD, t.OutputUSD, 0)
	s.recordUsageMetrics(in, out, t.USD, 0, false)
}
