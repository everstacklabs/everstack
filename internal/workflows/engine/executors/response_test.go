package executors

import (
	"context"
	"testing"

	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

func TestResponseReturnsTheLastFunctionResultWithoutAModel(t *testing.T) {
	ec := engine.NewExecutionContext()
	ec.SetVariable("function_name", "upper")
	ec.SetVariable("function_result_text", `{"shout":"HELLO"}`)

	result := (&ResponseExecutor{}).Execute(context.Background(), &engine.GraphNode{ID: "out", Type: "response"}, ec)
	if result.Error != nil {
		t.Fatalf("response after a function step failed: %v", result.Error)
	}
	if got := result.Output["content"]; got != `{"shout":"HELLO"}` {
		t.Fatalf("content = %v, want the function result", got)
	}
	if ec.Response == nil || ec.Response.Model != "function/upper" {
		t.Fatalf("workflow response = %+v, want one attributed to the function", ec.Response)
	}
}

func TestResponseStillFailsWhenNothingProducedAnAnswer(t *testing.T) {
	result := (&ResponseExecutor{}).Execute(context.Background(), &engine.GraphNode{ID: "out", Type: "response"}, engine.NewExecutionContext())
	if result.Error == nil {
		t.Fatal("response with no model or function result succeeded")
	}
}

func TestResponseSummarizesAutomationStepsWithoutAModel(t *testing.T) {
	ec := engine.NewExecutionContext()
	ec.Ledger.Record(&engine.NodeOutput{NodeID: "start", NodeType: "start", Status: "success", Handle: "out"})
	ec.Ledger.Record(&engine.NodeOutput{NodeID: "fetch", NodeType: "httpRequest", NodeLabel: "Fetch", Status: "success", Handle: "out",
		Data: map[string]interface{}{"body": "<html>secret page body</html>"}})
	ec.Ledger.Record(&engine.NodeOutput{NodeID: "diff", NodeType: "state", NodeLabel: "Diff", Status: "success", Handle: "unchanged"})

	result := (&ResponseExecutor{}).Execute(context.Background(), &engine.GraphNode{ID: "out", Type: "response"}, ec)
	if result.Error != nil {
		t.Fatalf("response after automation steps failed: %v", result.Error)
	}
	want := "Workflow completed: Fetch, Diff (unchanged)"
	if got := result.Output["content"]; got != want {
		t.Fatalf("content = %v, want %q (no step payloads)", got, want)
	}
}

func TestResponseStillFailsWhenOnlyStartRan(t *testing.T) {
	ec := engine.NewExecutionContext()
	ec.Ledger.Record(&engine.NodeOutput{NodeID: "start", NodeType: "start", Status: "success", Handle: "out"})
	ec.Ledger.Record(&engine.NodeOutput{NodeID: "fetch", NodeType: "httpRequest", Status: "error"})
	result := (&ResponseExecutor{}).Execute(context.Background(), &engine.GraphNode{ID: "out", Type: "response"}, ec)
	if result.Error == nil {
		t.Fatal("start -> response with no successful work step succeeded")
	}
}

// A monitor whose fetch got an error page must not report success: that
// would commit the error page as the baseline.
func TestResponseFailsAutomationRunWhenFetchReturnedAnErrorStatus(t *testing.T) {
	ec := engine.NewExecutionContext()
	ec.Ledger.Record(&engine.NodeOutput{NodeID: "fetch", NodeType: "httpRequest", NodeLabel: "Fetch", Status: "success", Handle: "out",
		Data: map[string]interface{}{"status_code": 503}})
	ec.Ledger.Record(&engine.NodeOutput{NodeID: "diff", NodeType: "state", NodeLabel: "Diff", Status: "success", Handle: "changed"})
	result := (&ResponseExecutor{}).Execute(context.Background(), &engine.GraphNode{ID: "out", Type: "response"}, ec)
	if result.Error == nil {
		t.Fatal("automation run with a 503 fetch reported success")
	}
}
