package v1

import (
	"context"

	"github.com/everstacklabs/everstack/internal/billingmeter"
	"github.com/everstacklabs/everstack/internal/enterprise"
	"github.com/everstacklabs/everstack/internal/inferenceusage"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	fpmetrics "github.com/everstacklabs/everstack/internal/lib/handlers/gateway/metrics"
	attrs "github.com/everstacklabs/everstack/internal/telemetry/attributes"
	"github.com/everstacklabs/everstack/internal/telemetry/modelusage"
	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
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
	usage := &resp.Usage
	if err != nil && (usage.Estimated || usage.InvalidTokenCounts) {
		usage = nil
	}
	return chatAttempt{response: resp, calls: observed.FinishChat(resp.Usage.Provider, resp.Model, usage, false)}, err
}

// The license monitor counts gateway requests. A tool loop incurs multiple
// model costs but only one such request. The response keeps its final call's
// usage, and each call is valued separately before adding the amounts.
type modelRequestUsage struct {
	calls    inferenceusage.Recorder
	reported bool
}

func (r *modelRequestUsage) chat(ctx context.Context, router *gw.Router, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	a, err := dispatchChat(ctx, router, req)
	r.calls.Add(a.calls...)
	return a.response, err
}

func (r *modelRequestUsage) report(ctx context.Context, s *Server, span trace.Span) {
	if r.reported {
		return
	}
	r.reported = true
	calls := r.calls.Calls()
	if len(calls) == 0 {
		return
	}
	t, savings := inferenceusage.AnnotateSpan(span, calls)
	in, out := int64(t.Input), int64(t.Output)
	attrs.SetRootSpanBusinessMetrics(span, 0, 0, 0, 0, 0, 0, in, out, in+out, 0, 0, 0)
	reportEvaluationUsage(ctx, calls)
	fpmetrics.RecordTokens(in, out)
	fpmetrics.RecordCost(t.InputUSD, t.OutputUSD, savings.USD)
	s.recordUsageMetrics(enterprise.ModelRequestMetrics(t, savings))
}

// reportCachedChat uses the served provider stored alongside the response.
// Older entries sometimes only identify the model.
func (s *Server) reportCachedChat(ctx context.Context, span trace.Span, resp gw.ChatCompletionResponse, latencyMs int64) inferenceusage.CacheSavings {
	provider := resp.Usage.Provider
	if provider == "" {
		provider = s.getProviderForModel(ctx, resp.Model)
	}
	calls := []inferenceusage.Call{inferenceusage.FromUsage(provider, resp.Model, modelusage.FromChat(&resp.Usage), true)}
	t, savings := inferenceusage.AnnotateSpan(span, calls)
	in, out := int64(t.Input), int64(t.Output)
	attrs.SetRootSpanBusinessMetrics(span, 0, 0, 0, savings.USD, 0, 0, in, out, in+out, latencyMs, latencyMs, 0)
	reportEvaluationUsage(ctx, calls)
	fpmetrics.RecordTokens(in, out)
	fpmetrics.RecordCost(0, 0, savings.USD)
	s.recordUsageMetrics(enterprise.ModelRequestMetrics(t, savings))
	return savings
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
	for _, c := range observed.Calls() {
		if c.Modality == billingmeter.MetricEmbeddings {
			return embeddingAttempt{resp, c}, err
		}
	}
	if err != nil && (resp.Usage == nil || resp.Usage.Estimated || resp.Usage.InvalidTokenCounts || resp.Usage.PromptTokens <= 0) {
		return embeddingAttempt{}, err
	}
	c := inferenceusage.FromUsage(resp.Usage.Provider, resp.Model, modelusage.FromChat(resp.Usage), false)
	c.Estimated = resp.Usage.Estimated
	c.Modality = billingmeter.MetricEmbeddings
	if billingmeter.AttemptKindFrom(ctx) == billingmeter.KindFallback {
		c.Reason = "fallback"
	}
	return embeddingAttempt{resp, c}, err
}

func (r *modelRequestUsage) addEmbedding(a embeddingAttempt) {
	if a.call.ID != "" {
		r.calls.Add(a.call)
	}
}

// The public response describes the served vector. Other measured
// attempts belong only in the request aggregate and their own spans.
func (a embeddingAttempt) usage() *gatewaypb.EmbeddingsUsage {
	c := a.call
	u := &gatewaypb.EmbeddingsUsage{PromptTokens: int32(c.Input), TotalTokens: int32(c.Input)}
	if c.Priceable() {
		u.Cost = &c.USD
	}
	return u
}
