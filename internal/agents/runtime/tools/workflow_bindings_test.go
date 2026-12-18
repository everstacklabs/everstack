package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/query"
	agentsquery "github.com/everstacklabs/everstack/internal/query/handlers/agents"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

func TestWorkflowAuthoringProjectsBindingsToStudio(t *testing.T) {
	const definition = `{
	"nodes":[
	{"id":"start","type":"start"},{"id":"agent","type":"agent","config":{"useInline":true}},
	{"id":"model","type":"agentModel","config":{"model":"example"}},
	{"id":"tool","type":"agentTool","config":{"kind":"function","settings":{"functionId":"lookup"},"name":"lookup","description":"Find an item"}},
	{"id":"skill","type":"agentSkill","config":{}},{"id":"out","type":"response"}],
	"edges":[
	{"id":"first","source":"start","target":"agent"},
	{"id":"model","source":"agent","target":"model","sourceHandle":"ai:model"},
	{"id":"tool","source":"agent","target":"tool","source_handle":"ai:tool","target_handle":"binding"},
	{"id":"last","source":"agent","target":"out"}]}`
	parse := func(raw string) (*parsedWorkflowDefinition, error) {
		var args map[string]any
		if err := json.Unmarshal([]byte(raw), &args); err != nil {
			t.Fatal(err)
		}
		return parseWorkflowDefinition(context.Background(), nil, "tenant", args, true)
	}
	parsed, err := parse(definition)
	if err != nil {
		t.Fatal(err)
	}
	g, err := engine.BuildGraph(parsed.NodesJSON, parsed.EdgesJSON)
	if err != nil {
		t.Fatal(err)
	}
	agent := g.Nodes["agent"]
	if agent.Agent.Model.ID != "model" || len(agent.Agent.Tools) != 1 || g.ResolveNextNode("agent", "out").ID != "out" {
		t.Fatal("authoring graph lost bindings")
	}
	if parsed.NodeStatuses[1].Status != "ready" || parsed.NodeStatuses[4].Status != "needs_config" || parsed.NodeStatuses[3].Status != "ready" {
		t.Fatalf("incorrect statuses: %v", parsed.NodeStatuses)
	}
	if parsed.Nodes[2].Position.X >= parsed.Nodes[1].Position.X || parsed.Nodes[3].Position.X <= parsed.Nodes[1].Position.X {
		t.Error("expected satellite positions")
	}
	for _, bad := range []string{strings.Replace(definition, "ai:model", "ai:tool", 1), strings.Replace(definition, `"target":"tool"`, `"target":"missing"`, 1), strings.Replace(definition, `"target_handle":"binding"`, `"target_handle":"in"`, 1)} {
		if _, err := parse(bad); err == nil {
			t.Error("invalid binding accepted")
		}
	}
}

func TestWorkflowAuthoringChecksAgentToolOwnershipEvenBeforeReady(t *testing.T) {
	bus := &fakeQueryBus{execute: func(query.Query) (any, error) {
		return &agentsquery.AgentDefinitionReadModel{ID: "specialist", TenantID: "foreign"}, nil
	}}
	_, err := workflowNodeReadiness(context.Background(), bus, "tenant", "agentTool", map[string]any{"kind": "agent", "settings": map[string]any{"agentId": "specialist"}})
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("cross-workspace specialist: %v", err)
	}
}
