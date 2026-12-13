package v1

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/everstacklabs/everstack/internal/retention"
	eval "github.com/everstacklabs/everstack/internal/services/eval_runner"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1"
)

func samplingError(err error) error {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return connect.NewError(connect.CodeNotFound, errors.New("live evaluation not found"))
	case errors.Is(err, eval.ErrTrafficUnavailable):
		return connect.NewError(connect.CodeUnavailable, eval.ErrTrafficUnavailable)
	case errors.Is(err, eval.ErrSamplingBusy), errors.Is(err, retention.ErrContentPersistence):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, eval.ErrInvalidEvaluation), errors.Is(err, eval.ErrEvaluationChanged):
		return evaluationError(err)
	default:
		return connect.NewError(connect.CodeInternal, errors.New("could not access live evaluations"))
	}
}

func (s *EvalServer) CreateSamplingEvalRule(ctx context.Context, req *connect.Request[pb.CreateSamplingEvalRuleRequest]) (*connect.Response[pb.CreateSamplingEvalRuleResponse], error) {
	db, tenant, err := s.evaluationDB(ctx)
	if err != nil {
		return nil, err
	}
	m := req.Msg
	rec := &eval.SamplingEvalRuleRecord{TenantID: tenant, Name: m.Name, Description: m.GetDescription(),
		ScorerConfigIDs: m.ScorerConfigIds, SampleRate: 1, Enabled: m.Enabled == nil || m.GetEnabled(), LookbackSeconds: 300, IntervalSeconds: int(m.GetIntervalSeconds()),
		EvaluationID: sql.NullString{Valid: m.GetEvaluationId() != "", String: m.GetEvaluationId()}}
	if m.SampleRate != nil {
		rec.SampleRate = *m.SampleRate
	}
	if m.LookbackSeconds != nil {
		rec.LookbackSeconds = int(*m.LookbackSeconds)
	}
	if m.FilterPredicate != nil {
		rec.FilterPredicate, err = m.FilterPredicate.MarshalJSON()
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid filter"))
		}
	}
	if err := eval.SaveSamplingEvalRule(ctx, db, rec); err != nil {
		return nil, samplingError(err)
	}
	return connect.NewResponse(&pb.CreateSamplingEvalRuleResponse{Rule: samplingRuleToProto(rec)}), nil
}

func (s *EvalServer) GetSamplingEvalRule(ctx context.Context, req *connect.Request[pb.GetSamplingEvalRuleRequest]) (*connect.Response[pb.GetSamplingEvalRuleResponse], error) {
	db, tenant, err := s.evaluationDB(ctx)
	if err != nil {
		return nil, err
	}
	rec, err := eval.GetSamplingEvalRule(ctx, db, req.Msg.Id, tenant)
	if err != nil {
		return nil, samplingError(err)
	}
	return connect.NewResponse(&pb.GetSamplingEvalRuleResponse{Rule: samplingRuleToProto(rec)}), nil
}

func (s *EvalServer) ListSamplingEvalRules(ctx context.Context, req *connect.Request[pb.ListSamplingEvalRulesRequest]) (*connect.Response[pb.ListSamplingEvalRulesResponse], error) {
	db, tenant, err := s.evaluationDB(ctx)
	if err != nil {
		return nil, err
	}
	m := req.Msg
	rules, total, err := eval.ListSamplingEvalRules(ctx, db, tenant, m.GetEvaluationId(), m.GetEnabledOnly(), int(m.GetLimit()), int(m.GetOffset()))
	if err != nil {
		return nil, samplingError(err)
	}
	out := &pb.ListSamplingEvalRulesResponse{Total: int32(total)}
	for i := range rules {
		out.Rules = append(out.Rules, samplingRuleToProto(&rules[i]))
	}
	return connect.NewResponse(out), nil
}

func (s *EvalServer) UpdateSamplingEvalRule(ctx context.Context, req *connect.Request[pb.UpdateSamplingEvalRuleRequest]) (*connect.Response[pb.UpdateSamplingEvalRuleResponse], error) {
	db, tenant, err := s.evaluationDB(ctx)
	if err != nil {
		return nil, err
	}
	m := req.Msg
	rec, err := eval.GetSamplingEvalRule(ctx, db, m.Id, tenant)
	if err != nil {
		return nil, samplingError(err)
	}
	if m.ExpectedRevision != nil && *m.ExpectedRevision != rec.Revision {
		return nil, samplingError(eval.ErrEvaluationChanged)
	}
	pauseOnly := m.Enabled != nil && !*m.Enabled && m.Name == nil && m.Description == nil && m.SampleRate == nil && m.FilterPredicate == nil &&
		m.LookbackSeconds == nil && m.IntervalSeconds == nil && len(m.ScorerConfigIds) == 0 && m.EvaluationId == nil
	if pauseOnly {
		if err := eval.PauseSamplingEvalRule(ctx, db, rec); err != nil {
			return nil, samplingError(err)
		}
		return connect.NewResponse(&pb.UpdateSamplingEvalRuleResponse{Rule: samplingRuleToProto(rec)}), nil
	}
	if m.Name != nil {
		rec.Name = *m.Name
	}
	if m.Description != nil {
		rec.Description = *m.Description
	}
	if m.SampleRate != nil {
		rec.SampleRate = *m.SampleRate
	}
	if m.LookbackSeconds != nil {
		rec.LookbackSeconds = int(*m.LookbackSeconds)
	}
	if m.IntervalSeconds != nil {
		rec.IntervalSeconds = int(*m.IntervalSeconds)
	}
	if m.Enabled != nil {
		rec.Enabled = *m.Enabled
	}
	if m.EvaluationId != nil {
		rec.EvaluationID = sql.NullString{String: *m.EvaluationId, Valid: *m.EvaluationId != ""}
	}
	if len(m.ScorerConfigIds) > 0 {
		rec.ScorerConfigIDs = m.ScorerConfigIds
	}
	if m.FilterPredicate != nil {
		rec.FilterPredicate, err = m.FilterPredicate.MarshalJSON()
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid filter"))
		}
	}
	if err := eval.SaveSamplingEvalRule(ctx, db, rec); err != nil {
		return nil, samplingError(err)
	}
	return connect.NewResponse(&pb.UpdateSamplingEvalRuleResponse{Rule: samplingRuleToProto(rec)}), nil
}

func (s *EvalServer) DeleteSamplingEvalRule(ctx context.Context, req *connect.Request[pb.DeleteSamplingEvalRuleRequest]) (*connect.Response[pb.DeleteSamplingEvalRuleResponse], error) {
	db, tenant, err := s.evaluationDB(ctx)
	if err != nil {
		return nil, err
	}
	if err := eval.DeleteSamplingEvalRule(ctx, db, req.Msg.Id, tenant); err != nil {
		return nil, samplingError(err)
	}
	return connect.NewResponse(&pb.DeleteSamplingEvalRuleResponse{Success: true}), nil
}

func (s *EvalServer) RunSamplingEvalRuleNow(ctx context.Context, req *connect.Request[pb.RunSamplingEvalRuleNowRequest]) (*connect.Response[pb.RunSamplingEvalRuleNowResponse], error) {
	tenant, err := requireTenantID(ctx, "")
	if err != nil {
		return nil, err
	}
	if s.samplingRunner == nil {
		return nil, samplingError(eval.ErrTrafficUnavailable)
	}
	summary, err := s.samplingRunner.ExecuteSamplingRule(ctx, tenant, req.Msg.Id)
	// A failure after claiming a rule may have committed partial results.
	// Return those counts with a safe, actionable explanation.
	if err != nil && (summary == nil || summary.ErrorMessage == "") {
		return nil, samplingError(err)
	}
	return connect.NewResponse(&pb.RunSamplingEvalRuleNowResponse{TracesMatched: int32(summary.TracesMatched), TracesSampled: int32(summary.TracesSampled), ScoresRecorded: int32(summary.ScoresRecorded), Error: summary.ErrorMessage}), nil
}

func samplingRuleToProto(rec *eval.SamplingEvalRuleRecord) *pb.SamplingEvalRule {
	out := &pb.SamplingEvalRule{
		Id: rec.ID, EvaluationId: rec.EvaluationID.String, Revision: rec.Revision,
		LastRunMatched: int32(rec.LastRunMatched), LastRunScores: int32(rec.LastRunScores), Running: rec.ClaimUntil.Valid && rec.ClaimUntil.Time.After(time.Now()),
		TenantId:          rec.TenantID,
		Name:              rec.Name,
		Description:       rec.Description,
		SampleRate:        rec.SampleRate,
		ScorerConfigIds:   []string(rec.ScorerConfigIDs),
		LookbackSeconds:   int32(rec.LookbackSeconds),
		IntervalSeconds:   int32(rec.IntervalSeconds),
		Enabled:           rec.Enabled,
		LastRunTraceCount: int32(rec.LastRunTraceCount),
		LastRunError:      rec.LastRunError,
		CreatedAt:         timestamppb.New(rec.CreatedAt),
		UpdatedAt:         timestamppb.New(rec.UpdatedAt),
	}
	if len(rec.FilterPredicate) > 0 {
		var asMap map[string]interface{}
		if err := json.Unmarshal(rec.FilterPredicate, &asMap); err == nil {
			if s, err := structpb.NewStruct(asMap); err == nil {
				out.FilterPredicate = s
			}
		}
	}
	if rec.LastRunAt.Valid {
		out.LastRunAt = timestamppb.New(rec.LastRunAt.Time)
	}
	if rec.LastProcessedTraceAt.Valid {
		out.LastProcessedTraceAt = timestamppb.New(rec.LastProcessedTraceAt.Time)
	}
	return out
}

func (g *EvalGrpcServer) CreateSamplingEvalRule(ctx context.Context, req *pb.CreateSamplingEvalRuleRequest) (*pb.CreateSamplingEvalRuleResponse, error) {
	resp, err := g.base.CreateSamplingEvalRule(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *EvalGrpcServer) GetSamplingEvalRule(ctx context.Context, req *pb.GetSamplingEvalRuleRequest) (*pb.GetSamplingEvalRuleResponse, error) {
	resp, err := g.base.GetSamplingEvalRule(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *EvalGrpcServer) ListSamplingEvalRules(ctx context.Context, req *pb.ListSamplingEvalRulesRequest) (*pb.ListSamplingEvalRulesResponse, error) {
	resp, err := g.base.ListSamplingEvalRules(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *EvalGrpcServer) UpdateSamplingEvalRule(ctx context.Context, req *pb.UpdateSamplingEvalRuleRequest) (*pb.UpdateSamplingEvalRuleResponse, error) {
	resp, err := g.base.UpdateSamplingEvalRule(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *EvalGrpcServer) DeleteSamplingEvalRule(ctx context.Context, req *pb.DeleteSamplingEvalRuleRequest) (*pb.DeleteSamplingEvalRuleResponse, error) {
	resp, err := g.base.DeleteSamplingEvalRule(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *EvalGrpcServer) RunSamplingEvalRuleNow(ctx context.Context, req *pb.RunSamplingEvalRuleNowRequest) (*pb.RunSamplingEvalRuleNowResponse, error) {
	resp, err := g.base.RunSamplingEvalRuleNow(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}
