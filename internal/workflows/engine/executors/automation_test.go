package executors

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

func runAutomation(t *testing.T, nodes, edges, input string, options *engine.TestOptions) (*engine.ExecutionContext, []engine.ExecutionEvent, error) {
	t.Helper()
	graph, err := engine.BuildGraph([]byte(nodes), []byte(edges))
	if err != nil {
		t.Fatal(err)
	}
	e := engine.NewEngine(nil)
	for _, ex := range []engine.NodeExecutor{&StartExecutor{}, &SetFieldsExecutor{}, &ItemsExecutor{}, &MergeExecutor{}, &IfElseExecutor{}, &SwitchExecutor{}, &StopExecutor{}, &WaitExecutor{}, &ResponseExecutor{}, &FunctionExecutor{}, &HTTPRequestExecutor{}} {
		e.RegisterExecutor(ex)
	}
	ec := engine.NewExecutionContext()
	ec.Test = options
	ec.Messages = []gw.Message{{Role: gw.RoleUser, Content: []gw.ContentPart{{Type: "text", Text: &input}}}}
	var events []engine.ExecutionEvent
	ec.OnEvent = func(event engine.ExecutionEvent) error { events = append(events, event); return nil }
	err = e.Execute(context.Background(), graph, ec)
	return ec, events, err
}

func TestStudioDataPipeline(t *testing.T) {
	const nodes = `[
        {"id":"s","type":"start","config":{"inputTemplate":"From {{$input.customer}}","variables":{"minimum":25,"fee":1}}},
        {"id":"fetch","type":"httpRequest","config":{"url":"https://example.invalid","responseVariable":"orders"}},
        {"id":"select","type":"items","config":{"source":"$var.orders.rows","operation":"filter","field":"cost","operator":"gte","value":"{{$var.minimum}}"}},
        {"id":"sort","type":"items","config":{"source":"$prev.items","operation":"sort","field":"cost","descending":true}},
        {"id":"transform","type":"items","config":{"source":"$prev.items","operation":"map","fields":{"price":"{{$item.cost}}","name":"{{$item.name}}","position":"{{$index}}"}}},
        {"id":"total","type":"items","config":{"source":"$prev.items","operation":"sum","field":"price"}},
        {"id":"set","type":"setFields","config":{"fields":{"customer":"{{$input.customer}}","amount":"{{$prev.value}}","first":"{{$node.transform.items[0]}}"}}},
        {"id":"decide","type":"switch","config":{"cases":[{"id":"large","source":"$var.amount","operator":"gt","value":50},{"id":"small","source":"$var.amount","operator":"gt","value":0}]}},
        {"id":"ok","type":"response","config":{"template":"{{$var.customer}} / {{$var.first.name}} / {{$var.amount}} / {{$var.fee}}"}},
        {"id":"no","type":"stop","config":{"message":"Order too small"}}
    ]`
	const edges = `[
        {"source":"s","target":"fetch"},{"source":"fetch","target":"select"},{"source":"select","target":"sort"},
        {"source":"sort","target":"transform"},{"source":"transform","target":"total"},{"source":"total","target":"set"},
        {"source":"set","target":"decide"},{"source":"decide","source_handle":"large","target":"ok"},
        {"source":"decide","source_handle":"small","target":"no"},{"source":"decide","source_handle":"fallback","target":"no"}
    ]`
	opts := &engine.TestOptions{Variables: map[string]any{"minimum": float64(15), "fee": float64(0)}, PinnedOutputs: map[string]map[string]any{
		"fetch": {"body": `{"rows":[{"cost":20,"name":"A"},{"cost":5,"name":"C"},{"cost":40,"name":"B"}]}`, "status_code": 200},
	}}
	input := `{"customer":"Ada {{fee}}"}`
	ec, events, err := runAutomation(t, nodes, edges, input, opts)
	if err != nil {
		t.Fatal(err)
	}
	if got := ec.LastAssistantContent(); got != "Ada {{fee}} / B / 60 / 0" {
		t.Fatalf("answer %q", got)
	}
	if ec.OriginalUserInput() != input || *ec.Messages[0].Content[0].Text != "From Ada {{fee}}" {
		t.Fatal("input overwritten or double-expanded")
	}
	if got := ec.Ledger.Get("select").GetString("items"); !strings.HasPrefix(got, `[{"cost":20`) {
		t.Fatalf("sort mutated earlier output: %s", got)
	}
	if events[3].Data["pinned"] != "true" || events[3].Data["output_json"] == "" {
		t.Fatalf("pin not visible: %v", events[3])
	}
	opts.StopAfter = "select"
	ec, _, err = runAutomation(t, nodes, edges, input, opts)
	if err != nil || ec.Ledger.Len() != 3 || ec.Ledger.Get("sort") != nil {
		t.Fatalf("partial execution: %v, %v", ec.Ledger.All(), err)
	}
	opts.StopAfter = "no"
	ec, _, err = runAutomation(t, nodes, edges, input, opts)
	if err == nil || !strings.Contains(err.Error(), "does not reach") || ec.Ledger.Get("ok") != nil {
		t.Fatalf("sibling branch ran: %v", err)
	}
	opts.StopAfter = ""
	opts.Variables = nil
	_, _, err = runAutomation(t, nodes, edges, input, opts)
	if err == nil || !strings.Contains(err.Error(), "Order too small") {
		t.Fatalf("default variables not applied: %v", err)
	}
}

func TestStudioRecoveryIsExplicitAndVisible(t *testing.T) {
	const nodes = `[{"id":"s","type":"start"},{"id":"f","type":"function","config":{"onError":"branch"}},{"id":"r","type":"response","config":{"template":"failed at {{$prev.nodeId}}"}}]`
	const edges = `[{"source":"s","target":"f"},{"source":"f","source_handle":"error","target":"r"}]`
	ec, events, err := runAutomation(t, nodes, edges, "", nil)
	if err != nil || !ec.RecoveredError || ec.LastAssistantContent() != "failed at f" || events[3].Data["recovered"] != "true" {
		t.Fatalf("recovery failed: %v %v", events, err)
	}
	for _, e := range events {
		if _, ok := e.Data["output_json"]; ok {
			t.Fatal("test inspector leaked into production event")
		}
	}
	ec, _, err = runAutomation(t, nodes, edges, "", &engine.TestOptions{})
	if err == nil || ec.RecoveredError || !strings.Contains(err.Error(), "pin a sample") {
		t.Fatalf("simulation restriction swallowed: %v", err)
	}
	_, _, err = runAutomation(t, nodes, edges, "", &engine.TestOptions{PinnedOutputs: map[string]map[string]any{"s": {}}})
	if err == nil || !strings.Contains(err.Error(), "does not accept") {
		t.Fatalf("pin accepted on a control step: %v", err)
	}
}

func TestStudioCollectionOperations(t *testing.T) {
	ec := engine.NewExecutionContext()
	ec.SetVariable("rows", []any{map[string]any{"k": "a", "v": 1}, map[string]any{"k": "a", "v": 2}, map[string]any{"k": "b", "v": 3}})
	ec.SetVariable("other", []any{map[string]any{"k": "b", "price": 45}})
	for _, tc := range []struct {
		op    string
		count int
	}{{"limit", 1}, {"unique", 2}, {"count", 3}} {
		res := (&ItemsExecutor{}).Execute(context.Background(), &engine.GraphNode{Config: map[string]any{"operation": tc.op, "field": "k", "source": "$var.rows", "offset": 2, "limit": 2}}, ec)
		if res.Error != nil || res.Output["count"] != tc.count {
			t.Fatalf("%s: %+v", tc.op, res)
		}
	}
	for _, tc := range []struct {
		op    string
		count int
	}{{"join", 1}, {"append", 4}, {"zip", -1}} {
		res := (&MergeExecutor{}).Execute(context.Background(), &engine.GraphNode{Config: map[string]any{"operation": tc.op, "field": "k", "left": "$var.rows", "right": "$var.other"}}, ec)
		if tc.count < 0 {
			if res.Error == nil {
				t.Fatal("unequal zip silently truncated")
			}
			continue
		}
		if res.Error != nil || res.Output["count"] != tc.count {
			t.Fatalf("%s: %+v", tc.op, res)
		}
	}
	r := (&SetFieldsExecutor{}).Execute(context.Background(), &engine.GraphNode{Config: map[string]any{"fields": map[string]any{"x": 1, "y": "{{$var.nowhere}}"}}}, ec)
	if _, ok := ec.GetVariable("x"); ok || r.Error == nil {
		t.Fatal("partially applied missing expression")
	}
	r = (&SetFieldsExecutor{}).Execute(context.Background(), &engine.GraphNode{Config: map[string]any{"fields": map[string]any{"_auth_subject": "x"}}}, ec)
	if r.Error == nil {
		t.Fatal("allowed reserved name")
	}
}

func TestStudioComparisonsAndNestedValues(t *testing.T) {
	ec := engine.NewExecutionContext()
	ec.SetVariable("raw", `{"items":[{"name":"Ada","ok":false,"n":0,"other":null}]}`)
	ec.Metadata["Content-Type"] = "application/json"
	ec.SetVariable("with.dot", "legacy")
	for path, want := range map[string]any{"$var.raw.items[0].n": float64(0), "$var.raw.items[0].ok": false, "$var.raw.items[0].other": nil, "$var.with.dot": "legacy"} {
		got, ok := ec.Lookup(path, nil)
		if !ok || !reflect.DeepEqual(got, want) {
			t.Fatalf("lookup %s = %+v,%v", path, got, ok)
		}
	}
	for _, path := range []string{"$var.raw.items[-1]", "$var.raw.items[0]bad", "$var.raw.items[1]", "$var.raw.items[1", "$var.raw.items[0].", "$var.raw.items[0].missing"} {
		if _, ok := ec.Lookup(path, nil); ok {
			t.Fatalf("invalid lookup %s", path)
		}
	}
	for _, cfg := range []map[string]any{
		{"conditionType": "compare", "source": "$var.raw.items[0].ok", "operator": "equals", "value": false},
		{"conditionType": "expression", "conditionExpression": "$var.raw.items[0].n >= 0"},
		{"conditionType": "expression", "conditionExpression": "$var.raw.items[0].ok exists"},
		{"conditionType": "header", "conditionExpression": "content-type contains json"},
	} {
		r := (&IfElseExecutor{}).Execute(context.Background(), &engine.GraphNode{Config: cfg}, ec)
		if r.NextHandle != "true" {
			t.Fatalf("comparison %+v: %+v", cfg, r)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := (&WaitExecutor{}).Execute(ctx, &engine.GraphNode{Config: map[string]any{"seconds": 60}}, ec)
	if !errors.Is(r.Error, context.Canceled) {
		t.Fatal("wait ignored cancellation")
	}
	ec.Test = &engine.TestOptions{}
	deadline, cancelWait := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancelWait()
	r = (&WaitExecutor{}).Execute(deadline, &engine.GraphNode{Config: map[string]any{"seconds": 60}}, ec)
	if r.Error != nil || r.Output["simulated"] != true {
		t.Fatal("simulation delayed")
	}
}

func TestStudioPublishRoutesMatchExecution(t *testing.T) {
	const nodes = `[{"id":"s","type":"start"},{"id":"n","type":"switch","config":{"cases":[{"id":"approve","operator":"equals","source":"$input","value":"yes"}]}},{"id":"r","type":"response"}]`
	const edges = `[{"source":"s","target":"n"},{"source":"n","target":"r","sourceHandle":"approve"},{"source":"n","target":"r","source_handle":"fallback"}]`
	for _, tt := range []struct{ name, legs, want string }{
		{"ordered outputs", edges, ""},
		{"renamed output", strings.Replace(edges, "approve", "removed", 1), "unknown output"},
		{"no fallback", strings.Split(edges, `,{"source":"n","target":"r","source_handle"`)[0] + "]", "connect the fallback"},
		{"duplicate", strings.Replace(edges, "fallback", "approve", 1), "only one step"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			graph, err := engine.BuildGraph([]byte(nodes), []byte(tt.legs))
			if err != nil {
				t.Fatal(err)
			}
			err = ValidateForPublish(graph)
			if (tt.want == "" && err != nil) || (tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want))) {
				t.Fatalf("expected %q, got %v", tt.want, err)
			}
		})
	}
}
