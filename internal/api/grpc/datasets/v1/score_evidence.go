package v1

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	eval "github.com/everstacklabs/everstack/internal/services/eval_runner"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1"
)

// Separate procedure rules preserve the read permission for each source.
// Callers can still inspect run scores when trace storage is not configured.
func (s *EvalServer) scoreEvidence(ctx context.Context, m *pb.ListScoreEvidenceRequest, source string) (*connect.Response[pb.ListScoreEvidenceResponse], error) {
	db, tenant, err := s.evaluationDB(ctx)
	if err != nil {
		return nil, err
	}
	if m.Offset < 0 || m.Limit < 0 || (m.RuleId != "" && source != "traffic") || m.ScorerId == "" && m.RuleId == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("provide a scorer or live rule and nonnegative pagination"))
	}
	limit := min(100, int(m.Limit))
	if limit == 0 {
		limit = 25
	}
	var rows []eval.ScoreEvidence
	switch source {
	case "run":
		rows, err = eval.RunScores(ctx, db, tenant, m.ScorerId, limit+1, int(m.Offset))
	case "review":
		actor := contextkeys.GetAuthenticatedUserID(ctx)
		if actor == "" && contextkeys.GetAPIKeyID(ctx) != "" {
			actor = "api_key:" + contextkeys.GetAPIKeyID(ctx)
		}
		rows, err = eval.ReviewScores(ctx, db, tenant, actor, m.ScorerId, limit+1, int(m.Offset))
	case "traffic":
		rows, err = s.samplingRunner.TrafficScores(ctx, tenant, m.ScorerId, m.RuleId, limit+1, int(m.Offset))
	}
	if err != nil {
		if errors.Is(err, eval.ErrTrafficUnavailable) {
			return nil, samplingError(err)
		}
		return nil, connect.NewError(connect.CodeInternal, errors.New("could not read score history"))
	}
	out := &pb.ListScoreEvidenceResponse{HasMore: len(rows) > limit}
	for _, v := range rows[:min(len(rows), limit)] {
		value, err := structpb.NewValue(v.Value)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, errors.New("invalid score value"))
		}
		out.Scores = append(out.Scores, &pb.ScoreEvidence{Id: v.ID, ScorerId: v.ScorerID, ScorerName: v.ScorerName, Source: v.Source, ItemId: v.ItemID, RecordedAt: timestamppb.New(v.RecordedAt), Value: value, ParentId: v.ParentID, ParentName: v.ParentName})
	}
	return connect.NewResponse(out), nil
}

func (s *EvalServer) ListRunScores(ctx context.Context, r *connect.Request[pb.ListScoreEvidenceRequest]) (*connect.Response[pb.ListScoreEvidenceResponse], error) {
	return s.scoreEvidence(ctx, r.Msg, "run")
}
func (g *EvalGrpcServer) ListRunScores(ctx context.Context, r *pb.ListScoreEvidenceRequest) (*pb.ListScoreEvidenceResponse, error) {
	resp, err := g.base.ListRunScores(ctx, connect.NewRequest(r))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (s *EvalServer) ListReviewScores(ctx context.Context, r *connect.Request[pb.ListScoreEvidenceRequest]) (*connect.Response[pb.ListScoreEvidenceResponse], error) {
	return s.scoreEvidence(ctx, r.Msg, "review")
}
func (g *EvalGrpcServer) ListReviewScores(ctx context.Context, r *pb.ListScoreEvidenceRequest) (*pb.ListScoreEvidenceResponse, error) {
	resp, err := g.base.ListReviewScores(ctx, connect.NewRequest(r))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (s *EvalServer) ListTrafficScores(ctx context.Context, r *connect.Request[pb.ListScoreEvidenceRequest]) (*connect.Response[pb.ListScoreEvidenceResponse], error) {
	return s.scoreEvidence(ctx, r.Msg, "traffic")
}
func (g *EvalGrpcServer) ListTrafficScores(ctx context.Context, r *pb.ListScoreEvidenceRequest) (*pb.ListScoreEvidenceResponse, error) {
	resp, err := g.base.ListTrafficScores(ctx, connect.NewRequest(r))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}
