package v1

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/internal/enterprise"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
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
				if u.Cost != nil {
					t.Fatal("unknown cost was advertised as a measured zero")
				}
			} else if math.Abs(u.GetCost()-.00002) > 1e-12 || records[0].EstimatedCost != u.GetCost() {
				t.Errorf("record=%+v usage=%+v", records, u)
			}
		})
	}
}
