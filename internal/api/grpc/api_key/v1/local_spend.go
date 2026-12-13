package v1

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/billingmeter"
	"github.com/everstacklabs/everstack/internal/enterprise"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/api_key/v1"
	"github.com/jmoiron/sqlx"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Match gateway.meterFor and leave mode unknown on an older or unmetered
// deployment. A billing service process cannot infer this gateway's flag.
func (s *Server) organizationBudgetMode() *bool {
	if s == nil || s.ctx == nil {
		return nil
	}
	shared, _ := s.ctx.Value(contextkeys.SharedGatewayMode).(bool)
	db, _ := s.ctx.Value(contextkeys.BillingDB).(*sqlx.DB)
	if !shared || db == nil {
		return nil
	}
	return proto.Bool(billingmeter.SpendLimitEnforced())
}

func (s *Server) localMeter() *billingmeter.LocalKeyMeter {
	if s == nil || s.ctx == nil || enterprise.ManagedGateway() {
		return nil
	}
	if shared, _ := s.ctx.Value(contextkeys.SharedGatewayMode).(bool); shared {
		return nil
	}
	db, _ := s.ctx.Value(contextkeys.PrimaryDB).(*sqlx.DB)
	if db == nil {
		return nil
	}
	return billingmeter.NewLocalKeyMeter(db)
}
func (s *Server) localLimitsForUpdate(p *pb.ApiKeyLocalSpendLimits) (*billingmeter.LocalKeyLimits, error) {
	if p == nil {
		return nil, nil
	}
	if !s.localMeter().Active() {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("local key spend limits are available only on self-hosted gateways; use Cloud billing for managed keys"))
	}
	limits := &billingmeter.LocalKeyLimits{DailyMicros: p.DailyMicros, MonthlyMicros: p.MonthlyMicros}
	if err := limits.Validate(); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	return limits, nil
}
func (s *Server) attachLocalSpend(ctx context.Context, keys []*pb.ApiKey) {
	meter := s.localMeter()
	if !meter.Active() || len(keys) == 0 {
		return
	}
	ids := make([]string, 0, len(keys))
	for _, k := range keys {
		ids = append(ids, k.Id)
		k.LocalSpend = &pb.ApiKeyLocalSpend{}
	}
	totals, err := meter.ReadSpend(ctx, contextkeys.GetTenantID(ctx), ids)
	if err != nil {
		logger.WithError(err).Warn("local key spend summary unavailable")
		return // Key management remains usable; unavailable never renders as zero spend.
	}
	now := time.Now().UTC()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	for _, k := range keys {
		total := totals[k.Id]
		k.LocalSpend = &pb.ApiKeyLocalSpend{Available: true, Limits: &pb.ApiKeyLocalSpendLimits{DailyMicros: proto.Int64(total.DailyMicros), MonthlyMicros: proto.Int64(total.MonthlyMicros)}, Today: localWindowProto(total.Today, day.AddDate(0, 0, 1)), Month: localWindowProto(total.Month, month.AddDate(0, 1, 0))}
	}
}
func localWindowProto(w billingmeter.LocalKeyWindow, reset time.Time) *pb.ApiKeyLocalSpendWindow {
	return &pb.ApiKeyLocalSpendWindow{SpentMicros: w.SpentMicros, PendingMicros: w.PendingMicros, InputTokens: w.InputTokens, OutputTokens: w.OutputTokens, Attempts: w.Attempts, UnpricedAttempts: w.UnpricedAttempts, ResetsAt: timestamppb.New(reset)}
}
