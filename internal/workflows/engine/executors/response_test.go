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
