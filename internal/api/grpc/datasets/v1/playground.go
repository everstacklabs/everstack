package v1

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/api/surfaceauth"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	eval "github.com/everstacklabs/everstack/internal/services/eval_runner"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1"
)

func checkPlaygroundRead(ctx context.Context, db *sqlx.DB) error {
	const proc = "/everstack.datasets.v1.EvalService/GetPlaygroundPage"
	if (contextkeys.GetAPIKeyID(ctx) != "" || contextkeys.GetAPIKeyHash(ctx) != "") && !surfaceauth.Procedure(contextkeys.GetAPIKeySurfaces(ctx), proc) {
		return connect.NewError(connect.CodePermissionDenied, errors.New("this API key cannot read playground rows"))
	}
	if err := entryaccess.CheckPermission(ctx, db, proc, "evals.read"); err != nil {
		if errors.Is(err, entryaccess.ErrPolicyUnavailable) {
			return connect.NewError(connect.CodeUnavailable, err)
		}
		return connect.NewError(connect.CodePermissionDenied, err)
	}
	return nil
}

func playgroundSelection(v *pb.PlaygroundSelection) eval.PlaygroundSelection {
	return eval.PlaygroundSelection{RunID: v.GetRunId(), ComparisonID: v.GetComparisonId(), ScorerID: v.GetScorerId(), Subset: v.GetSubset(), Seed: v.GetSeed()}
}

func (s *EvalServer) GetPlaygroundPage(ctx context.Context, req *connect.Request[pb.GetPlaygroundPageRequest]) (*connect.Response[pb.GetPlaygroundPageResponse], error) {
	db, tenant, err := s.evaluationDB(ctx)
	if err != nil {
		return nil, err
	}
	m := req.Msg
	if (m.Selection == nil) == (m.DraftRunId == "") {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("choose the selection or the running draft"))
	}
	page, err := eval.GetPlaygroundPage(ctx, db, tenant, playgroundSelection(m.Selection), m.DraftRunId, int(m.Limit), int(m.Offset))
	if err != nil {
		return nil, evaluationError(err)
	}
	sel := page.Selection
	result := &pb.GetPlaygroundPageResponse{
		Completed: int32(page.Completed), Failed: int32(page.Failed),
		Selection:    &pb.PlaygroundSelection{RunId: sel.RunID, ComparisonId: sel.ComparisonID, ScorerId: sel.ScorerID, Subset: sel.Subset, Seed: sel.Seed},
		AgainstRunId: sel.AgainstRunID, Rows: comparisonRowsToProto(page.Rows), Total: int32(page.Total), ChangedScorers: page.Changed,
	}
	for _, metric := range page.Metrics {
		result.Metrics = append(result.Metrics, &pb.PlaygroundMetric{
			Name: metric.Name, ScorerId: metric.ScorerID, IsBoolean: metric.Boolean, Count: metric.Count,
			Original: metric.Original, Draft: metric.Draft, Better: metric.Better, Worse: metric.Worse, Kind: metric.Kind,
		})
	}
	return connect.NewResponse(result), nil
}

func (g *EvalGrpcServer) GetPlaygroundPage(ctx context.Context, req *pb.GetPlaygroundPageRequest) (*pb.GetPlaygroundPageResponse, error) {
	result, err := g.base.GetPlaygroundPage(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return result.Msg, nil
}
