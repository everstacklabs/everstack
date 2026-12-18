package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/everstacklabs/everstack/internal/workflows/contract"
	"github.com/santhosh-tekuri/jsonschema/v5"
)

// Agent resources are stored as ordinary workflow nodes and typed edges. A
// binding configures an agent. It is never an alternative execution path.
type AgentConnections struct {
	Model, Fallback, Memory, Output *GraphNode
	Tools, Skills                   []*GraphNode
}

func (g *Graph) bindAgent(edge *GraphEdge, owners map[string]string) (bool, error) {
	from, to := g.Nodes[edge.Source], g.Nodes[edge.Target]
	isResource := func(n *GraphNode) bool { return n != nil && contract.IsAgentResource(n.Type) }
	if !isResource(from) && !isResource(to) && !strings.HasPrefix(edge.SourceHandle, "ai:") && edge.TargetHandle != "binding" {
		return false, nil
	}
	if from == nil || from.Type != "agent" || !isResource(to) || edge.TargetHandle != "binding" {
		return true, fmt.Errorf("invalid agent connection from %q to %q", edge.Source, edge.Target)
	}
	if owners[to.ID] != "" {
		return true, fmt.Errorf("agent resource %q already has an owner", to.Label)
	}
	want, capacity := contract.AgentPort(edge.SourceHandle)
	if to.Type != want {
		return true, fmt.Errorf("incompatible agent port %q on %q", edge.SourceHandle, from.Label)
	}
	owners[to.ID] = from.ID
	a := &from.Agent
	switch edge.SourceHandle {
	case "ai:model":
		if a.Model == nil {
			a.Model = to
			return true, nil
		}
	case "ai:fallback":
		if a.Fallback == nil {
			a.Fallback = to
			return true, nil
		}
	case "ai:memory":
		if a.Memory == nil {
			a.Memory = to
			return true, nil
		}
	case "ai:output":
		if a.Output == nil {
			a.Output = to
			return true, nil
		}
	case "ai:tool":
		if len(a.Tools) < capacity {
			a.Tools = append(a.Tools, to)
			return true, nil
		}
	case "ai:skill":
		if len(a.Skills) < capacity {
			a.Skills = append(a.Skills, to)
			return true, nil
		}
	}
	return true, fmt.Errorf("full agent port %q on %q", edge.SourceHandle, from.Label)
}

type AgentOutputParser struct {
	schema      *jsonschema.Schema
	Instruction string
}

// Compile a bounded, local-only JSON schema. There is no file or network
// loader and no evaluation of instructions in model output.
func (n *GraphNode) AgentOutputParser() (*AgentOutputParser, error) {
	if n.Agent.Output == nil {
		return nil, nil
	}
	schema, ok := n.Agent.Output.Config["schema"].(map[string]any)
	if !ok || (schema["type"] != "object" && schema["type"] != "array") {
		return nil, fmt.Errorf("the output parser requires an object or array JSON Schema")
	}
	raw, err := json.Marshal(schema)
	if err != nil || len(raw) > 32<<10 {
		return nil, fmt.Errorf("output schema must be valid JSON up to 32 KiB")
	}
	const resource = "mem://everstack/agent-result.json"
	c := jsonschema.NewCompiler()
	c.LoadURL = func(string) (io.ReadCloser, error) { return nil, fmt.Errorf("external schema references are disabled") }
	if err := c.AddResource(resource, bytes.NewReader(raw)); err != nil {
		return nil, fmt.Errorf("invalid agent output schema")
	}
	compiled, err := c.Compile(resource)
	if err != nil {
		return nil, fmt.Errorf("invalid agent output schema, use a self-contained JSON Schema")
	}
	return &AgentOutputParser{schema: compiled, Instruction: "Your final answer must be JSON only, without Markdown. Follow this JSON Schema:\n" + string(raw)}, nil
}

func (p *AgentOutputParser) Parse(content string) (any, error) {
	if len(content) > 1<<20 {
		return nil, fmt.Errorf("agent output exceeds 1 MiB")
	}
	var value any
	if err := json.Unmarshal([]byte(content), &value); err != nil {
		return nil, fmt.Errorf("agent output is not valid JSON")
	}
	if err := p.schema.Validate(value); err != nil {
		// Report the failing path and rule, without echoing sensitive values.
		if detail, ok := err.(*jsonschema.ValidationError); ok {
			for len(detail.Causes) > 0 {
				detail = detail.Causes[0]
			}
			return nil, fmt.Errorf("agent output does not match schema at $%s (%s)", detail.InstanceLocation, detail.KeywordLocation)
		}
		return nil, fmt.Errorf("agent output does not match schema")
	}
	return value, nil
}
