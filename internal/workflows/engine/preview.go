package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/workflows/contract"
)

// TestOptions is per invocation and never deserialized from the graph.
type TestOptions struct {
	Variables          map[string]any
	PinnedOutputs      map[string]map[string]any
	StopAfter          string
	ToolInputs         map[string]any
	AllowExternalCalls bool
}

var errUnpinned = errors.New("pin a sample output or enable live calls to run this integration")

// Reject unknown steps by default. State reads are scoped to the workflow,
// writes are staged locally and the test handler always discards them.
func isolatedStep(node *GraphNode) bool {
	switch node.Type {
	case "start", "ifElse", "switch", "setFields", "items", "merge", "state", "response", "stop", "wait", "subWorkflow":
		return true
	case "auth":
		return node.GetConfigString("mode") != "webhook"
	}
	return false
}

// A direct tool test takes the same upstream path as the owning agent and
// executes just the selected tool in its place. The stored graph is untouched.
type testTarget struct {
	allowed     map[string]bool
	owner, tool *GraphNode
}

type toolTester interface {
	TestTool(context.Context, *GraphNode, *GraphNode, *ExecutionContext) NodeResult
}

func (t *testTarget) runTool(ctx context.Context, agent NodeExecutor, ec *ExecutionContext) NodeResult {
	if _, pinned := ec.Test.PinnedOutputs[t.tool.ID]; !pinned && !ec.Test.AllowExternalCalls {
		return NodeResult{Error: errUnpinned}
	}
	tester, ok := agent.(toolTester)
	if !ok {
		return NodeResult{Error: fmt.Errorf("agent tool testing is unavailable")}
	}
	return tester.TestTool(ctx, t.owner, t.tool, ec)
}

func (o *TestOptions) prepare(g *Graph) (*testTarget, error) {
	if o == nil {
		return nil, nil
	}
	for id, data := range o.PinnedOutputs {
		node := g.Nodes[id]
		if node == nil || !contract.Pinnable(node.Type) || data == nil {
			return nil, fmt.Errorf("node %q does not accept pinned output", id)
		}
		if raw, err := json.Marshal(data); err != nil || len(raw) > 256<<10 {
			return nil, fmt.Errorf("pinned output for %q must be a JSON object up to 256 KiB", id)
		}
	}
	if o.StopAfter == "" && o.ToolInputs == nil {
		return nil, nil
	}
	dest := g.Nodes[o.StopAfter]
	if dest == nil || contract.IsAgentResource(dest.Type) && dest.Type != "agentTool" {
		return nil, fmt.Errorf("unknown test target %q", o.StopAfter)
	}
	target := &testTarget{allowed: map[string]bool{dest.ID: true}}
	if dest.Type == "agentTool" {
		if o.ToolInputs == nil {
			return nil, fmt.Errorf("provide a tool input object for %q", dest.Label)
		}
		if data, err := json.Marshal(o.ToolInputs); err != nil || len(data) > 256<<10 {
			return nil, fmt.Errorf("tool inputs must fit within 256 KiB")
		}
		for _, node := range g.Nodes {
			for _, tool := range node.Agent.Tools {
				if tool == dest {
					target.owner, target.tool = node, tool
				}
			}
		}
		if target.owner == nil {
			return nil, fmt.Errorf("choose a connected agent tool")
		}
		dest = target.owner
	} else if o.ToolInputs != nil {
		return nil, fmt.Errorf("tool inputs require a connected agent tool target")
	}
	// Do not execute a sibling branch just because a conditional didn't
	// select the path to the requested step.
	ancestors := target.allowed
	ancestors[dest.ID] = true
	todo := []*GraphNode{dest}
	for len(todo) != 0 {
		n := todo[0]
		todo = todo[1:]
		for _, edge := range n.InEdges {
			from := g.Nodes[edge.Source]
			if from != nil && !ancestors[from.ID] {
				ancestors[from.ID] = true
				todo = append(todo, from)
			}
		}
	}
	if !ancestors[g.StartID] {
		return nil, fmt.Errorf("test target %q is not connected to Start", dest.ID)
	}
	return target, nil
}

func (ec *ExecutionContext) substitute(n *GraphNode) (NodeResult, bool) {
	if ec.Test == nil {
		return NodeResult{}, false
	}
	data, ok := ec.Test.PinnedOutputs[n.ID]
	if !ok {
		if !ec.Test.AllowExternalCalls && !isolatedStep(n) {
			return NodeResult{Error: errUnpinned}, true
		}
		return NodeResult{}, false
	}
	ec.SetNodeData("pinned", "true")
	// Mirror the context side effects consumed by legacy downstream nodes.
	switch n.Type {
	case "agent", "provider":
		content, ok := data["content"].(string)
		if !ok {
			return NodeResult{Error: fmt.Errorf("pinned %s requires string content", n.Type)}, true
		}
		if n.Type == "agent" && n.Agent.Output != nil {
			parser, err := n.AgentOutputParser()
			if err != nil {
				return NodeResult{Error: err}, true
			}
			parsed, err := parser.Parse(content)
			if err != nil {
				return NodeResult{Error: err}, true
			}
			data = maps.Clone(data)
			data["structured"] = parsed
			ec.SetVariable("agent_structured", parsed)
			ec.SetNodeData("output_node", n.Agent.Output.ID)
		}
		msg := gw.Message{Role: gw.RoleAssistant, Content: []gw.ContentPart{{Type: "text", Text: &content}}}
		ec.Response = &gw.ChatCompletionResponse{Model: "pinned", Choices: []gw.Choice{{Message: msg, FinishReason: "stop"}}}
		ec.Messages = append(ec.Messages, msg)
		if n.Type == "agent" {
			ec.SetVariable("agent_output", content)
		}
	case "httpRequest", "webhook":
		key := n.GetConfigString("responseVariable")
		if key == "" {
			key = "response"
		}
		status := key + "_status"
		if n.Type == "webhook" {
			key, status = "webhook_response", "webhook_status"
		}
		if v, ok := data["body"]; ok {
			ec.SetVariable(key, Text(v))
		}
		if v, ok := data["status_code"]; ok {
			ec.SetVariable(status, Text(v))
		}
	case "function":
		if v, ok := data["result"]; ok {
			ec.SetVariable("function_result", v)
			ec.SetVariable("function_result_text", Text(v))
		}
		ec.SetVariable("function_name", n.GetConfigString("functionName"))
	case "memory":
		key := n.GetConfigString("outputVariable")
		if key == "" {
			key = "memory_results"
		}
		if v, ok := data["results"]; ok {
			ec.SetVariable(key, v)
		}
		if v, ok := data["results_text"]; ok {
			ec.SetVariable(key+"_text", v)
		}
	case "stt":
		if v, ok := data["text"]; ok {
			ec.SetVariable("stt_text", v)
		}
	case "tts", "voiceClone":
		prefix := "tts"
		if n.Type == "voiceClone" {
			prefix = "voice_clone"
		}
		if v, ok := data["audio"]; ok {
			ec.SetVariable(prefix+"_audio", v)
		}
		if v, ok := data["format"]; ok {
			ec.SetVariable(prefix+"_format", v)
		}
	}
	return NodeResult{NextHandle: "out", Output: data}, true
}

// Test outputs are only attached to the interactive stream. Never add them
// to telemetry, production event records or the saved workflow.
func testOutput(data map[string]string, output map[string]any, nodeType string) map[string]string {
	if data == nil {
		data = make(map[string]string)
	}
	if nodeType == "auth" {
		return data
	}
	b, err := json.Marshal(output)
	if err != nil || len(b) > 256<<10 {
		data["output_omitted"] = "Output exceeds the 256 KiB inspection limit"
	} else {
		data["output_json"] = string(b)
	}
	return data
}
