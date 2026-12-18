package middleware

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

var providerToolName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// A flattened name depends only on the pair, is a name every chat provider
// accepts, and keeps different pairs apart.
func TestFlatToolName(t *testing.T) {
	long := strings.Repeat("x", 80)
	cases := []struct{ ns, name, want string }{
		{"mcp__docs", "search", "mcp__docs__search"},
		{"a", "b", "a__b"},
	}
	for _, tc := range cases {
		if got := FlatToolName(tc.ns, tc.name); got != tc.want {
			t.Fatalf("FlatToolName(%q, %q) = %q, want %q", tc.ns, tc.name, got, tc.want)
		}
	}
	seen := map[string][2]string{}
	for _, pair := range [][2]string{{"mcp.docs", "search"}, {"mcp_docs", "search"}, {"mcp docs", "search"}, {long, "a"}, {long, "b"}, {"ns", "tool/with:chars"}} {
		got := FlatToolName(pair[0], pair[1])
		if !providerToolName.MatchString(got) {
			t.Fatalf("FlatToolName(%q, %q) = %q is not a valid tool name", pair[0], pair[1], got)
		}
		if got != FlatToolName(pair[0], pair[1]) {
			t.Fatalf("FlatToolName(%q, %q) is not deterministic", pair[0], pair[1])
		}
		if other, dup := seen[got]; dup {
			t.Fatalf("%v and %v both flatten to %q", other, pair, got)
		}
		seen[got] = pair
	}
}

func decodeTools(t *testing.T, raw string) interface{} {
	t.Helper()
	var v interface{}
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// A namespace tool whose flattened name is taken by a top-level tool, and a
// deferred one, are not offered; nothing else is lost.
func TestBuildResponsesToolNamesSkipsClashesAndDeferredTools(t *testing.T) {
	tools := decodeTools(t, `[{"type":"function","name":"mcp__docs__search"},
		{"type":"namespace","name":"mcp__docs","tools":[{"type":"function","name":"search"},{"type":"function","name":"fetch"},{"type":"function","name":"later","defer_loading":true},{"type":"custom","name":"patch"}]},
		{"type":"custom","name":"apply_patch"}]`)
	names := BuildResponsesToolNames(tools)
	if _, ok := names.byOffered["mcp__docs__search"]; ok {
		t.Fatal("the clashing namespace tool was mapped over the top-level one")
	}
	if got := names.byOffered["mcp__docs__fetch"]; got != (ResponsesTool{Namespace: "mcp__docs", Name: "fetch"}) {
		t.Fatalf("fetch = %+v", got)
	}
	if _, ok := names.byOffered["mcp__docs__later"]; ok {
		t.Fatal("a deferred tool was offered")
	}
	if got := names.byOffered["mcp__docs__patch"]; got != (ResponsesTool{Namespace: "mcp__docs", Name: "patch", Custom: true}) {
		t.Fatalf("namespaced custom tool = %+v", got)
	}
	if got := names.byOffered["apply_patch"]; got != (ResponsesTool{Name: "apply_patch", Custom: true}) {
		t.Fatalf("apply_patch = %+v", got)
	}
	req := map[string]interface{}{"tools": tools}
	names.RewriteRequest(req)
	var offered []string
	for _, raw := range req["tools"].([]interface{}) {
		tool := raw.(map[string]interface{})
		offered = append(offered, tool["type"].(string)+":"+tool["name"].(string))
	}
	if want := "function:mcp__docs__search,function:mcp__docs__fetch,function:mcp__docs__patch,function:apply_patch"; strings.Join(offered, ",") != want {
		t.Fatalf("offered = %v, want %s", offered, want)
	}
}

// A namespaced custom call maps back with both its namespace and its input;
// a call the model made with arguments that are not the wrapper object
// keeps them as its input; a call to a tool the mapping does not know is
// left alone.
func TestMapOutputItem(t *testing.T) {
	names := BuildResponsesToolNames(decodeTools(t, `[{"type":"namespace","name":"ns","tools":[{"type":"custom","name":"edit"}]},{"type":"custom","name":"apply_patch"}]`))
	item := map[string]interface{}{"type": "function_call", "name": "ns__edit", "arguments": `{"input":"text"}`, "status": "completed"}
	names.MapOutputItem(item)
	if item["type"] != "custom_tool_call" || item["name"] != "edit" || item["namespace"] != "ns" || item["input"] != "text" {
		t.Fatalf("namespaced custom call = %v", item)
	}
	raw := map[string]interface{}{"type": "function_call", "name": "apply_patch", "arguments": "*** Begin Patch", "status": "completed"}
	names.MapOutputItem(raw)
	if raw["input"] != "*** Begin Patch" {
		t.Fatalf("raw arguments = %v", raw)
	}
	pending := map[string]interface{}{"type": "function_call", "name": "apply_patch", "arguments": `{"inp`, "status": "in_progress"}
	names.MapOutputItem(pending)
	if pending["input"] != "" {
		t.Fatalf("in-progress custom call = %v, want an empty input", pending)
	}
	other := map[string]interface{}{"type": "function_call", "name": "shell", "arguments": "{}"}
	names.MapOutputItem(other)
	if other["type"] != "function_call" || other["name"] != "shell" || other["namespace"] != nil {
		t.Fatalf("unmapped call changed: %v", other)
	}
	var none *ResponsesToolNames
	none.MapOutputItem(other) // nil mapping is a no-op
}

// A tool_choice naming a custom tool or a namespace's tool names the
// function the model is offered for it; any other choice is left alone.
func TestRewriteRequestMapsToolChoice(t *testing.T) {
	tools := `[{"type":"namespace","name":"mcp__docs","tools":[{"type":"function","name":"search"},{"type":"custom","name":"edit"}]},{"type":"custom","name":"apply_patch"},{"type":"function","name":"shell"}]`
	for _, tc := range []struct{ name, choice, want string }{
		{"custom", `{"type":"custom","name":"apply_patch"}`, `{"name":"apply_patch","type":"function"}`},
		{"namespaced function", `{"type":"function","name":"search","namespace":"mcp__docs"}`, `{"name":"mcp__docs__search","type":"function"}`},
		{"namespaced custom", `{"type":"custom","name":"edit","namespace":"mcp__docs"}`, `{"name":"mcp__docs__edit","type":"function"}`},
		{"plain function", `{"type":"function","name":"shell"}`, `{"name":"shell","type":"function"}`},
		{"unknown custom", `{"type":"custom","name":"nope"}`, `{"name":"nope","type":"custom"}`},
		{"wrong kind", `{"type":"custom","name":"search","namespace":"mcp__docs"}`, `{"name":"search","namespace":"mcp__docs","type":"custom"}`},
		{"mode", `"required"`, `"required"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := map[string]interface{}{"tools": decodeTools(t, tools), "tool_choice": decodeTools(t, tc.choice)}
			BuildResponsesToolNames(req["tools"]).RewriteRequest(req)
			got, _ := json.Marshal(req["tool_choice"])
			if string(got) != tc.want {
				t.Fatalf("tool_choice = %s, want %s", got, tc.want)
			}
		})
	}
}
