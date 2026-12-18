package v1

import (
	"context"
	"math"
	"net/http"
	"strconv"

	"github.com/everstacklabs/everstack/internal/api/internalauth"
	"github.com/everstacklabs/everstack/internal/evaluations"
	"github.com/everstacklabs/everstack/internal/inferenceusage"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
)

// The OpenAI response omits provider identity. For the gateway's own
// evaluation runner, return the same provider-resolved, cache-aware estimate
// as the trace. Never expose the private header to ordinary chat clients.
type evaluationCostKey struct{}

func withEvaluationCost(ctx context.Context, hdr http.Header, send func(string, string)) context.Context {
	identity, ok := internalauth.EvaluationIdentity(hdr)
	if !ok || identity.EvaluationProcedure != gatewaypb.GatewayService_ChatCompletion_FullMethodName ||
		identity.TenantID != contextkeys.GetTenantID(ctx) {
		return ctx
	}
	return context.WithValue(ctx, evaluationCostKey{}, send)
}

func reportEvaluationCost(ctx context.Context, cost metrics.CostDetails) {
	send, _ := ctx.Value(evaluationCostKey{}).(func(string, string))
	if send == nil || !cost.Priceable || cost.EstimatedUSD <= 0 || math.IsNaN(cost.EstimatedUSD) || math.IsInf(cost.EstimatedUSD, 0) {
		return
	}
	// A missing estimate must not turn an otherwise valid completion into an error.
	send(evaluations.EstimatedCostHeader, strconv.FormatFloat(cost.EstimatedUSD, 'g', -1, 64))
}

// The legacy positive-only amount cannot distinguish a free cache hit
// from a request where one of several calls could not be priced.
func reportEvaluationUsage(ctx context.Context, calls []inferenceusage.Call) {
	send, _ := ctx.Value(evaluationCostKey{}).(func(string, string))
	if send == nil {
		return
	}
	receipt := inferenceusage.Receipt(calls)
	if encoded := evaluations.EncodeInference(receipt); encoded != "" {
		send(evaluations.InferenceHeader, encoded)
	}
	if receipt != nil && receipt.EstimatedUsd != nil {
		reportEvaluationCost(ctx, metrics.CostDetails{Priceable: true, EstimatedUSD: *receipt.EstimatedUsd})
	}
}
