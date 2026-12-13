package executors

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/workflows/contract"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

func condition(ec *engine.ExecutionContext, config map[string]any) (bool, error) {
	source, _ := config["source"].(string)
	op, _ := config["operator"].(string)
	source = strings.TrimSpace(source)
	if strings.HasPrefix(source, "{{") && strings.HasSuffix(source, "}}") {
		source = strings.TrimSpace(source[2 : len(source)-2])
	}
	if !strings.HasPrefix(source, "$") || op == "" {
		return false, fmt.Errorf("a condition requires a data reference and an operator")
	}
	left, found := ec.Lookup(source, nil)
	var right any
	if op != "exists" && op != "missing" {
		var err error
		right, err = ec.MapValue(config["value"], nil)
		if err != nil {
			return false, err
		}
	}
	return compare(left, found, op, right)
}

// Switch routes to the first matching named output, otherwise fallback.
// IDs are independent of labels and ordering, so editing a label is safe.
type SwitchExecutor struct{}

func (*SwitchExecutor) NodeType() string { return "switch" }
func (*SwitchExecutor) Execute(_ context.Context, n *engine.GraphNode, ec *engine.ExecutionContext) engine.NodeResult {
	handles, err := contract.OutputHandles("switch", n.Config)
	if err != nil {
		return engine.NodeResult{Error: err}
	}
	handle := "fallback"
	for i, item := range n.Config["cases"].([]any) {
		rule := item.(map[string]any) // Validated by OutputHandles.
		match, err := condition(ec, rule)
		if err != nil {
			return fail("case %d: %w", i+1, err)
		}
		if match {
			handle = handles[i]
			break
		}
	}
	ec.SetNodeData("route", handle)
	return engine.NodeResult{NextHandle: handle, Output: map[string]any{"route": handle}}
}

type WaitExecutor struct{}

func (*WaitExecutor) NodeType() string { return "wait" }
func (*WaitExecutor) Execute(ctx context.Context, n *engine.GraphNode, ec *engine.ExecutionContext) engine.NodeResult {
	seconds := n.GetConfigFloat("seconds")
	if seconds < 0.01 || seconds > 60 {
		return fail("delay must be between 0.01 and 60 seconds")
	}
	simulated := ec.Test != nil && !ec.Test.AllowExternalCalls
	if !simulated {
		timer := time.NewTimer(time.Duration(seconds * float64(time.Second)))
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return engine.NodeResult{Error: ctx.Err()}
		case <-timer.C:
		}
	}
	ec.SetNodeData("seconds", fmt.Sprint(seconds))
	return engine.NodeResult{NextHandle: "out", Output: map[string]any{"seconds": seconds, "simulated": simulated}}
}

type StopExecutor struct{}

func (*StopExecutor) NodeType() string { return "stop" }
func (*StopExecutor) Execute(_ context.Context, n *engine.GraphNode, ec *engine.ExecutionContext) engine.NodeResult {
	message := strings.TrimSpace(n.GetConfigString("message"))
	if message == "" {
		message = "Stopped by workflow"
	}
	return fail("%s", message)
}
