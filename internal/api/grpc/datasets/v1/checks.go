package v1

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/structpb"

	datasetsquery "github.com/everstacklabs/everstack/internal/query/handlers/datasets"
	eval "github.com/everstacklabs/everstack/internal/services/eval_runner"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1"
)

// These are the only evaluation RPCs available to eval_checks.write. The
// restricted path cannot supply run settings or fetch a run's prompt or rows.
func (s *EvalServer) StartEvaluationCheck(ctx context.Context, req *connect.Request[pb.StartEvaluationCheckRequest]) (*connect.Response[pb.StartEvaluationCheckResponse], error) {
	db, tenant, err := s.evaluationDB(ctx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.Msg.EvaluationId) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("choose a saved evaluation"))
	}
	def, err := eval.GetSchedule(ctx, db, req.Msg.EvaluationId, tenant)
	if err != nil {
		return nil, checkError(evaluationError(err))
	}
	if len(def.ScorerConfigIDs) == 0 {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("save this evaluation with at least one scorer"))
	}
	created, err := s.CreateEvalRun(ctx, connect.NewRequest(&pb.CreateEvalRunRequest{
		Ci: true, EvaluationId: def.ID, EvaluationRevision: def.Revision, Name: req.Msg.Name,
	}))
	if err != nil {
		return nil, checkError(err)
	}
	run := created.Msg.EvalRun
	out := &pb.StartEvaluationCheckResponse{RunId: run.Id, EvaluationRevision: run.EvaluationRevision, BaselineRunId: run.BaselineRunId}
	for _, r := range run.GateResults {
		out.Gates = append(out.Gates, r.Gate)
	}
	return connect.NewResponse(out), nil
}

// Do not forward underlying database, model or configuration errors into CI logs.
func checkError(err error) error {
	code := connect.CodeOf(err)
	switch code {
	case connect.CodeNotFound:
		return connect.NewError(code, errors.New("evaluation or check not found"))
	case connect.CodeAborted:
		return connect.NewError(code, errors.New("the evaluation changed, run the check again"))
	case connect.CodeResourceExhausted:
		return connect.NewError(code, errors.New("evaluation limit reached"))
	default:
		return connect.NewError(code, errors.New("could not run this check. Check the evaluation in Everstack"))
	}
}

func (s *EvalServer) GetEvaluationCheck(ctx context.Context, req *connect.Request[pb.GetEvaluationCheckRequest]) (*connect.Response[pb.GetEvaluationCheckResponse], error) {
	db, tenant, err := s.evaluationDB(ctx)
	if err != nil {
		return nil, err
	}
	id, runID := req.Msg.EvaluationId, req.Msg.RunId
	if id == "" || runID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("provide the evaluation and check IDs"))
	}
	rows, err := datasetsquery.GetRunsByID(ctx, db, tenant, []string{runID})
	if err != nil {
		return nil, checkError(evaluationError(err))
	}
	if len(rows) != 1 || rows[0].Trigger != "ci" || rows[0].EvaluationID.String != id {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("evaluation check not found"))
	}
	run := evalRunToProto(&rows[0])
	out := &pb.GetEvaluationCheckResponse{RunId: run.Id, EvaluationRevision: run.EvaluationRevision, BaselineRunId: run.BaselineRunId,
		Status: run.Status, TotalItems: run.TotalItems, CompletedItems: run.CompletedItems, FailedItems: run.FailedItems,
		GateResults: run.GateResults, Scores: checkScores(run.ScoreSummary)}
	if run.Status == "completed" && run.BaselineRunId != "" {
		compare, err := s.CompareEvalRuns(ctx, connect.NewRequest(&pb.CompareEvalRunsRequest{EvalRunIds: []string{run.BaselineRunId, run.Id}}))
		if err != nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("could not compare the check with its original baseline"))
		}
		out.Overall, out.ScorerResults, out.MatchMode = compare.Msg.Overall, compare.Msg.ScorerResults, compare.Msg.MatchMode
	}
	return connect.NewResponse(out), nil
}

func checkScores(summary *structpb.Struct) []*pb.EvaluationCheckScore {
	var scores []*pb.EvaluationCheckScore
	for _, raw := range summary.GetFields()["scores"].GetListValue().GetValues() {
		f := raw.GetStructValue().GetFields()
		score := &pb.EvaluationCheckScore{Name: f["name"].GetStringValue(), Count: int32(f["count"].GetNumberValue())}
		if n, ok := f["avgScore"].GetKind().(*structpb.Value_NumberValue); ok {
			score.Average = &n.NumberValue
		}
		if score.Name == "fix_attempt_verdict" {
			score.VerdictCounts = map[string]int32{}
			for _, bucket := range f["labels"].GetListValue().GetValues() {
				v := bucket.GetStructValue().GetFields()
				label := v["label"].GetStringValue()
				switch label {
				case "win", "fail", "draw", "no_change":
					score.VerdictCounts[label] = int32(v["count"].GetNumberValue())
				}
			}
		}
		scores = append(scores, score)
	}
	return scores
}

func (g *EvalGrpcServer) StartEvaluationCheck(ctx context.Context, req *pb.StartEvaluationCheckRequest) (*pb.StartEvaluationCheckResponse, error) {
	resp, err := g.base.StartEvaluationCheck(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *EvalGrpcServer) GetEvaluationCheck(ctx context.Context, req *pb.GetEvaluationCheckRequest) (*pb.GetEvaluationCheckResponse, error) {
	resp, err := g.base.GetEvaluationCheck(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}
