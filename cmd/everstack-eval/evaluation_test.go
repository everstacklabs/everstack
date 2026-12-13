package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/structpb"

	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1/datasetsconnect"
)

type evalService struct {
	datasetsconnect.UnimplementedEvalServiceHandler
	t      *testing.T
	result *pb.GetEvaluationCheckResponse
}

func (s *evalService) StartEvaluationCheck(_ context.Context, req *connect.Request[pb.StartEvaluationCheckRequest]) (*connect.Response[pb.StartEvaluationCheckResponse], error) {
	if req.Header().Get("x-evs-api-key") != "test-only" || req.Header().Get("Authorization") != "" || req.Header().Get("x-api-key") != "" || req.Msg.EvaluationId != "eval" {
		s.t.Error("incorrect credentials or evaluation")
	}
	return connect.NewResponse(&pb.StartEvaluationCheckResponse{RunId: "candidate", EvaluationRevision: 3, Gates: []*pb.EvalGate{{ScorerConfigId: "a", Minimum: .95}}, BaselineRunId: "pinned"}), nil
}
func (s *evalService) GetEvaluationCheck(_ context.Context, req *connect.Request[pb.GetEvaluationCheckRequest]) (*connect.Response[pb.GetEvaluationCheckResponse], error) {
	if req.Msg.RunId != "candidate" || req.Msg.EvaluationId != "eval" {
		s.t.Error("incorrect check")
	}
	return connect.NewResponse(s.result), nil
}

func TestSavedEvaluationCLI(t *testing.T) {
	t.Setenv("EVERSTACK_API_KEY", "test-only")
	actual := .9
	gate := &pb.EvalGateResult{ScorerName: "accuracy", Gate: &pb.EvalGate{ScorerConfigId: "a", Minimum: .95}, Actual: &actual}
	service := &evalService{t: t, result: &pb.GetEvaluationCheckResponse{RunId: "candidate", Status: "completed", BaselineRunId: "pinned", EvaluationRevision: 3, TotalItems: 10, CompletedItems: 10, GateResults: []*pb.EvalGateResult{gate}}}
	_, handler := datasetsconnect.NewEvalServiceHandler(service)
	server := httptest.NewServer(handler)
	defer server.Close()
	path := filepath.Join(t.TempDir(), "summary.md")
	args := []string{"--base-url", server.URL, "--quiet", "--evaluation", "eval", "--markdown-summary", path}
	if got := runCmd(args); got != exitThresholdFail {
		t.Fatalf("saved minimum did not block: %d", got)
	}
	actual = 1
	gate.Passed = true
	service.result.Overall = &pb.ComparisonVerdict{Grade: pb.ComparisonGrade_COMPARISON_GRADE_TIE}
	if got := runCmd(args); got != exitOK {
		t.Fatalf("expected baseline comparison: %d", got)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "accuracy") || !strings.Contains(string(data), "pinned") {
		t.Fatalf("summary: %s (%v)", data, err)
	}
	service.result.Overall.Grade = pb.ComparisonGrade_COMPARISON_GRADE_REGRESSION
	if got := runCmd(args); got != exitRegression {
		t.Errorf("regression passed: %d", got)
	}
	service.result.Overall = nil
	if got := runCmd(args); got != exitUsageOrServer {
		t.Errorf("missing comparison passed: %d", got)
	}
	service.result.Overall = &pb.ComparisonVerdict{Grade: pb.ComparisonGrade_COMPARISON_GRADE_TIE}
	service.result.BaselineRunId = "other"
	if got := runCmd(args); got != exitUsageOrServer {
		t.Errorf("wrong baseline passed: %d", got)
	}
	service.result.BaselineRunId = "pinned"
	gate.Gate.Minimum = .1
	if got := runCmd(args); got != exitUsageOrServer {
		t.Errorf("changed gate passed: %d", got)
	}
	service.result.GateResults = nil
	if got := runCmd(args); got != exitUsageOrServer {
		t.Errorf("missing gate results passed: %d", got)
	}
	if got := runCmd(append(args, "--dataset", "other")); got != exitUsageOrServer {
		t.Errorf("unexpected override: %d", got)
	}
}

func TestGateOnResultRequiresCompleteSample(t *testing.T) {
	for _, run := range []*pb.EvalRun{
		{Status: "cancelled"}, {Status: "failed"}, {Status: "completed"}, {Status: "completed", TotalItems: 2, CompletedItems: 1, FailedItems: 1},
	} {
		if got := gateOnResult(context.Background(), nil, run, nil, nil, "", "", t.Logf); got != exitUsageOrServer {
			t.Errorf("%v: returned %d", run, got)
		}
	}
}
func TestScoreSummaryFormats(t *testing.T) {
	summary, _ := structpb.NewStruct(map[string]any{"scores": []any{map[string]any{"name": "accuracy", "avgScore": 0.0}}, "answer": 1.0, "legacy": map[string]any{"avg": .4}, "bad": "zero"})
	got := extractScoreSummary(&pb.EvalRun{ScoreSummary: summary})
	if v, ok := got["accuracy"]; !ok || v != 0 || got["answer"] != 1 || got["legacy"] != .4 || len(got) != 3 {
		t.Errorf("incorrect scores: %v", got)
	}
}

func TestGatewayClientDoesNotForwardCredentials(t *testing.T) {
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("followed a redirect with gateway credentials")
	}))
	defer destination.Close()
	server := httptest.NewServer(http.RedirectHandler(destination.URL, http.StatusTemporaryRedirect))
	defer server.Close()
	resp, err := evaluationHTTPClient("test-key").Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusTemporaryRedirect {
		t.Fatalf("response %d", resp.StatusCode)
	}
}

func TestCheckScoreCoverageAndLabels(t *testing.T) {
	v := .96
	c := &pb.GetEvaluationCheckResponse{TotalItems: 10, Scores: []*pb.EvaluationCheckScore{
		{Name: "missing", Count: 9, Average: &v}, {Name: "complete", Count: 10, Average: &v},
		{Name: verdictScoreName, Count: 10, VerdictCounts: map[string]int32{"win": 8, "fail": 2}},
	}}
	run := checkRun(c)
	if got := extractScoreSummary(run); len(got) != 1 || got["complete"] != .96 {
		t.Fatalf("partial or categorical score included: %v", got)
	}
	if rates, ok := extractVerdictRates(run); !ok || rates["win"] != .8 || rates["fail"] != .2 || len(rates) != 4 {
		t.Fatalf("wrong rates %v, %v", rates, ok)
	}
	delete(c.Scores[2].VerdictCounts, "fail")
	if _, ok := extractVerdictRates(checkRun(c)); ok {
		t.Error("incomplete verdict counts accepted")
	}
}
