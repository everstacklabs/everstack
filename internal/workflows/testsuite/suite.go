// Package testsuite consumes versioned JSON suites exported by Studio.
// Live-call consent and credentials are deliberately outside the file.
package testsuite

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/everstacklabs/everstack/internal/workflows/contract"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/workflows/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

const MaxBytes = 4 << 20

type Suite struct {
	Version int                       `json:"version"`
	Cases   []Case                    `json:"cases"`
	Pins    map[string]map[string]any `json:"pins"`
}
type Case struct {
	Name       string         `json:"name"`
	Input      string         `json:"input"`
	Variables  map[string]any `json:"variables"`
	ToolInputs map[string]any `json:"toolInputs,omitempty"`
	Through    string         `json:"through"`
	Assertions []Check        `json:"assertions"`
}
type Check struct {
	Kind     string `json:"kind"`
	NodeID   string `json:"nodeId"`
	Path     string `json:"path"`
	Expected string `json:"expected"`
}

func Parse(data []byte) (Suite, error) {
	if len(data) > MaxBytes {
		return Suite{}, errors.New("suite exceeds 4 MiB")
	}
	var suite Suite
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&suite); err != nil {
		return Suite{}, fmt.Errorf("read Studio test suite: %w", err)
	}
	if dec.Decode(new(any)) != io.EOF {
		return Suite{}, errors.New("expected one Studio test suite")
	}
	if suite.Version != 1 || len(suite.Cases) < 1 || len(suite.Cases) > 100 {
		return Suite{}, errors.New("expected Studio suite version 1 with 1 to 100 cases")
	}
	// encoding/json silently accepts missing strings and nulls. A broken
	// stop target must never widen a partial live test to an entire run.
	var raw struct {
		Cases []map[string]json.RawMessage `json:"cases"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return Suite{}, err
	}
	for i, c := range raw.Cases {
		if !isString(c["name"]) || !isString(c["input"]) || (c["through"] != nil && !isString(c["through"])) || suite.Cases[i].Assertions == nil {
			return Suite{}, fmt.Errorf("invalid case %d", i+1)
		}
		if c["toolInputs"] != nil && suite.Cases[i].ToolInputs == nil {
			return Suite{}, fmt.Errorf("case %d requires a JSON tool input object", i+1)
		}
		var checks []map[string]json.RawMessage
		if err := json.Unmarshal(c["assertions"], &checks); err != nil {
			return Suite{}, fmt.Errorf("invalid checks in case %d", i+1)
		}
		for j, check := range checks {
			for _, key := range []string{"kind", "nodeId", "path", "expected"} {
				if !isString(check[key]) {
					return Suite{}, fmt.Errorf("case %d, check %d requires a string %s", i+1, j+1, key)
				}
			}
		}
	}
	return suite, nil
}

func isString(raw json.RawMessage) bool { return len(raw) > 1 && raw[0] == '"' }

type Invocation struct {
	Case    Case
	Request *pb.TestWorkflowRequest
}

// Prepare validates every selected case before the first call. Freeze one
// graph across the batch, including live runs and edits made in another tab.
func (s Suite) Prepare(w *pb.Workflow, metadata map[string]string, live bool) ([]Invocation, error) {
	if w.GetId() == "" || len(w.Nodes) == 0 {
		return nil, errors.New("load a workflow with a Start step before running tests")
	}
	if s.Version != 1 || len(s.Cases) < 1 || len(s.Cases) > 100 {
		return nil, errors.New("expected a Studio suite with 1 to 100 cases")
	}
	nodes := map[string]string{}
	definitions := make(map[string]*pb.WorkflowNode, len(w.Nodes))
	ports := map[string]string{}
	for _, n := range w.Nodes {
		nodes[n.Id] = n.Type
		definitions[n.Id] = n
	}
	for _, e := range w.Edges {
		kind, _ := contract.AgentPort(e.SourceHandle)
		if kind != "" && nodes[e.Source] == "agent" && nodes[e.Target] == kind && e.TargetHandle == "binding" {
			ports[e.Target] = e.SourceHandle
		}
	}
	pins := map[string]*structpb.Struct{}
	for id, value := range s.Pins {
		if !contract.Pinnable(nodes[id]) || value == nil || nodes[id] == "agentTool" && ports[id] != "ai:tool" {
			return nil, fmt.Errorf("invalid pinned step %q", id)
		}
		b, err := json.Marshal(value)
		if err != nil || len(b) > 256<<10 {
			return nil, fmt.Errorf("pinned output for %q must fit within 256 KiB", id)
		}
		pins[id], err = structpb.NewStruct(value)
		if err != nil {
			return nil, fmt.Errorf("invalid pin for %q", id)
		}
	}
	var out []Invocation
	for i, c := range s.Cases {
		if len(c.Assertions) > 50 {
			return nil, fmt.Errorf("case %d exceeds 50 checks", i+1)
		}
		directTool := c.Through != "" && ports[c.Through] == "ai:tool"
		if c.Through != "" && !directTool && (nodes[c.Through] == "" || contract.IsAgentResource(nodes[c.Through])) {
			return nil, fmt.Errorf("case %d has an invalid stop step", i+1)
		}
		if (c.ToolInputs != nil) != directTool {
			return nil, fmt.Errorf("case %d: use a tool input object with a connected tool stop target", i+1)
		}
		for k := range c.Variables {
			if err := contract.ValidateVariableName(k); err != nil {
				return nil, fmt.Errorf("case %d: %w", i+1, err)
			}
		}
		for j, a := range c.Assertions {
			if err := a.validate(nodes[a.NodeID], ports[a.NodeID], directTool && c.Through == a.NodeID); err != nil {
				return nil, fmt.Errorf("case %d, check %d: %w", i+1, j+1, err)
			}
			if a.Kind == "branch" {
				def := definitions[a.NodeID]
				outputs, err := contract.OutputHandles(def.Type, def.Config.AsMap())
				if err != nil || !slices.Contains(outputs, a.Expected) {
					return nil, fmt.Errorf("case %d, check %d: choose an existing output branch", i+1, j+1)
				}
			}
		}
		vars, err := structpb.NewStruct(c.Variables)
		if err != nil {
			return nil, fmt.Errorf("case %d has an invalid variable", i+1)
		}
		req := &pb.TestWorkflowRequest{WorkflowId: w.Id, Nodes: w.Nodes, Edges: w.Edges, Metadata: metadata, Variables: vars, PinnedOutputs: pins, StopAfterNodeId: c.Through, AllowExternalCalls: live, Messages: []*pb.ChatMessage{{Role: "user", Content: c.Input}}}
		if directTool {
			raw, err := json.Marshal(c.ToolInputs)
			if err != nil || len(raw) > 256<<10 {
				return nil, fmt.Errorf("case %d: tool inputs must fit within 256 KiB", i+1)
			}
			req.ToolInputs, err = structpb.NewStruct(c.ToolInputs)
			if err != nil {
				return nil, fmt.Errorf("case %d has invalid tool inputs", i+1)
			}
		}
		if proto.Size(req) > MaxBytes || len(w.Nodes) > 500 || len(w.Edges) > 2000 {
			return nil, fmt.Errorf("case %d exceeds the test request limit (4 MiB, 500 nodes and 2000 edges)", i+1)
		}
		out = append(out, Invocation{Case: c, Request: req})
	}
	return out, nil
}

func (a Check) validate(node, port string, direct bool) error {
	switch a.Kind {
	case "tool", "noTool", "skill", "fallback":
		want := "ai:tool"
		if a.Kind == "skill" {
			want = "ai:skill"
		}
		if a.Kind == "fallback" {
			want = "ai:fallback"
		}
		if port != want {
			return fmt.Errorf("choose a connected %s node", want)
		}
	case "field", "present", "ran", "skipped", "branch":
		if node == "" || contract.IsAgentResource(node) && (!direct || a.Kind == "branch") {
			return errors.New("choose an existing workflow step")
		}
	case "duration":
		maxMS, err := strconv.ParseFloat(strings.TrimSpace(a.Expected), 64)
		if err != nil || maxMS <= 0 || math.IsNaN(maxMS) || math.IsInf(maxMS, 0) {
			return errors.New("duration must be a positive number of milliseconds")
		}
	case "json", "equals", "contains", "error":
	default:
		return errors.New("unknown check type")
	}
	if (a.Kind == "field" || a.Kind == "present") && strings.TrimSpace(a.Path) == "" {
		return errors.New("specify an output field path")
	}
	if (a.Kind == "json" || a.Kind == "field") && !json.Valid([]byte(a.Expected)) {
		return errors.New("expected value must be JSON")
	}
	if (a.Kind == "contains" || a.Kind == "error" || a.Kind == "branch") && strings.TrimSpace(a.Expected) == "" {
		return errors.New("specify the expected text")
	}
	return nil
}
