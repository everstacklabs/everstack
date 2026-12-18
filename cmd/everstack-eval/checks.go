package main

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/structpb"

	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1/datasetsconnect"
)

type comparisonReader func(context.Context) (*pb.CompareEvalRunsResponse, error)

// Both paths feed the same threshold evaluator. Saved evaluations only use
// aggregate check RPCs, so a CI key never needs access to the underlying run.
type ciRun struct {
	client                   datasetsconnect.EvalServiceClient
	id, baseline, evaluation string
	started                  *pb.StartEvaluationCheckResponse
}

func launch(ctx context.Context, client datasetsconnect.EvalServiceClient, req *pb.CreateEvalRunRequest, evaluation, baseline, label string) (*ciRun, error) {
	job := &ciRun{client: client, baseline: baseline, evaluation: evaluation}
	if evaluation != "" {
		started, err := client.StartEvaluationCheck(ctx, connect.NewRequest(&pb.StartEvaluationCheckRequest{EvaluationId: evaluation, Name: label}))
		if err != nil {
			return nil, err
		}
		job.started = started.Msg
		job.id, job.baseline = job.started.RunId, job.started.BaselineRunId
	} else {
		created, err := client.CreateEvalRun(ctx, connect.NewRequest(req))
		if err != nil {
			return nil, err
		}
		job.id = created.Msg.GetEvalRun().GetId()
	}
	if job.id == "" || job.started != nil && job.started.EvaluationRevision <= 0 {
		return nil, errors.New("the gateway did not return a valid evaluation run")
	}
	return job, nil
}

func (job *ciRun) poll(ctx context.Context) (*pb.EvalRun, comparisonReader, error) {
	if job.started != nil {
		got, err := job.client.GetEvaluationCheck(ctx, connect.NewRequest(&pb.GetEvaluationCheckRequest{EvaluationId: job.evaluation, RunId: job.id}))
		if err != nil {
			return nil, nil, err
		}
		if !matchesLaunch(job.started, got.Msg) {
			return nil, nil, errors.New("check no longer matches the saved revision, gates or baseline")
		}
		return checkRun(got.Msg), func(context.Context) (*pb.CompareEvalRunsResponse, error) {
			return &pb.CompareEvalRunsResponse{Overall: got.Msg.Overall, ScorerResults: got.Msg.ScorerResults, MatchMode: got.Msg.MatchMode}, nil
		}, nil
	}
	resp, err := job.client.GetEvalRun(ctx, connect.NewRequest(&pb.GetEvalRunRequest{Id: job.id}))
	if err != nil {
		return nil, nil, err
	}
	if resp.Msg.GetEvalRun().GetId() != job.id {
		return nil, nil, errors.New("the gateway returned a different run")
	}
	return resp.Msg.EvalRun, func(ctx context.Context) (*pb.CompareEvalRunsResponse, error) {
		cmp, err := job.client.CompareEvalRuns(ctx, connect.NewRequest(&pb.CompareEvalRunsRequest{EvalRunIds: []string{job.baseline, job.id}, Persist: true}))
		if err != nil {
			return nil, err
		}
		return cmp.Msg, nil
	}, nil
}

func matchesLaunch(start *pb.StartEvaluationCheckResponse, result *pb.GetEvaluationCheckResponse) bool {
	if result.RunId != start.RunId || result.EvaluationRevision != start.EvaluationRevision ||
		result.BaselineRunId != start.BaselineRunId || len(result.GateResults) != len(start.Gates) {
		return false
	}
	for i, g := range start.Gates {
		got := result.GateResults[i].GetGate()
		if got == nil || g.GetScorerConfigId() == "" || g.GetScorerConfigId() != got.ScorerConfigId || g.Minimum != got.Minimum {
			return false
		}
	}
	return true
}

func checkRun(c *pb.GetEvaluationCheckResponse) *pb.EvalRun {
	scores := make([]any, 0, len(c.Scores))
	for _, score := range c.Scores {
		entry := map[string]any{"name": score.Name, "count": float64(score.Count)}
		if score.Average != nil {
			entry["avgScore"] = *score.Average
		}
		var labels []any
		for name, count := range score.VerdictCounts {
			labels = append(labels, map[string]any{"label": name, "count": float64(count)})
		}
		if len(labels) > 0 {
			entry["labels"] = labels
		}
		scores = append(scores, entry)
	}
	summary, _ := structpb.NewStruct(map[string]any{"scores": scores})
	return &pb.EvalRun{Id: c.RunId, Status: c.Status, TotalItems: c.TotalItems, CompletedItems: c.CompletedItems,
		FailedItems: c.FailedItems, EvaluationRevision: c.EvaluationRevision, GateResults: c.GateResults, ScoreSummary: summary}
}

func comparable(c *pb.CompareEvalRunsResponse) bool {
	if c.GetOverall() != nil {
		switch c.Overall.Grade {
		case pb.ComparisonGrade_COMPARISON_GRADE_IMPROVEMENT, pb.ComparisonGrade_COMPARISON_GRADE_TIE, pb.ComparisonGrade_COMPARISON_GRADE_REGRESSION, pb.ComparisonGrade_COMPARISON_GRADE_TRADEOFF:
			return true
		}
		return false
	}
	for _, name := range []string{"has_regression", "hasRegression", "regressed"} {
		if _, ok := c.GetComparison().GetFields()[name].GetKind().(*structpb.Value_BoolValue); ok {
			return true
		}
	}
	return false
}
