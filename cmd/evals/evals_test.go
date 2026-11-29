package evals

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	datasetsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1/datasetsconnect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/structpb"
)

type evalDatasetHandler struct {
	datasetsconnect.UnimplementedDatasetServiceHandler
}

func (evalDatasetHandler) ListDatasets(_ context.Context, req *connect.Request[datasetsv1.ListDatasetsRequest]) (*connect.Response[datasetsv1.ListDatasetsResponse], error) {
	if req.Msg.GetOffset() > 0 {
		return connect.NewResponse(&datasetsv1.ListDatasetsResponse{}), nil
	}
	return connect.NewResponse(&datasetsv1.ListDatasetsResponse{Datasets: []*datasetsv1.Dataset{{Id: "dataset-1", Name: "support-cases"}}}), nil
}

type evalsHandler struct {
	datasetsconnect.UnimplementedEvalServiceHandler
	mu              sync.Mutex
	created         *datasetsv1.CreateEvalRunRequest
	empty           bool
	getFailures     int
	pending         bool
	summaryFailures int
}

func (h *evalsHandler) CreateEvalRun(_ context.Context, req *connect.Request[datasetsv1.CreateEvalRunRequest]) (*connect.Response[datasetsv1.CreateEvalRunResponse], error) {
	h.mu.Lock()
	h.created = req.Msg
	h.mu.Unlock()
	return connect.NewResponse(&datasetsv1.CreateEvalRunResponse{EvalRun: &datasetsv1.EvalRun{Id: "eval-created", Name: req.Msg.GetName(), DatasetId: req.Msg.GetDatasetId(), Status: "pending", EvalTargetType: req.Msg.GetEvalTargetType(), EvalTargetId: req.Msg.GetEvalTargetId(), ScorerConfigIds: req.Msg.GetScorerConfigIds()}}), nil
}

func (h *evalsHandler) ListEvalRuns(_ context.Context, req *connect.Request[datasetsv1.ListEvalRunsRequest]) (*connect.Response[datasetsv1.ListEvalRunsResponse], error) {
	if h.empty || req.Msg.GetOffset() > 0 {
		return connect.NewResponse(&datasetsv1.ListEvalRunsResponse{}), nil
	}
	return connect.NewResponse(&datasetsv1.ListEvalRunsResponse{EvalRuns: []*datasetsv1.EvalRun{testEvalRun("eval-1", "completed")}}), nil
}

func (h *evalsHandler) GetEvalRun(context.Context, *connect.Request[datasetsv1.GetEvalRunRequest]) (*connect.Response[datasetsv1.GetEvalRunResponse], error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.getFailures > 0 {
		h.getFailures--
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("temporarily unavailable"))
	}
	if h.pending {
		return connect.NewResponse(&datasetsv1.GetEvalRunResponse{EvalRun: testEvalRun("eval-created", "running")}), nil
	}
	return connect.NewResponse(&datasetsv1.GetEvalRunResponse{EvalRun: testEvalRun("eval-created", "completed")}), nil
}

func (h *evalsHandler) GetEvalRunSummary(context.Context, *connect.Request[datasetsv1.GetEvalRunSummaryRequest]) (*connect.Response[datasetsv1.GetEvalRunSummaryResponse], error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.summaryFailures > 0 {
		h.summaryFailures--
		return nil, connect.NewError(connect.CodeDeadlineExceeded, errors.New("summary timeout"))
	}
	summary, _ := structpb.NewStruct(map[string]any{"accuracy": 0.95})
	return connect.NewResponse(&datasetsv1.GetEvalRunSummaryResponse{EvalRun: testEvalRun("eval-created", "completed"), ScoreBreakdown: summary}), nil
}

func testEvalRun(id, status string) *datasetsv1.EvalRun {
	summary, _ := structpb.NewStruct(map[string]any{"accuracy": 0.9})
	return &datasetsv1.EvalRun{Id: id, Name: "nightly", DatasetId: "dataset-1", Status: status, EvalTargetType: "model", EvalTargetId: "gpt-5", TotalItems: 10, CompletedItems: 10, ScoreSummary: summary}
}

func TestEvalsListGetAndEmpty(t *testing.T) {
	server := newEvalsServer(t, &evalsHandler{})
	out, err := executeEvals(t, server.URL, "-o", "json", "list", "--status", "completed")
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(out), &decoded); err != nil || len(decoded["evals"].([]any)) != 1 {
		t.Fatalf("list output = %s, err = %v", out, err)
	}
	out, err = executeEvals(t, server.URL, "-o", "json", "get", "eval-1")
	if err != nil {
		t.Fatal(err)
	}
	var run map[string]any
	if err := json.Unmarshal([]byte(out), &run); err != nil || run["id"] != "eval-created" || run["score_summary"] == nil {
		t.Fatalf("get output = %s, err = %v", out, err)
	}
	out, err = executeEvals(t, newEvalsServer(t, &evalsHandler{empty: true}).URL, "list")
	if err != nil || !strings.Contains(out, "Start one") {
		t.Fatalf("empty output = %s, err = %v", out, err)
	}
}

func TestEvalRunForwardsDatasetTargetAndScorers(t *testing.T) {
	handler := &evalsHandler{}
	out, err := executeEvals(t, newEvalsServer(t, handler).URL, "run", "support-cases", "--model", "gpt-5", "--scorer", "scorer-1", "--name", "release-check")
	if err != nil {
		t.Fatal(err)
	}
	handler.mu.Lock()
	req := handler.created
	handler.mu.Unlock()
	if req.GetDatasetId() != "dataset-1" || req.GetEvalTargetType() != "model" || req.GetEvalTargetId() != "gpt-5" || req.GetName() != "release-check" || len(req.GetScorerConfigIds()) != 1 {
		t.Fatalf("create request = %+v", req)
	}
	if !strings.Contains(out, "Run ID: eval-created") || !strings.HasSuffix(strings.TrimSpace(out), "eval-created") {
		t.Fatalf("output = %q", out)
	}
}

func TestEvalRunWaitPrintsSummary(t *testing.T) {
	handler := &evalsHandler{}
	out, err := executeEvals(t, newEvalsServer(t, handler).URL, "run", "support-cases", "--model", "gpt-5", "--wait")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "finished with status completed") || !strings.Contains(out, "accuracy: 0.95") {
		t.Fatalf("wait output = %s", out)
	}
}

func TestEvalRunWaitRetriesTransientErrors(t *testing.T) {
	originalInterval, originalRetry := waitPollInterval, waitRetryBase
	waitPollInterval, waitRetryBase = time.Millisecond, time.Millisecond
	t.Cleanup(func() { waitPollInterval, waitRetryBase = originalInterval, originalRetry })
	handler := &evalsHandler{getFailures: 2, summaryFailures: 2}
	out, err := executeEvals(t, newEvalsServer(t, handler).URL, "run", "support-cases", "--model", "gpt-5", "--wait", "--timeout", "1s")
	if err != nil || !strings.Contains(out, "finished with status completed") {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

func TestEvalRunWaitTimesOutAndPrintsRunID(t *testing.T) {
	original := waitPollInterval
	waitPollInterval = time.Millisecond
	t.Cleanup(func() { waitPollInterval = original })
	handler := &evalsHandler{pending: true}
	out, err := executeEvals(t, newEvalsServer(t, handler).URL, "run", "support-cases", "--model", "gpt-5", "--wait", "--timeout", "5ms")
	if err == nil || !strings.Contains(out, "Run ID: eval-created") || !strings.Contains(err.Error(), "eval-created") {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

func TestEvalRunRequiresExactlyOneTarget(t *testing.T) {
	server := newEvalsServer(t, &evalsHandler{})
	if _, err := executeEvals(t, server.URL, "run", "support-cases"); err == nil {
		t.Fatal("run without a target succeeded")
	}
	if _, err := executeEvals(t, server.URL, "run", "support-cases", "--model", "gpt-5", "--agent", "agent-1"); err == nil {
		t.Fatal("run with two targets succeeded")
	}
}

func newEvalsServer(t *testing.T, evalHandler datasetsconnect.EvalServiceHandler) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	datasetPath, datasetConnectHandler := datasetsconnect.NewDatasetServiceHandler(evalDatasetHandler{})
	evalPath, evalConnectHandler := datasetsconnect.NewEvalServiceHandler(evalHandler)
	mux.Handle(datasetPath, datasetConnectHandler)
	mux.Handle(evalPath, evalConnectHandler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func executeEvals(t *testing.T, apiURL string, args ...string) (string, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_OUTPUT", "")
	root := &cobra.Command{Use: "evs", SilenceUsage: true, SilenceErrors: true}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	root.SetArgs(append([]string{"--api-url", apiURL, "--api-key", "test-key", "--tenant-id", "tenant-1", "evals"}, args...))
	var stdout bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stdout)
	err := root.ExecuteContext(context.Background())
	return stdout.String(), err
}
