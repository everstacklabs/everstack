package executors

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

type ChildCall struct {
	TenantID, ParentID, ParentExecutionID, NodeID, WorkflowID string
	Test                                                      *engine.TestOptions
	Inputs                                                    []string
	Concurrency                                               int
}
type ChildResult struct {
	ID      string
	Content string
	Version int32
}
type ChildRunner interface {
	RunChildren(context.Context, ChildCall) ([]ChildResult, error)
}

type SubWorkflowExecutor struct{ Runner ChildRunner }

func (*SubWorkflowExecutor) NodeType() string { return "subWorkflow" }
func (e *SubWorkflowExecutor) Execute(ctx context.Context, n *engine.GraphNode, ec *engine.ExecutionContext) engine.NodeResult {
	workflowID := strings.TrimSpace(n.GetConfigString("workflowId"))
	if e.Runner == nil || workflowID == "" {
		return fail("choose a published workflow")
	}
	call := ChildCall{TenantID: ec.TenantID, ParentID: ec.WorkflowID, ParentExecutionID: ec.ExecutionID, NodeID: n.ID, WorkflowID: workflowID, Test: ec.Test, Concurrency: 1}
	input := n.GetConfigString("input")
	batch := n.GetConfigBool("forEach")
	if batch {
		call.Concurrency = max(1, n.GetConfigInt("concurrency"))
		if call.Concurrency > 4 {
			return fail("choose 1 to 4 parallel runs")
		}
		items, err := sourceItems(n.GetConfigString("source"), ec)
		if err != nil {
			return engine.NodeResult{Error: err}
		}
		if len(items) > 25 {
			return fail("a workflow can run at most 25 children, limit items first")
		}
		if input == "" {
			input = "{{$item}}"
		}
		size := 0
		for i, item := range items {
			v, err := ec.MapValue(input, &engine.ItemScope{Index: i, Value: item})
			if err != nil {
				return fail("child input %d: %w", i, err)
			}
			value := engine.Text(v)
			size += len(value)
			if size > maxDataBytes {
				return fail("combined child input exceeds 1 MiB")
			}
			call.Inputs = append(call.Inputs, value)
		}
	} else {
		if input == "" {
			input = "{{$input}}"
		}
		v, err := ec.MapValue(input, nil)
		if err != nil {
			return engine.NodeResult{Error: err}
		}
		text := engine.Text(v)
		if len(text) > maxDataBytes {
			return fail("child input exceeds 1 MiB")
		}
		call.Inputs = []string{text}
	}
	ec.SetNodeData("workflow_id", workflowID)
	ec.SetNodeData("count", fmt.Sprint(len(call.Inputs)))
	children, err := e.Runner.RunChildren(ctx, call)
	if err != nil {
		return fail("sub-workflow: %w", err)
	}
	ids := make([]any, len(children))
	items := make([]any, len(children))
	out := map[string]any{"items": items, "count": len(items), "executionIds": ids, "workflowId": workflowID}
	for i, child := range children {
		ids[i] = child.ID
		if json.Unmarshal([]byte(child.Content), &items[i]) != nil {
			items[i] = child.Content
		}
		out["version"] = child.Version
		if !batch {
			out["content"] = child.Content
			out["result"] = items[i]
		}
	}
	display := make([]string, len(children))
	for i, child := range children {
		display[i] = child.ID
	}
	ec.SetNodeData("execution_ids", strings.Join(display, ","))
	return dataResult(out)
}
