package workflows

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/workflows/v1"
)

type studioHandler struct {
	workflowsHandler
	requests []*pb.TestWorkflowRequest
}

func (h *studioHandler) GetWorkflow(_ context.Context, req *connect.Request[pb.GetWorkflowRequest]) (*connect.Response[pb.GetWorkflowResponse], error) {
	item := testWorkflow()
	item.Nodes = append(item.Nodes,
		&pb.WorkflowNode{Id: "agent", Type: "agent"}, &pb.WorkflowNode{Id: "tool", Type: "agentTool"},
		&pb.WorkflowNode{Id: "spare", Type: "agentTool"}, &pb.WorkflowNode{Id: "backup", Type: "agentModel"},
		&pb.WorkflowNode{Id: "rules", Type: "agentSkill"}, &pb.WorkflowNode{Id: "reply", Type: "response"},
	)
	for _, pair := range [][2]string{{"tool", "ai:tool"}, {"spare", "ai:tool"}, {"backup", "ai:fallback"}, {"rules", "ai:skill"}} {
		item.Edges = append(item.Edges, &pb.WorkflowEdge{Source: "agent", Target: pair[0], SourceHandle: pair[1], TargetHandle: "binding"})
	}
	return connect.NewResponse(&pb.GetWorkflowResponse{Workflow: item}), nil
}
func (h *studioHandler) TestWorkflow(_ context.Context, req *connect.Request[pb.TestWorkflowRequest], stream *connect.ServerStream[pb.ExecuteWorkflowEvent]) error {
	h.requests = append(h.requests, req.Msg)
	input := req.Msg.Messages[0].Content
	if req.Msg.StopAfterNodeId == "tool" {
		raw := `{"hits":[{"id":"ticket-4"}]}`
		if err := stream.Send(&pb.ExecuteWorkflowEvent{Type: "node.completed", NodeId: "tool", NodeType: "agentTool", Data: map[string]string{"pinned": "true", "tool_success": "true", "output_json": raw}}); err != nil {
			return err
		}
		return stream.Send(&pb.ExecuteWorkflowEvent{Type: "done", Data: map[string]string{"response_content": raw}})
	}
	switch input {
	case "broken":
		if err := stream.Send(&pb.ExecuteWorkflowEvent{Type: "node.error", NodeId: "agent", Error: "expected failure"}); err != nil {
			return err
		}
		return connect.NewError(connect.CodeInternal, errors.New("workflow failed"))
	case "closed":
		return nil
	}
	for _, evt := range []*pb.ExecuteWorkflowEvent{
		{Type: "agent.fallback.succeeded", Data: map[string]string{"connector_id": "backup"}},
		{Type: "agent.tool_call.end", Data: map[string]string{"connector_id": "rules", "tool_success": "true"}},
		{Type: "agent.tool_call.end", Data: map[string]string{"connector_id": "tool", "tool_success": "true", "pinned": "true", "tool_result": workflowSecret}},
		{Type: "node.completed", NodeId: "agent", Data: map[string]string{"handle": "out", "output_json": `{"structured":{"result":[false,null]}}`}},
		{Type: "done", Data: map[string]string{"response_content": input, "total_duration_ms": "25", "state_writes_discarded": "1"}},
	} {
		if err := stream.Send(evt); err != nil {
			return err
		}
	}
	return nil
}
func (h *studioHandler) ListWorkflowActions(_ context.Context, _ *connect.Request[pb.ListWorkflowActionsRequest]) (*connect.Response[pb.ListWorkflowActionsResponse], error) {
	return connect.NewResponse(&pb.ListWorkflowActionsResponse{Actions: []*pb.WorkflowAction{
		{Id: "/everstack.memory.v1.MemoryService/QueryCollection", Category: "Memory", Method: "QueryCollection", Permission: "memory.read", Inputs: []*pb.WorkflowActionField{{Name: "query", Type: "string"}}},
		{Id: "/everstack.issues.v1.IssuesService/ListIssues", Category: "Issues", Method: "ListIssues"},
	}}), nil
}

const studioSuite = `{"version":1,"pins":{"tool":{"records":[1,true]}},"cases":[
  {"name":"Structured","input":"{\"b\":false,\"a\":0}","through":"agent","variables":{"amount":0,"enabled":false},"assertions":[
    {"kind":"field","nodeId":"agent","path":"structured.result[0]","expected":"false"},
    {"kind":"present","nodeId":"agent","path":"structured.result[1]","expected":""},
    {"kind":"branch","nodeId":"agent","path":"","expected":"out"},
    {"kind":"skipped","nodeId":"reply","path":"","expected":""},
    {"kind":"ran","nodeId":"agent","path":"","expected":""},
    {"kind":"duration","nodeId":"","path":"","expected":"26"},
    {"kind":"tool","nodeId":"tool","path":"","expected":""},
    {"kind":"noTool","nodeId":"spare","path":"","expected":""},
    {"kind":"skill","nodeId":"rules","path":"","expected":""},
    {"kind":"fallback","nodeId":"backup","path":"","expected":""},
    {"kind":"json","nodeId":"","path":"","expected":"{\"a\":0,\"b\":false}"}
  ]},
  {"name":"Failure","input":"broken","through":"","assertions":[{"kind":"error","nodeId":"","path":"","expected":"expected failure"}]},
  {"name":"Text","input":"done","through":"","assertions":[{"kind":"contains","nodeId":"","path":"","expected":"don"}]}
]}`

func TestCommandStudioSuitesAndPins(t *testing.T) {
	h := &studioHandler{}
	server := newWorkflowsServer(t, h)
	out, stderr, err := executeWorkflows(t, server.URL, strings.NewReader(studioSuite), "test", "support", "--suite", "-", "-o", "json")
	if err != nil {
		t.Fatalf("%s, %v %s", out, err, stderr)
	}
	var report suiteReport
	if json.Unmarshal([]byte(out), &report) != nil || report.Passed != 3 || len(report.Results) != 3 || !report.Results[0].Checks[6].Pinned || report.Results[0].Discarded != 1 || report.Live {
		t.Fatalf("report: %s", out)
	}
	if strings.Contains(out+stderr, workflowSecret) || strings.Contains(out, `"response"`) {
		t.Fatal("default output includes private data")
	}
	if len(h.requests) != 3 || h.runRequest != nil {
		t.Fatalf("test calls %d, unexpected production run %t", len(h.requests), h.runRequest != nil)
	}
	got := h.requests[0]
	if got.AllowExternalCalls || got.WorkflowId != "wf-1" || got.StopAfterNodeId != "agent" || len(got.Nodes) != 7 || len(got.Edges) != 4 || len(got.PinnedOutputs) != 1 || got.Variables.AsMap()["enabled"] != false || got.Variables.AsMap()["amount"] != float64(0) {
		t.Fatal("incorrect test request")
	}
	out, _, err = executeWorkflows(t, server.URL, strings.NewReader(studioSuite), "test", "wf-1", "--suite", "-", "--case", "Text", "--live")
	if err != nil || !strings.Contains(out, "1 of 1 passed (live)") || len(h.requests) != 4 || !h.requests[3].AllowExternalCalls {
		t.Fatalf("live selection: %s %v", out, err)
	}
}

func TestCommandStudioSuiteRejectsBeforeFirstCall(t *testing.T) {
	h := &studioHandler{}
	server := newWorkflowsServer(t, h)
	for _, suite := range []string{
		strings.Replace(studioSuite, `"version":1`, `"version":1,"live":true`, 1),
		strings.Replace(studioSuite, `"through":""`, `"through":null`, 1),
		strings.Replace(studioSuite, `"through":""`, `"through":"gone"`, 1),
		strings.Replace(studioSuite, `"nodeId":"spare"`, `"nodeId":"backup"`, 1),
		strings.Replace(studioSuite, `"enabled":false`, `"prototype":false`, 1),
		strings.Replace(studioSuite, `"pins":{"tool"`, `"pins":{"start"`, 1),
		strings.Replace(studioSuite, `"expected":"out"`, `"expected":"stale"`, 1),
		strings.Replace(studioSuite, `"kind":"contains"`, `"kind":"bad"`, 1),
		strings.Repeat(" ", (4<<20)+1),
	} {
		_, _, err := executeWorkflows(t, server.URL, strings.NewReader(suite), "test", "wf-1", "--suite", "-", "--live")
		if err == nil || len(h.requests) != 0 {
			t.Fatalf("invalid suite made %d requests: %v", len(h.requests), err)
		}
	}
}

func TestCommandStudioExitStatusAndHeaderIsolation(t *testing.T) {
	h := &studioHandler{}
	server := newWorkflowsServer(t, h)
	path := filepath.Join(t.TempDir(), "headers.json")
	if err := os.WriteFile(path, []byte(`{"Authorization":"`+workflowSecret+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	out, stderr, err := executeWorkflows(t, server.URL, strings.NewReader(workflowSecret), "test", "support", "-d", "@-", "--headers-file", path, "--expect", "wrong", "--variables", `{"amount":17}`, "--through", "agent", "--show-output")
	var exit *cmdutil.ExitCodeError
	if !errors.As(err, &exit) || exit.Code != 1 || !strings.Contains(out, "FAIL") || strings.Contains(out+stderr, workflowSecret) {
		t.Fatalf("incorrect status or credentials exposed: %v", err)
	}
	if len(h.requests) != 1 || h.requests[0].Metadata["Authorization"] != workflowSecret || h.requests[0].GetVariables().AsMap()["amount"] != float64(17) {
		t.Fatal("missing input metadata")
	}
	bad := strings.Replace(studioSuite, `"expected":"26"`, `"expected":"25"`, 1)
	out, _, err = executeWorkflows(t, server.URL, strings.NewReader(bad), "test", "wf-1", "--suite", "-", "--fail-fast")
	if !errors.As(err, &exit) || exit.Code != 1 || !strings.Contains(out, "#6 duration") || len(h.requests) != 2 {
		t.Fatalf("fail-fast: %s, %v", out, err)
	}
	out, _, err = executeWorkflows(t, server.URL, nil, "test", "wf-1", "--input", "closed")
	if !errors.As(err, &exit) || exit.Code != 1 || !strings.Contains(out, "closed the stream") {
		t.Fatalf("missing result: %s %v", out, err)
	}
}

func TestCommandStudioDoesNotExecuteAgainstOldGateway(t *testing.T) {
	h := &workflowsHandler{}
	server := newWorkflowsServer(t, h)
	_, _, err := executeWorkflows(t, server.URL, nil, "test", "support", "--input", "example")
	if err == nil || h.runRequest != nil {
		t.Fatalf("unexpected fallback: %v", err)
	}
}

func TestCommandListWorkflowActions(t *testing.T) {
	h := &studioHandler{}
	server := newWorkflowsServer(t, h)
	out, _, err := executeWorkflows(t, server.URL, nil, "actions", "MeMoRy", "-o", "json")
	if err != nil || !strings.Contains(out, "memory.read") || !strings.Contains(out, "query") || strings.Contains(out, "ListIssues") {
		t.Fatalf("actions: %s, %v", out, err)
	}
}

func TestCommandTestConnectedTool(t *testing.T) {
	h := &studioHandler{}
	server := newWorkflowsServer(t, h)
	run := func(data string, args ...string) (string, error) {
		out, _, err := executeWorkflows(t, server.URL, strings.NewReader(data), append([]string{"test", "support"}, args...)...)
		return out, err
	}
	if _, err := run("", "--through", "tool", "--tool-inputs", `{"page":2}`); err != nil {
		t.Fatal(err)
	}
	if len(h.requests) != 1 || h.requests[0].GetToolInputs().AsMap()["page"] != float64(2) || h.requests[0].AllowExternalCalls {
		t.Fatal("wrong direct tool request")
	}
	const suite = `{"version":1,"pins":{"tool":{"hits":[{"id":"ticket-4"}]}},"cases":[{"name":"tool","input":"item","through":"tool","toolInputs":{},"assertions":[{"kind":"field","nodeId":"tool","path":"hits[0].id","expected":"\"ticket-4\""},{"kind":"tool","nodeId":"tool","path":"","expected":""}]}]}`
	if out, err := run(suite, "--suite", "-", "-o", "json"); err != nil || !strings.Contains(out, `"pinned": true`) && !strings.Contains(out, `"pinned":true`) {
		t.Fatalf("direct suite: %v %s", err, out)
	}
	for _, args := range [][]string{{"--tool-inputs", "{}"}, {"--through", "agent", "--tool-inputs", "{}"}, {"--through", "tool"}, {"--through", "tool", "--tool-inputs", "null"}, {"--through", "rules", "--tool-inputs", "{}"}} {
		if _, err := run("", args...); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	if _, err := run(strings.Replace(suite, `"toolInputs":{}`, `"toolInputs":null`, 1), "--suite", "-"); err == nil {
		t.Fatal("accepted null tool inputs")
	}
	if len(h.requests) != 2 {
		t.Fatal("invalid tool request reached gateway")
	}
}
