package testsuite

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"

	"github.com/everstacklabs/everstack/internal/workflows/contract"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/workflows/v1"
)

// Observation keeps only assertion evidence. Browser frames, model prompts,
// tool payloads and unrelated step outputs are never buffered for a suite.
type Observation struct {
	Case       Case
	steps      map[string]step
	connectors map[string]connector
	finished   bool
	response   string
	chunks     strings.Builder
	duration   int64
	terminal   string
	recovered  bool
	discarded  int
}
type step struct {
	handle string
	fields map[string]any
}
type connector struct{ called, succeeded, pinned, fallback bool }

type Result struct {
	Name       string        `json:"name" yaml:"name"`
	Passed     bool          `json:"passed" yaml:"passed"`
	Steps      int           `json:"steps" yaml:"steps"`
	DurationMS int64         `json:"duration_ms" yaml:"duration_ms"`
	Recovered  bool          `json:"recovered,omitempty" yaml:"recovered,omitempty"`
	Discarded  int           `json:"state_writes_discarded,omitempty" yaml:"state_writes_discarded,omitempty"`
	Checks     []CheckResult `json:"checks" yaml:"checks"`
	Error      string        `json:"error,omitempty" yaml:"error,omitempty"`
	Response   string        `json:"response,omitempty" yaml:"response,omitempty"`
}
type CheckResult struct {
	Kind   string `json:"kind" yaml:"kind"`
	NodeID string `json:"nodeId,omitempty" yaml:"nodeId,omitempty"`
	Passed bool   `json:"passed" yaml:"passed"`
	Pinned bool   `json:"pinned,omitempty" yaml:"pinned,omitempty"`
}

func (o *Observation) Add(e *pb.ExecuteWorkflowEvent) {
	data := e.GetData()
	switch e.GetType() {
	case "chunk":
		if o.chunks.Len() <= 4<<20 {
			o.chunks.WriteString(e.GetChunkContent())
		}
	case "done":
		o.finished = true
		var exists bool
		o.response, exists = data["response_content"]
		if !exists {
			o.response = o.chunks.String()
		}
		o.duration = e.DurationMs
		if ms, err := strconv.ParseInt(data["total_duration_ms"], 10, 64); err == nil {
			o.duration = ms
		}
		o.recovered = data["recovered"] == "true"
		o.discarded, _ = strconv.Atoi(data["state_writes_discarded"])
	case "error":
		if o.terminal == "" {
			o.terminal = e.Error
		}
	case "node.error", "node.completed":
		if e.Type == "node.error" && data["recovered"] != "true" && o.terminal == "" {
			o.terminal = e.Error
		}
		if o.steps == nil {
			o.steps = make(map[string]step)
		}
		result := step{handle: data["handle"]}
		for _, a := range o.Case.Assertions {
			if a.NodeID == e.NodeId && (a.Kind == "field" || a.Kind == "present") {
				_ = json.Unmarshal([]byte(data["output_json"]), &result.fields)
				break
			}
		}
		o.steps[e.NodeId] = result
		if e.NodeType == "agentTool" && e.NodeId == o.Case.Through {
			if o.connectors == nil {
				o.connectors = make(map[string]connector)
			}
			o.connectors[e.NodeId] = connector{called: true, succeeded: e.Type == "node.completed" && data["tool_success"] == "true", pinned: data["pinned"] == "true"}
		}
	case "agent.tool_call.start", "agent.tool_call.end", "agent.tool_call.error", "agent.fallback.succeeded":
		id := data["connector_id"]
		if id == "" {
			return
		}
		if o.connectors == nil {
			o.connectors = make(map[string]connector)
		}
		current := o.connectors[id]
		if e.Type == "agent.fallback.succeeded" {
			current.fallback = true
		} else {
			current.called = true
			if e.Type == "agent.tool_call.end" && data["tool_success"] == "true" {
				current.succeeded = true
				current.pinned = current.pinned || data["pinned"] == "true"
			}
		}
		o.connectors[id] = current
	}
}

func (o *Observation) check(a Check) CheckResult {
	result := CheckResult{Kind: a.Kind, NodeID: a.NodeID}
	step, ran := o.steps[a.NodeID]
	call := o.connectors[a.NodeID]
	switch a.Kind {
	case "equals":
		result.Passed = o.response == a.Expected
	case "contains":
		result.Passed = strings.Contains(o.response, a.Expected)
	case "json":
		var left, right any
		result.Passed = json.Unmarshal([]byte(o.response), &left) == nil && json.Unmarshal([]byte(a.Expected), &right) == nil && reflect.DeepEqual(left, right)
	case "field", "present":
		value, exists := contract.LookupPath(step.fields, strings.TrimSpace(a.Path))
		var expected any
		result.Passed = exists && (a.Kind == "present" || json.Unmarshal([]byte(a.Expected), &expected) == nil && reflect.DeepEqual(value, expected))
	case "ran":
		result.Passed = ran
	case "skipped":
		result.Passed = !ran
	case "branch":
		result.Passed = ran && step.handle == a.Expected
	case "tool", "skill":
		result.Passed = call.succeeded
		result.Pinned = call.pinned
	case "fallback":
		result.Passed = call.fallback
	case "noTool":
		result.Passed = !call.called
	case "duration":
		maxMS, _ := strconv.ParseFloat(strings.TrimSpace(a.Expected), 64)
		result.Passed = o.finished && float64(o.duration) < maxMS
	case "error":
		result.Passed = o.terminal != "" && strings.Contains(o.terminal, a.Expected)
	}
	return result
}

// Finish never allows transport or authentication errors alone to satisfy
// an expected workflow error. A node failure may close the stream with an
// RPC error after the gateway emitted the terminal event.
func (o *Observation) Finish(streamErr error) Result {
	r := Result{Name: o.Case.Name, Passed: true, Steps: len(o.steps), DurationMS: o.duration, Recovered: o.recovered, Discarded: o.discarded, Checks: []CheckResult{}, Response: o.response}
	expectedFailure := false
	for _, a := range o.Case.Assertions {
		check := o.check(a)
		r.Checks = append(r.Checks, check)
		if !check.Passed {
			r.Passed = false
		}
		if a.Kind == "error" {
			expectedFailure = true
		}
	}
	switch {
	case o.terminal != "":
		if !expectedFailure {
			r.Error = o.terminal
			r.Passed = false
		}
	case streamErr != nil:
		r.Error = streamErr.Error()
		r.Passed = false
	case !o.finished:
		r.Error = "the gateway closed the stream without a result"
		r.Passed = false
	}
	return r
}
