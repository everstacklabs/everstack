package v1

import (
	"context"
	"encoding/json"
	"testing"

	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	"github.com/everstacklabs/everstack/internal/billingmeter"
	"github.com/everstacklabs/everstack/internal/enterprise"
	"github.com/everstacklabs/everstack/internal/inferenceusage"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	agentsquery "github.com/everstacklabs/everstack/internal/query/handlers/agents"
	"github.com/everstacklabs/everstack/internal/services/catalog"
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestAgentUsageReceiptsAgreeLiveAndOnReload(t *testing.T) {
	calls := []inferenceusage.Call{
		{ID: "a", Provider: "real", Model: "variant", Source: inferenceusage.SourceSettlement, RateVersion: "cost-v1", Input: 10, Output: 4, CacheWrite: 5, CacheWrite1h: 3, USD: .001},
		{ID: "b", Provider: "other", Model: "unknown", Source: inferenceusage.SourceUnknown, Input: 6, Output: 1},
	}
	live := runtimeEventToProto(&agentrt.Event{Type: agentrt.EventTurnEnd, SessionID: "session", TurnNumber: 2, Usage: &agentrt.UsageDelta{PromptTokens: 16, CompletionTokens: 5, TotalTokens: 21}, ModelCalls: calls})
	require.NotNil(t, live.GetTurn().GetInference())
	raw, err := json.Marshal(calls)
	require.NoError(t, err)
	rm := &agentsquery.AgentSessionTurnReadModel{SessionID: "session", TurnNumber: 2, PromptTokens: 16, CompletionTokens: 5, TotalTokens: 21}
	require.Nil(t, turnReadModelToProto(rm).Inference)
	rm.ModelCalls = raw
	got := turnReadModelToProto(rm).Inference
	require.True(t, proto.Equal(got, live.GetTurn().GetInference()))
	require.Nil(t, got.EstimatedUsd)
	require.Equal(t, .001, got.KnownSubtotalUsd)
	require.EqualValues(t, 1, got.UnpricedCalls)
	require.EqualValues(t, 3, got.CacheWrite_1HTokens)
	require.Equal(t, "cost-v1", got.Calls[0].RateVersion)
	require.Nil(t, got.Calls[1].EstimatedUsd)
}

type agentUsageMonitor struct {
	enterprise.LicenseMonitor
	recorded []enterprise.RequestMetrics
}

func (m *agentUsageMonitor) RecordRequestWithMetrics(r enterprise.RequestMetrics) error {
	m.recorded = append(m.recorded, r)
	return nil
}

func TestRunUsageMonitorCountsOneRequestWithCapturedRates(t *testing.T) {
	m := &agentUsageMonitor{LicenseMonitor: enterprise.LicenseMonitorFromContext(context.Background())}
	s := &Server{ctx: context.WithValue(context.Background(), contextkeys.LicenseMonitor, enterprise.LicenseMonitor(m))}
	s.reportRunUsage([]inferenceusage.Call{
		{ID: "a", Provider: "served", Model: "actual", Input: 3, Output: 1, USD: .004, Source: inferenceusage.SourceSettlement},
		{ID: "b", Provider: "other", Model: "fallback", Input: 9, Output: 4, USD: .008, Source: inferenceusage.SourceSettlement},
	})
	s.reportRunUsage(nil)
	require.Len(t, m.recorded, 1)
	require.EqualValues(t, 12, m.recorded[0].InputTokens)
	require.EqualValues(t, 5, m.recorded[0].OutputTokens)
	require.InDelta(t, .012, m.recorded[0].EstimatedCost, 1e-12)
}

type failedCodingProvider struct{ resolvingTestProvider }

func (p *failedCodingProvider) Chat(ctx context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	billingmeter.ObserveSettle(ctx, billingmeter.SettledUsage{AttemptID: "partial", Provider: "real", Model: "actual", InputTokens: 17, OutputTokens: 6, CatalogUSD: .018, Priceable: true})
	return gw.ChatCompletionResponse{}, context.Canceled
}

func TestCodingKeepsUsageFromInterruptedModel(t *testing.T) {
	r := gw.NewRegistry()
	r.Register(&failedCodingProvider{resolvingTestProvider{name: "fixture", model: "edit"}})
	s := &Server{engine: agentrt.NewEngine(r, gw.NewRouter(r, nil), nil)}
	reply, err := s.planCodingEdit(t.Context(), "task", "@fixture/edit", "system", "input")
	require.Error(t, err)
	require.Equal(t, "real", reply.Provider)
	require.Equal(t, 17, reply.InputTokens)
	require.Equal(t, 6, reply.OutputTokens)
	require.NotNil(t, reply.EstimateUSD)
	require.Equal(t, .018, *reply.EstimateUSD)
}

func TestRunUsageMonitorKeepsCacheSavingsAndUnknownsSeparate(t *testing.T) {
	cat := catalog.NewCache()
	require.NoError(t, cat.Load([]byte("providers:\n  openai: {name: openai, models: [{name: gpt-4o-mini, input_cost_per_1k: 0.00015, output_cost_per_1k: 0.0006, capabilities: [chat], status: available}]}\n"), []byte("providers: {}\n")))
	metrics.SetGlobalCalculator(metrics.NewCostCalculatorFromCache(cat))
	t.Cleanup(func() { metrics.SetGlobalCalculator(nil) })
	m := &agentUsageMonitor{LicenseMonitor: enterprise.LicenseMonitorFromContext(context.Background())}
	s := &Server{ctx: context.WithValue(context.Background(), contextkeys.LicenseMonitor, enterprise.LicenseMonitor(m))}
	s.reportRunUsage([]inferenceusage.Call{
		{ID: "a", Provider: "p", Model: "paid", Input: 1, Source: inferenceusage.SourceSettlement, USD: .12},
		{ID: "b", Provider: "openai", Model: "gpt-4o-mini", Input: 1000000, Source: inferenceusage.SourceCache},
		{ID: "c", Provider: "other", Model: "missing", Input: 1, Source: inferenceusage.SourceUnknown},
		{ID: "d", Provider: "other", Model: "missing", Input: 80, Source: inferenceusage.SourceCache},
	})
	require.Len(t, m.recorded, 1)
	req := m.recorded[0]
	require.Equal(t, .12, req.EstimatedCost)
	require.InDelta(t, .15, req.CacheSavings, 1e-12, "a cached model call in a multi-call turn has no charge and an independent saving")
	require.EqualValues(t, 1, req.UnpricedModelCalls)
	require.EqualValues(t, 1, req.UnpricedCachedCalls)
	require.False(t, req.CacheHit, "the entire turn was not served from cache")
}
