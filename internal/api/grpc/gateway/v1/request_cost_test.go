package v1

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/internal/enterprise"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/services/catalog"
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
)

func captureLicenseUsage(s *Server) *countingMonitor {
	m := &countingMonitor{LicenseMonitor: enterprise.LicenseMonitorFromContext(s.ctx)}
	s.ctx = context.WithValue(s.ctx, contextkeys.LicenseMonitor, enterprise.LicenseMonitor(m))
	return m
}

func TestChatUsesSettledPriceOnce(t *testing.T) {
	for _, tt := range []struct {
		name                string
		stream, fail, abort bool
	}{
		{"primary", false, false, false}, {"stream", true, false, false}, {"fallback", false, true, false}, {"stream fallback", true, true, false}, {"interrupted stream", true, false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			sink := newAttemptSink()
			primary := &scriptedModel{name: "pp", model: "m-primary", streamFailAfterContent: tt.abort}
			if tt.fail {
				primary.fail = errors.New("upstream 503")
			}
			s := attemptServer(t, sink, []validator.FallbackFactorConfig{{Name: "backup", Priority: 1, Strategy: "priority", Models: models("m-a")}}, primary, &scriptedModel{name: "pa", model: "m-a"})
			m := captureLicenseUsage(s)
			ctx := contextkeys.WithTenantID(context.Background(), "tenant-1")
			err := processChatCompletion(ctx, s, chatReq("m-primary", tt.stream), func(*pb.ChatCompletionResponse) error { return nil })
			if (err != nil) != tt.abort {
				t.Fatal(err)
			}
			got := m.records()
			if len(got) != 1 || got[0].OutputTokens != 100 || got[0].EstimatedCost <= 0 || (!tt.abort && (got[0].InputTokens != 1000 || math.Abs(got[0].EstimatedCost-.013) > 1e-12)) {
				t.Errorf("license records=%+v, want one request valued at provider list price", got)
			}
		})
	}
}

func TestEmbeddingUsageFollowsServedPrice(t *testing.T) {
	for _, strategy := range []string{"direct", "priority", "parallel", "unpriced"} {
		t.Run(strategy, func(t *testing.T) {
			primary := &routeModel{name: "pp", model: "m-primary"}
			if strategy == "priority" || strategy == "parallel" {
				primary.fail = errors.New("upstream 503")
			}
			fb := validator.FallbackConfig{Factors: []validator.FallbackFactorConfig{{Name: "backup", Priority: 1, Strategy: strategy, Models: models("m-a")}}}
			s := routeServerBilled(t, newAttemptSink(), fb, primary, &routeModel{name: "pa", model: "m-a"})
			if strategy == "unpriced" {
				s = routeServer(t, fb, primary)
			}
			m := captureLicenseUsage(s)
			ctx := contextkeys.WithTenantID(context.Background(), "tenant-1")
			var u *pb.EmbeddingsUsage
			err := processEmbeddings(ctx, s, &pb.EmbeddingsRequest{Model: "m-primary", Input: "12345678"}, func(resp *pb.EmbeddingsResponse) error { u = resp.Usage; return nil })
			if err != nil {
				t.Fatal(err)
			}
			records := m.records()
			if u == nil || len(records) != 1 || records[0].InputTokens != 2 || u.PromptTokens != 2 {
				t.Fatalf("record=%+v usage=%+v", records, u)
			}
			if strategy == "unpriced" {
				if u.Cost != nil || records[0].UnpricedModelCalls != 1 {
					t.Fatal("unknown cost was advertised as a measured zero")
				}
			} else if records[0].UnpricedModelCalls != 0 || math.Abs(u.GetCost()-.00002) > 1e-12 || records[0].EstimatedCost != u.GetCost() {
				t.Errorf("record=%+v usage=%+v", records, u)
			}
		})
	}
}

func TestCachedUsageSeparatesZeroSpendAndUnpricedSavings(t *testing.T) {
	ctx := t.Context()
	s := &Server{ctx: ctx}
	m := captureLicenseUsage(s)
	cat := catalog.NewCache()
	require.NoError(t, cat.Load([]byte(attemptCatalog), []byte("providers: {}\n")))
	metrics.SetGlobalCalculator(metrics.NewCostCalculatorFromCache(cat))
	t.Cleanup(func() { metrics.SetGlobalCalculator(nil) })
	for _, model := range []string{"m-primary", "no-rate"} {
		s.reportCachedChat(ctx, trace.SpanFromContext(ctx), gw.ChatCompletionResponse{
			Model: model, Usage: gw.Usage{PromptTokens: 1000, CompletionTokens: 100, Provider: "pp"},
		}, 1)
	}
	got := m.records()
	require.Len(t, got, 2)
	for i, record := range got {
		require.True(t, record.CacheHit)
		require.Zero(t, record.EstimatedCost)
		require.Zero(t, record.UnpricedModelCalls)
		require.EqualValues(t, i, record.UnpricedCachedCalls)
	}
	require.InDelta(t, .013, got[0].CacheSavings, 1e-12)
	require.Zero(t, got[1].CacheSavings)
}
