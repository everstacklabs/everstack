package v1

import (
	"math"
	"net/http"
	"testing"

	"github.com/everstacklabs/everstack/internal/api/internalauth"
	"github.com/everstacklabs/everstack/internal/evaluations"
	"github.com/everstacklabs/everstack/internal/inferenceusage"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	"github.com/stretchr/testify/require"
)

func TestEvaluationReceiptOnlyForSignedTenantAndKeepsIncompletePrice(t *testing.T) {
	ctx := contextkeys.WithTenantID(t.Context(), "org")
	h := http.Header{}
	output := http.Header{}
	calls := []inferenceusage.Call{{ID: "paid", Source: inferenceusage.SourceSettlement, Model: "actual", Input: 100, USD: .04}, {ID: "unknown", Source: inferenceusage.SourceUnknown, Input: 20}}
	reportEvaluationUsage(withEvaluationCost(ctx, h, output.Set), calls)
	require.Empty(t, output)
	h.Set(internalauth.GatewayIdentityHeader, internalauth.SignGatewayIdentity(internalauth.GatewayIdentity{TenantID: "org", EvaluationProcedure: gatewaypb.GatewayService_ChatCompletion_FullMethodName}))
	internalauth.SetGatewayTransportHeader(h)
	reportEvaluationUsage(withEvaluationCost(contextkeys.WithTenantID(ctx, "other"), h, output.Set), calls)
	require.Empty(t, output)
	auth := withEvaluationCost(ctx, h, output.Set)
	reportEvaluationUsage(auth, calls)
	require.Empty(t, output.Get(evaluations.EstimatedCostHeader))
	result := evaluations.DecodeInference(output.Get(evaluations.InferenceHeader))
	require.NotNil(t, result)
	require.Nil(t, result.EstimatedUsd)
	require.Equal(t, .04, result.KnownSubtotalUsd)
	require.EqualValues(t, 120, result.InputTokens)
	require.Len(t, result.Calls, 2)
	reportEvaluationUsage(auth, []inferenceusage.Call{{ID: "free", Source: inferenceusage.SourceCache, Input: 10}})
	cached := evaluations.DecodeInference(output.Get(evaluations.InferenceHeader))
	require.NotNil(t, cached.EstimatedUsd)
	require.Zero(t, *cached.EstimatedUsd)
}

func TestEvaluationCostOnlyForOwnSignedChat(t *testing.T) {
	ctx := contextkeys.WithTenantID(t.Context(), "org")
	var prices []string
	write := func(key, value string) {
		if key != evaluations.EstimatedCostHeader {
			t.Errorf("unexpected metadata key %s", key)
		}
		prices = append(prices, value)
	}
	cost := metrics.CostDetails{Priceable: true, EstimatedUSD: 0.00023}
	h := http.Header{}
	reportEvaluationCost(withEvaluationCost(ctx, h, write), cost)
	h.Set(internalauth.GatewayIdentityHeader, internalauth.SignGatewayIdentity(internalauth.GatewayIdentity{TenantID: "org", EvaluationProcedure: gatewaypb.GatewayService_ChatCompletion_FullMethodName}))
	reportEvaluationCost(withEvaluationCost(ctx, h, write), cost)
	internalauth.SetGatewayTransportHeader(h)
	reportEvaluationCost(withEvaluationCost(contextkeys.WithTenantID(ctx, "another"), h, write), cost)
	bound := withEvaluationCost(ctx, h, write)
	reportEvaluationCost(bound, metrics.CostDetails{EstimatedUSD: 0.2})
	for _, v := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		reportEvaluationCost(bound, metrics.CostDetails{Priceable: true, EstimatedUSD: v})
	}
	for _, id := range []internalauth.GatewayIdentity{
		{TenantID: "org", KeyID: "id", Hash: "hash"},
		{TenantID: "org", EvaluationProcedure: gatewaypb.GatewayService_ListModels_FullMethodName},
	} {
		h.Set(internalauth.GatewayIdentityHeader, internalauth.SignGatewayIdentity(id))
		reportEvaluationCost(withEvaluationCost(ctx, h, write), cost)
	}
	if len(prices) > 0 {
		t.Fatalf("leaked internal or invalid costs: %v", prices)
	}
	reportEvaluationCost(bound, cost)
	if len(prices) != 1 || prices[0] != "0.00023" {
		t.Fatalf("estimate %v", prices)
	}
}
