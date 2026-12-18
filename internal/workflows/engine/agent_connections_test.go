package engine

import (
	"fmt"
	"strings"
	"testing"
)

func TestAgentBindingsDoNotChangeControlFlow(t *testing.T) {
	const nodes = `[
        {"id":"s","type":"start"},{"id":"a","type":"agent"},{"id":"b","type":"agent"},{"id":"r","type":"response"},
        {"id":"m","type":"agentModel"},{"id":"f","type":"agentModel"},{"id":"t","type":"agentTool"},{"id":"p","type":"agentOutput"}
    ]`
	const path = `[{"source":"s","target":"a"},{"source":"a","target":"b"},{"source":"b","target":"r"}`
	edge := func(a, handle, target string) string {
		return fmt.Sprintf(`,{"source":%q,"sourceHandle":%q,"target":%q,"targetHandle":"binding"}`, a, handle, target)
	}
	primary := edge("a", "ai:model", "m")
	fallback := `,{"source":"a","source_handle":"ai:fallback","target":"f","target_handle":"binding"}`
	graph, err := BuildGraph([]byte(nodes), []byte(path+primary+fallback+edge("a", "ai:tool", "t")+"]"))
	if err != nil {
		t.Fatal(err)
	}
	a := graph.Nodes["a"]
	if len(a.OutEdges) != 1 || graph.ResolveNextNode("a", "out").ID != "b" || graph.ResolveNextNode("a", "ai:model") != nil ||
		a.Agent.Model != graph.Nodes["m"] || a.Agent.Fallback != graph.Nodes["f"] || len(a.Agent.Tools) != 1 || len(graph.Nodes["m"].InEdges) != 0 {
		t.Fatalf("unexpected execution graph: %+v", a)
	}
	for name, extra := range map[string]string{
		"multiple owners":           primary + edge("b", "ai:model", "m"),
		"second model":              primary + edge("a", "ai:model", "f"),
		"tool as model":             edge("a", "ai:model", "t"),
		"ordinary step as resource": edge("a", "ai:tool", "b"),
		"bad port":                  edge("a", "ai:tools", "t"),
		"missing target":            edge("a", "ai:tools", "missing"),
		"resource in flow":          `,{"source":"m","target":"b"}`,
		"resource as action":        `,{"source":"a","target":"m"}`,
		"non-agent":                 edge("s", "ai:output", "p"),
		"normal handle":             `,{"source":"a","sourceHandle":"ai:output","target":"p","targetHandle":"in"}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := BuildGraph([]byte(nodes), []byte(path+extra+"]")); err == nil {
				t.Fatalf("accepted invalid edge: %s", extra)
			}
		})
	}
}

func TestAgentSchemaIsLocalBoundedAndRedactsInvalidOutput(t *testing.T) {
	parser := func(schema map[string]any) (*AgentOutputParser, error) {
		node := GraphNode{Agent: AgentConnections{Output: &GraphNode{Config: map[string]any{"schema": schema}}}}
		return node.AgentOutputParser()
	}
	for _, schema := range []map[string]any{
		{"type": "string"},
		{"type": "object", "$ref": "https://example.invalid/external.json"},
		{"type": "object", "$ref": "file:///non-existent"},
		{"type": "array", "items": map[string]any{"type": "invalid"}},
		{"type": "array", "description": strings.Repeat("a", 32<<10)},
	} {
		if _, err := parser(schema); err == nil {
			t.Errorf("invalid schema accepted with keys %d", len(schema))
		}
	}
	p, err := parser(map[string]any{"type": "array", "items": map[string]any{"$ref": "#/$defs/score"}, "$defs": map[string]any{"score": map[string]any{"type": "integer", "minimum": 0}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.Parse("[1,3,0]"); err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []string{`["private_value"]`, `[0,-1]`, `[] private_value`, strings.Repeat(" ", 1<<20) + "[]"} {
		if _, err = p.Parse(candidate); err == nil || strings.Contains(err.Error(), "private_value") {
			t.Fatalf("bad result: %v", err)
		}
	}
}

func TestTestPinsAndTargetsCannotSkipAnAgentOrItsParser(t *testing.T) {
	g, err := BuildGraph([]byte(`[{"id":"s","type":"start"},{"id":"a","type":"agent"},{"id":"p","type":"agentOutput"},{"id":"r","type":"response"}]`),
		[]byte(`[{"source":"s","target":"a"},{"source":"a","target":"r"},{"source":"a","sourceHandle":"ai:output","target":"p","targetHandle":"binding"}]`))
	if err != nil {
		t.Fatal(err)
	}
	for _, options := range []TestOptions{{StopAfter: "p"}, {PinnedOutputs: map[string]map[string]any{"p": {}}}} {
		if _, err = options.prepare(g); err == nil {
			t.Fatal("parser may only run as part of its agent")
		}
	}
}
