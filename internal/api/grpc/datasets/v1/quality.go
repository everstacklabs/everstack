package v1

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	eval "github.com/everstacklabs/everstack/internal/services/eval_runner"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1"
)

func qualityDays(n int32) (int, error) {
	switch n {
	case 0:
		return 7, nil
	case 1, 7, 14, 30:
		return int(n), nil
	default:
		return 0, connect.NewError(connect.CodeInvalidArgument, errors.New("select 1, 7, 14 or 30 days"))
	}
}

func (s *EvalServer) GetDatasetQuality(ctx context.Context, req *connect.Request[pb.GetDatasetQualityRequest]) (*connect.Response[pb.GetDatasetQualityResponse], error) {
	db, tenant, err := s.evaluationDB(ctx)
	if err != nil {
		return nil, err
	}
	data, err := eval.DatasetQuality(ctx, db, tenant, req.Msg.EvaluationId)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("could not read dataset results"))
	}
	out := &pb.GetDatasetQualityResponse{}
	for _, v := range data {
		out.Measures = append(out.Measures, &pb.DatasetMeasure{
			ScorerId: v.ScorerID, DatasetId: v.DatasetID, DatasetName: v.DatasetName, EvaluationId: v.EvaluationID, RunId: v.RunID, RunNumber: v.RunNumber,
			RunName: v.RunName, Model: v.Model, Status: v.Status, CreatedAt: timestamppb.New(v.CreatedAt), FailureReason: v.FailureReason,
			Total: v.Total, Failed: v.Failed, Scored: v.Scored, Mean: v.Mean, Minimum: v.Minimum,
			BaselineRunId: v.BaselineRunID, BaselineMean: v.BaselineMean, PairedMean: v.PairedMean, Paired: v.Paired, Worse: v.Worse, Verdict: v.Verdict, IsBaseline: v.IsBaseline,
		})
	}
	return connect.NewResponse(out), nil
}

func (s *EvalServer) GetTrafficQuality(ctx context.Context, req *connect.Request[pb.GetTrafficQualityRequest]) (*connect.Response[pb.GetTrafficQualityResponse], error) {
	_, tenant, err := s.evaluationDB(ctx)
	if err != nil {
		return nil, err
	}
	days, err := qualityDays(req.Msg.Days)
	if err != nil {
		return nil, err
	}
	data, err := s.samplingRunner.TrafficQuality(ctx, tenant, req.Msg.EvaluationId, days)
	if err != nil {
		if errors.Is(err, eval.ErrTrafficUnavailable) {
			return nil, samplingError(err)
		}
		return nil, connect.NewError(connect.CodeInternal, errors.New("could not read live quality"))
	}
	out := &pb.GetTrafficQualityResponse{}
	for _, v := range data {
		m := &pb.TrafficMeasure{ScorerId: v.ScorerID, RuleId: v.RuleID, LatestFlaggedTraceId: v.LatestFlaggedTraceID, LastScoredAt: timestamppb.New(v.LastScoredAt)}
		for _, point := range v.Days {
			m.Days = append(m.Days, &pb.TrafficDay{Day: point.Day, Scored: point.Scored, NumericCount: point.Numeric, Mean: point.Mean, Flagged: point.Flagged})
		}
		out.Measures = append(out.Measures, m)
	}
	return connect.NewResponse(out), nil
}

func (s *EvalServer) GetReviewQuality(ctx context.Context, req *connect.Request[pb.GetReviewQualityRequest]) (*connect.Response[pb.GetReviewQualityResponse], error) {
	db, tenant, err := s.evaluationDB(ctx)
	if err != nil {
		return nil, err
	}
	// The method itself requires annotations.read. Agreement with a model
	// score also requires the caller's permission to see evaluation results.
	if err := entryaccess.CheckPermission(ctx, db, "/everstack.datasets.v1.EvalService/GetEvalRunItems", "evals.read"); err != nil {
		if errors.Is(err, entryaccess.ErrPolicyUnavailable) {
			return nil, connect.NewError(connect.CodeUnavailable, err)
		}
		return nil, connect.NewError(connect.CodePermissionDenied, err)
	}
	actor := contextkeys.GetAuthenticatedUserID(ctx)
	if actor == "" && contextkeys.GetAPIKeyID(ctx) != "" {
		actor = "api_key:" + contextkeys.GetAPIKeyID(ctx)
	}
	m := req.Msg
	if len(m.ItemIds) > 500 || len(m.ItemIds) > 0 && m.RunId == "" || m.RunId != "" && m.EvaluationId != "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("select one evaluation or one run with up to 500 responses"))
	}
	if m.LinkScorerId != "" && len(m.ItemIds) == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("select a response to find a scorer review"))
	}
	days, err := qualityDays(m.Days)
	if err != nil {
		return nil, err
	}
	data, links, err := eval.ReviewQuality(ctx, db, tenant, actor, eval.ReviewQualityFilter{
		EvaluationID: m.EvaluationId, RunID: m.RunId, Days: days,
		ItemIDs: m.ItemIds, LinkScorerID: m.LinkScorerId,
	})
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("could not read review progress"))
	}
	out := &pb.GetReviewQualityResponse{}
	for _, v := range data {
		out.Measures = append(out.Measures, &pb.ReviewMeasure{ScorerId: v.ScorerID, QueueId: v.QueueID, QueueName: v.QueueName, Waiting: v.Waiting, Reviewed: v.Reviewed, Comparable: v.Comparable, Agreed: v.Agreed, NextItemId: v.NextItemID})
	}
	for _, link := range links {
		out.Links = append(out.Links, &pb.ReviewLink{RunItemId: link.RunItemID, QueueId: link.QueueID, QueueItemId: link.QueueItemID})
	}
	return connect.NewResponse(out), nil
}

func (g *EvalGrpcServer) GetDatasetQuality(ctx context.Context, r *pb.GetDatasetQualityRequest) (*pb.GetDatasetQualityResponse, error) {
	resp, err := g.base.GetDatasetQuality(ctx, connect.NewRequest(r))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *EvalGrpcServer) GetTrafficQuality(ctx context.Context, r *pb.GetTrafficQualityRequest) (*pb.GetTrafficQualityResponse, error) {
	resp, err := g.base.GetTrafficQuality(ctx, connect.NewRequest(r))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *EvalGrpcServer) GetReviewQuality(ctx context.Context, r *pb.GetReviewQualityRequest) (*pb.GetReviewQualityResponse, error) {
	resp, err := g.base.GetReviewQuality(ctx, connect.NewRequest(r))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}
