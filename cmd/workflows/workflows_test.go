package workflows

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	workflowsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/workflows/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/workflows/v1/workflowsconnect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const workflowSecret = "workflow-secret-token"

type workflowsHandler struct {
	workflowsconnect.UnimplementedWorkflowsServiceHandler
	empty         bool
	created       *workflowsv1.CreateWorkflowRequest
	updated       *workflowsv1.UpdateWorkflowRequest
	deletedID     string
	publishedID   string
	unpublishedID string
	runRequest    *workflowsv1.ExecuteWorkflowRequest
	getRequests   []string
	pendingRun    bool
}

func testWorkflow() *workflowsv1.Workflow {
	config, _ := structpb.NewStruct(map[string]any{"api_token": workflowSecret, "model": "gpt-test"})
	return &workflowsv1.Workflow{
		Id: "wf-1", Name: "support", Description: "Handle support", Enabled: true, Version: 2,
		Nodes: []*workflowsv1.WorkflowNode{{Id: "start", Type: "start", Label: "Start", Config: config}},
		Edges: []*workflowsv1.WorkflowEdge{}, UpdatedAt: timestamppb.Now(),
	}
}

func (h *workflowsHandler) ListWorkflows(_ context.Context, req *connect.Request[workflowsv1.ListWorkflowsRequest]) (*connect.Response[workflowsv1.ListWorkflowsResponse], error) {
	if h.empty || req.Msg.GetOffset() > 0 {
		return connect.NewResponse(&workflowsv1.ListWorkflowsResponse{}), nil
	}
	return connect.NewResponse(&workflowsv1.ListWorkflowsResponse{Workflows: []*workflowsv1.Workflow{testWorkflow()}, Total: 1}), nil
}

func (h *workflowsHandler) GetWorkflow(_ context.Context, req *connect.Request[workflowsv1.GetWorkflowRequest]) (*connect.Response[workflowsv1.GetWorkflowResponse], error) {
	h.getRequests = append(h.getRequests, req.Msg.GetId())
	if req.Msg.GetId() != "wf-1" {
		return nil, connect.NewError(connect.CodeNotFound, nil)
	}
	return connect.NewResponse(&workflowsv1.GetWorkflowResponse{Workflow: testWorkflow()}), nil
}

func (h *workflowsHandler) CreateWorkflow(_ context.Context, req *connect.Request[workflowsv1.CreateWorkflowRequest]) (*connect.Response[workflowsv1.CreateWorkflowResponse], error) {
	h.created = req.Msg
	return connect.NewResponse(&workflowsv1.CreateWorkflowResponse{Workflow: &workflowsv1.Workflow{Id: "wf-new", Name: req.Msg.GetName(), Description: req.Msg.GetDescription(), Nodes: req.Msg.GetNodes(), Edges: req.Msg.GetEdges(), Viewport: req.Msg.GetViewport(), Version: 1}}), nil
}

func (h *workflowsHandler) UpdateWorkflow(_ context.Context, req *connect.Request[workflowsv1.UpdateWorkflowRequest]) (*connect.Response[workflowsv1.UpdateWorkflowResponse], error) {
	h.updated = req.Msg
	return connect.NewResponse(&workflowsv1.UpdateWorkflowResponse{Workflow: &workflowsv1.Workflow{Id: req.Msg.GetId(), Name: req.Msg.GetName(), Description: req.Msg.GetDescription(), Nodes: req.Msg.GetNodes(), Edges: req.Msg.GetEdges(), Viewport: req.Msg.GetViewport(), Version: 3}}), nil
}

func (h *workflowsHandler) DeleteWorkflow(_ context.Context, req *connect.Request[workflowsv1.DeleteWorkflowRequest]) (*connect.Response[workflowsv1.DeleteWorkflowResponse], error) {
	h.deletedID = req.Msg.GetId()
	return connect.NewResponse(&workflowsv1.DeleteWorkflowResponse{Success: true, Message: "deleted"}), nil
}

func (h *workflowsHandler) PublishWorkflow(_ context.Context, req *connect.Request[workflowsv1.PublishWorkflowRequest]) (*connect.Response[workflowsv1.PublishWorkflowResponse], error) {
	h.publishedID = req.Msg.GetId()
	workflow := testWorkflow()
	workflow.Enabled = true
	return connect.NewResponse(&workflowsv1.PublishWorkflowResponse{Workflow: workflow, PublishedVersion: workflow.GetVersion()}), nil
}

func (h *workflowsHandler) UnpublishWorkflow(_ context.Context, req *connect.Request[workflowsv1.UnpublishWorkflowRequest]) (*connect.Response[workflowsv1.UnpublishWorkflowResponse], error) {
	h.unpublishedID = req.Msg.GetId()
	workflow := testWorkflow()
	workflow.Enabled = false
	return connect.NewResponse(&workflowsv1.UnpublishWorkflowResponse{Workflow: workflow}), nil
}

func (h *workflowsHandler) ExecuteWorkflow(_ context.Context, req *connect.Request[workflowsv1.ExecuteWorkflowRequest], stream *connect.ServerStream[workflowsv1.ExecuteWorkflowEvent]) error {
	h.runRequest = req.Msg
	return stream.Send(&workflowsv1.ExecuteWorkflowEvent{Type: "done", ChunkContent: "answer", Data: map[string]string{"execution_id": "exec-1"}})
}

func (h *workflowsHandler) GetWorkflowExecution(context.Context, *connect.Request[workflowsv1.GetWorkflowExecutionRequest]) (*connect.Response[workflowsv1.GetWorkflowExecutionResponse], error) {
	status := "completed"
	if h.pendingRun {
		status = "running"
	}
	return connect.NewResponse(&workflowsv1.GetWorkflowExecutionResponse{Execution: &workflowsv1.WorkflowExecution{Id: "exec-1", WorkflowId: "wf-1", Status: status, OutputContent: "persisted answer"}}), nil
}

func (h *workflowsHandler) GetWorkflowVersionHistory(context.Context, *connect.Request[workflowsv1.GetWorkflowVersionHistoryRequest]) (*connect.Response[workflowsv1.GetWorkflowVersionHistoryResponse], error) {
	return connect.NewResponse(&workflowsv1.GetWorkflowVersionHistoryResponse{Versions: []*workflowsv1.WorkflowVersionEntry{{Version: 2, EventType: "workflow.updated", Changes: []string{"2 nodes"}, Timestamp: timestamppb.Now()}}}), nil
}

func TestListAndGetSupportJSONEmptyAndNameOrID(t *testing.T) {
	handler := &workflowsHandler{}
	server := newWorkflowsServer(t, handler)
	table, _, err := executeWorkflows(t, server.URL, nil, "list")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ID", "NAME", "VERSION", "support"} {
		if !strings.Contains(table, want) {
			t.Fatalf("list table missing %q:\n%s", want, table)
		}
	}
	jsonOut, _, err := executeWorkflows(t, server.URL, nil, "-o", "json", "get", "support")
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &decoded); err != nil {
		t.Fatalf("decode get JSON: %v\n%s", err, jsonOut)
	}
	if decoded["name"] != "support" || strings.Contains(jsonOut, workflowSecret) || !strings.Contains(jsonOut, "[REDACTED]") {
		t.Fatalf("get JSON = %s", jsonOut)
	}
	if _, _, err := executeWorkflows(t, server.URL, nil, "get", "wf-1"); err != nil {
		t.Fatal(err)
	}
	if len(handler.getRequests) != 2 {
		t.Fatalf("get requests = %#v", handler.getRequests)
	}

	handler.empty = true
	empty, _, err := executeWorkflows(t, server.URL, nil, "list")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(empty, "evs workflows push") {
		t.Fatalf("empty state = %q", empty)
	}
}

func TestPushCreatesFromYAMLAndUpdatesByName(t *testing.T) {
	handler := &workflowsHandler{empty: true}
	server := newWorkflowsServer(t, handler)
	definition := "description: Support flow\nnodes:\n  - id: start\n    type: start\n    label: Start\n    position:\n      x: 0\n      y: 0\nedges: []\n"
	out, _, err := executeWorkflows(t, server.URL, strings.NewReader(definition), "push", "new-flow", "-f", "-")
	if err != nil {
		t.Fatal(err)
	}
	if handler.created == nil || handler.created.GetName() != "new-flow" || handler.created.GetDescription() != "Support flow" || len(handler.created.GetNodes()) != 1 {
		t.Fatalf("create request = %#v", handler.created)
	}
	if !strings.Contains(out, "Created workflow") {
		t.Fatalf("push output = %q", out)
	}

	handler.empty = false
	if _, _, err := executeWorkflows(t, server.URL, strings.NewReader(definition), "push", "support", "-f", "-"); err != nil {
		t.Fatal(err)
	}
	if handler.updated == nil || handler.updated.GetId() != "wf-1" || len(handler.updated.GetNodes()) != 1 {
		t.Fatalf("update request = %#v", handler.updated)
	}
}

func TestRunWaitPrintsExecutionIDAndStatus(t *testing.T) {
	handler := &workflowsHandler{}
	server := newWorkflowsServer(t, handler)
	out, _, err := executeWorkflows(t, server.URL, nil, "-o", "json", "run", "support", "-d", `{"messages":[{"role":"user","content":"hello"}],"metadata":{"source":"cli"}}`, "--wait")
	if err != nil {
		t.Fatal(err)
	}
	if handler.runRequest == nil || handler.runRequest.GetWorkflowId() != "wf-1" || handler.runRequest.GetMessages()[0].GetContent() != "hello" {
		t.Fatalf("run request = %#v", handler.runRequest)
	}
	if !strings.Contains(out, "exec-1") || !strings.Contains(out, "completed") || !strings.Contains(out, "persisted answer") {
		t.Fatalf("run output = %s", out)
	}
}

func TestWaitForExecutionDistinguishesInterruptFromTimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := waitForExecution(ctx, nil, "exec-1", time.Minute)
	if !errors.Is(err, errWorkflowInterrupted) || !strings.Contains(err.Error(), "exec-1 is still running") {
		t.Fatalf("interrupt err=%v", err)
	}
}

func TestRunWaitInterruptReportsRunAndExit130(t *testing.T) {
	originalExit := workflowExit
	exitCode := 0
	workflowExit = func(code int) { exitCode = code }
	t.Cleanup(func() { workflowExit = originalExit })
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	handler := &workflowsHandler{pendingRun: true}
	_, stderr, err := executeWorkflowsContext(t, ctx, newWorkflowsServer(t, handler).URL, nil, "run", "support", "--wait")
	if err == nil || exitCode != 130 || !strings.Contains(stderr, "interrupted; run exec-1 is still running") {
		t.Fatalf("exit=%d stderr=%q err=%v", exitCode, stderr, err)
	}
}

func TestDeleteRequiresConfirmationAndHonorsYes(t *testing.T) {
	handler := &workflowsHandler{}
	server := newWorkflowsServer(t, handler)
	withClosedStdin(t, func() {
		_, _, err := executeWorkflows(t, server.URL, nil, "delete", "support")
		if err == nil || !strings.Contains(err.Error(), "cancelled") {
			t.Fatalf("delete without confirmation error = %v", err)
		}
	})
	if handler.deletedID != "" {
		t.Fatalf("delete ran without confirmation for %q", handler.deletedID)
	}
	out, _, err := executeWorkflows(t, server.URL, nil, "--yes", "delete", "wf-1")
	if err != nil {
		t.Fatal(err)
	}
	if handler.deletedID != "wf-1" || !strings.Contains(out, "Deleted workflow") {
		t.Fatalf("deleted ID = %q, output = %q", handler.deletedID, out)
	}
}

func TestPublishResolvesNameAndPrintsState(t *testing.T) {
	handler := &workflowsHandler{}
	server := newWorkflowsServer(t, handler)
	out, _, err := executeWorkflows(t, server.URL, nil, "publish", "support")
	if err != nil {
		t.Fatal(err)
	}
	if handler.publishedID != "wf-1" {
		t.Fatalf("published ID = %q", handler.publishedID)
	}
	for _, want := range []string{"support", "wf-1", "true"} {
		if !strings.Contains(out, want) {
			t.Fatalf("publish output missing %q: %s", want, out)
		}
	}

	jsonOut, _, err := executeWorkflows(t, server.URL, nil, "-o", "json", "publish", "wf-1")
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &decoded); err != nil {
		t.Fatalf("decode publish JSON: %v\n%s", err, jsonOut)
	}
	if decoded["name"] != "support" || decoded["id"] != "wf-1" || decoded["published"] != true {
		t.Fatalf("publish JSON = %#v", decoded)
	}
}

func TestUnpublishRequiresConfirmationAndHonorsYes(t *testing.T) {
	handler := &workflowsHandler{}
	server := newWorkflowsServer(t, handler)
	withClosedStdin(t, func() {
		_, _, err := executeWorkflows(t, server.URL, nil, "unpublish", "support")
		if err == nil || !strings.Contains(err.Error(), "cancelled") {
			t.Fatalf("unpublish without confirmation error = %v", err)
		}
	})
	if handler.unpublishedID != "" {
		t.Fatalf("unpublish ran without confirmation for %q", handler.unpublishedID)
	}
	jsonOut, _, err := executeWorkflows(t, server.URL, nil, "--yes", "-o", "json", "unpublish", "support")
	if err != nil {
		t.Fatal(err)
	}
	if handler.unpublishedID != "wf-1" {
		t.Fatalf("unpublished ID = %q", handler.unpublishedID)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &decoded); err != nil {
		t.Fatalf("decode unpublish JSON: %v\n%s", err, jsonOut)
	}
	if decoded["name"] != "support" || decoded["id"] != "wf-1" || decoded["published"] != false {
		t.Fatalf("unpublish JSON = %#v", decoded)
	}
}

func TestVersionsListsHistory(t *testing.T) {
	out, _, err := executeWorkflows(t, newWorkflowsServer(t, &workflowsHandler{}).URL, nil, "versions", "support")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "workflow.updated") || !strings.Contains(out, "2 nodes") {
		t.Fatalf("versions output = %q", out)
	}
}

func newWorkflowsServer(t *testing.T, handler workflowsconnect.WorkflowsServiceHandler) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	path, connectHandler := workflowsconnect.NewWorkflowsServiceHandler(handler)
	mux.Handle(path, connectHandler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func executeWorkflows(t *testing.T, apiURL string, input *strings.Reader, args ...string) (string, string, error) {
	return executeWorkflowsContext(t, context.Background(), apiURL, input, args...)
}

func executeWorkflowsContext(t *testing.T, ctx context.Context, apiURL string, input *strings.Reader, args ...string) (string, string, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_OUTPUT", "")
	root := &cobra.Command{Use: "evs", SilenceUsage: true, SilenceErrors: true}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	root.SetArgs(append([]string{"--api-url", apiURL, "--api-key", "test-key", "workflows"}, args...))
	if input != nil {
		root.SetIn(input)
	}
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	err := root.ExecuteContext(ctx)
	return stdout.String(), stderr.String(), err
}

func withClosedStdin(t *testing.T, run func()) {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := write.Close(); err != nil {
		t.Fatal(err)
	}
	original := os.Stdin
	os.Stdin = read
	t.Cleanup(func() {
		os.Stdin = original
		_ = read.Close()
	})
	run()
	os.Stdin = original
}
