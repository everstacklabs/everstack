package executors

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"

	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	agenttools "github.com/everstacklabs/everstack/internal/agents/runtime/tools"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/workflows/contract"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
	"github.com/google/uuid"
)

var toolAlias = regexp.MustCompile("^[A-Za-z][A-Za-z0-9_-]{0,59}$")

// A connected tool exposes only its author-declared inputs. The model never
// supplies a destination, a credential, an action ID, or a child workflow ID.
type connectedTool struct {
	node        *engine.GraphNode
	parent      *engine.ExecutionContext
	executor    engine.NodeExecutor
	definition  gw.ToolDefinition
	fields      map[string]string
	required    []string
	config      map[string]any
	destination string
	limit       int32
	calls       atomic.Int32 // per invocation, including parallel model requests
}

func (t *connectedTool) Name() string                  { return t.definition.Function.Name }
func (t *connectedTool) Definition() gw.ToolDefinition { return t.definition }

func (e *AgentExecutor) connectedTools(n *engine.GraphNode, ec *engine.ExecutionContext, def *agentConfig) (map[string]*connectedTool, error) {
	out := make(map[string]*connectedTool, len(n.Agent.Tools))
	for _, resource := range n.Agent.Tools {
		if resource.GetConfigString("kind") == "agent" && def.ID != "" {
			settings, _ := resource.Config["settings"].(map[string]any)
			if settings["agentId"] == def.ID {
				return nil, fmt.Errorf("an agent cannot call itself as a tool")
			}
		}
		tool, err := e.newConnectedTool(resource, ec)
		if err != nil {
			return nil, fmt.Errorf("connected tool %q: %w", resource.Label, err)
		}
		name := tool.Name()
		if out[name] != nil || slices.Contains(def.Tools, name) {
			return nil, fmt.Errorf("duplicate agent tool %q", name)
		}
		if !workflowRuntimeToolEnabled(def.RuntimeConfig, name) {
			return nil, fmt.Errorf("agent tool %q is disabled", name)
		}
		out[name] = tool
	}
	return out, nil
}

func (e *AgentExecutor) registerConnectedTools(input *agentrt.LoopInput, tools map[string]*connectedTool) error {
	if len(tools) == 0 {
		return nil
	}
	interceptor, ok := input.Interceptor.(*agenttools.ToolInterceptor)
	if input.Interceptor == nil {
		interceptor = agenttools.NewToolInterceptor(e.ToolLoop)
		input.Interceptor = interceptor
	} else if !ok {
		return fmt.Errorf("unsupported agent tool interceptor")
	}
	for _, name := range slices.Sorted(maps.Keys(tools)) {
		if interceptor.IsSyntheticTool(name) {
			return fmt.Errorf("agent already has a tool named %q", name)
		}
		interceptor.RegisterHandler(tools[name])
		if !interceptor.IsSyntheticTool(name) {
			return fmt.Errorf("agent tool %q is unavailable", name)
		}
		input.Tools = append(input.Tools, name)
	}
	return nil
}

func (e *AgentExecutor) newConnectedTool(n *engine.GraphNode, ec *engine.ExecutionContext) (*connectedTool, error) {
	name := strings.TrimSpace(n.GetConfigString("name"))
	if !toolAlias.MatchString(name) {
		return nil, fmt.Errorf("use a short tool name starting with a letter")
	}
	desc := strings.TrimSpace(n.GetConfigString("description"))
	if desc == "" || len(desc) > 2048 {
		return nil, fmt.Errorf("describe when to use this tool in up to 2048 bytes")
	}
	cfg, ok := n.Config["settings"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("missing tool settings")
	}
	// These are private bindings used below, never part of a workflow's
	// public expression scope. Reject attempts to reference model-supplied
	// arguments from an author-controlled URL, header or fixed mapping.
	raw, err := json.Marshal(cfg)
	if err != nil || strings.Contains(string(raw), "_toolArguments") || strings.Contains(string(raw), "_childPayload") {
		return nil, fmt.Errorf("tool settings contain a reserved reference")
	}
	t := &connectedTool{node: n, parent: ec, fields: map[string]string{}, required: []string{}, config: cfg, destination: "arguments"}
	if n.Config["maxCalls"] != nil {
		limit := n.GetConfigInt("maxCalls")
		if limit < 1 || limit > 100 || n.GetConfigFloat("maxCalls") != float64(limit) {
			return nil, fmt.Errorf("choose a call limit from 1 to 100")
		}
		t.limit = int32(limit)
	}
	settings := engine.GraphNode{Config: cfg}
	switch n.GetConfigString("kind") {
	case "workspace":
		if settings.GetConfigString("action") == "" {
			return nil, fmt.Errorf("choose an Everstack action")
		}
		t.executor = &WorkspaceExecutor{Actions: e.Actions}
	case "mcpTool":
		if settings.GetConfigString("serverId") == "" || settings.GetConfigString("toolName") == "" {
			return nil, fmt.Errorf("choose an MCP tool")
		}
		t.executor = &MCPToolExecutor{Actions: e.Actions}
	case "function":
		if settings.GetConfigString("functionId") == "" {
			return nil, fmt.Errorf("choose a function")
		}
		f := &FunctionExecutor{ExplicitInputsOnly: true}
		if e.ToolLoop != nil {
			f.Invoker = e.ToolLoop.Invoker()
		}
		t.executor = f
		t.destination = "parameterMappings"
	case "agent":
		if strings.TrimSpace(settings.GetConfigString("agentId")) == "" {
			return nil, fmt.Errorf("choose a saved agent")
		}
		t.executor = &agentTask{executor: e}
	case "subWorkflow":
		if settings.GetConfigString("workflowId") == "" {
			return nil, fmt.Errorf("choose a published workflow")
		}
		t.executor = &SubWorkflowExecutor{Runner: e.Children}
	case "httpRequest":
		if _, err := fixedEndpoint(settings.GetConfigString("url"), false); err != nil {
			return nil, err
		}
		if _, err := readCredential(&settings); err != nil {
			return nil, err
		}
		t.executor = &HTTPRequestExecutor{}
		switch strings.ToUpper(settings.GetConfigString("method")) {
		case "", "GET", "HEAD":
			t.destination = "query"
		default:
			t.destination = "jsonBody"
			if settings.GetConfigString("bodyMode") != "json" && settings.GetConfigString("bodyMode") != "form" {
				return nil, fmt.Errorf("HTTP tools require JSON or form fields")
			}
		}
	default:
		return nil, fmt.Errorf("unsupported tool type")
	}
	fixed, ok := cfg[t.destination].(map[string]any)
	if !ok && cfg[t.destination] != nil {
		return nil, fmt.Errorf("fixed arguments must be an object")
	}
	inputs, ok := n.Config["inputs"].([]any)
	if !ok && n.Config["inputs"] != nil || len(inputs) > 64 {
		return nil, fmt.Errorf("provide up to 64 model inputs")
	}
	if n.GetConfigString("kind") == "agent" && len(fixed) == 0 && len(inputs) == 0 {
		return nil, fmt.Errorf("provide an input for the agent task")
	}
	properties := map[string]any{}
	for _, raw := range inputs {
		field, ok := raw.(map[string]any)
		key, _ := field["name"].(string)
		if !ok || contract.ValidateVariableName(key) != nil || t.fields[key] != "" {
			return nil, fmt.Errorf("provide unique model input names")
		}
		if _, exists := fixed[key]; exists {
			return nil, fmt.Errorf("field %q already has a fixed value", key)
		}
		kind, _ := field["type"].(string)
		switch kind {
		case "string", "boolean", "integer", "number", "object", "array":
		default:
			return nil, fmt.Errorf("invalid type for %q", key)
		}
		help, _ := field["description"].(string)
		if len(help) > 1024 {
			return nil, fmt.Errorf("description for %q is too long", key)
		}
		prop := map[string]any{"type": kind, "description": help}
		if kind == "array" {
			prop["items"] = map[string]any{}
		}
		properties[key] = prop
		t.fields[key] = kind
		if field["required"] == true {
			t.required = append(t.required, key)
		}
	}
	if err := t.validateQuery(settings.GetConfigString("url")); err != nil {
		return nil, err
	}
	t.definition = gw.ToolDefinition{Type: "function", Function: gw.ToolFunctionDef{
		Name: "wf_" + name, Description: desc, Parameters: map[string]any{
			"type": "object", "properties": properties, "required": t.required, "additionalProperties": false,
		},
	}}
	return t, nil
}

// A mapped URL can introduce a key not present in its literal template.
// Validate both the definition and the fully resolved URL before sending.
func (t *connectedTool) validateQuery(raw string) error {
	if t.destination != "query" || len(t.fields) == 0 {
		return nil
	}
	u, err := fixedEndpoint(raw, false)
	if err != nil {
		return err
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return fmt.Errorf("invalid URL query")
	}
	paging, _ := t.config["pagination"].(map[string]any)
	for name := range t.fields {
		if query.Has(name) || (paging["parameter"] == name && paging["mode"] != "none") {
			return fmt.Errorf("field %q is already set by the URL or pagination", name)
		}
	}
	return nil
}

func validToolValue(kind string, v any) bool {
	switch val := v.(type) {
	case string:
		return kind == "string"
	case bool:
		return kind == "boolean"
	case float64:
		return kind == "number" || kind == "integer" && math.Trunc(val) == val
	case []any:
		return kind == "array"
	case map[string]any:
		return kind == "object"
	}
	return false
}

func (t *connectedTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	for _, key := range t.required {
		if _, ok := args[key]; !ok {
			return "", fmt.Errorf("missing input %q", key)
		}
	}
	for key, v := range args {
		if kind, ok := t.fields[key]; !ok || !validToolValue(kind, v) {
			return "", fmt.Errorf("unexpected input or type for %q", key)
		}
	}
	if encoded, err := json.Marshal(args); err != nil || len(encoded) > 256<<10 {
		return "", fmt.Errorf("tool input exceeds 256 KiB")
	}
	if t.limit != 0 && t.calls.Add(1) > t.limit {
		return "", fmt.Errorf("this tool has reached its call limit for the run")
	}
	if test := t.parent.Test; test != nil {
		if pin, ok := test.PinnedOutputs[t.node.ID]; ok {
			return engine.Text(pin), nil
		}
		if !test.AllowExternalCalls {
			return "", fmt.Errorf("isolated tests require a pinned tool")
		}
	}
	// Give the call a local data bus. Resolve model inputs through a single
	// binding so strings returned by the LLM cannot introduce new expressions.
	ec := *t.parent
	ec.Variables = maps.Clone(t.parent.Variables)
	ec.NodeData = map[string]string{}
	if t.destination == "query" {
		if raw, ok := t.config["url"].(string); ok {
			if err := t.validateQuery(interpolateVariables(raw, &ec)); err != nil {
				return "", err
			}
		}
	}
	ec.SetVariable("_toolArguments", args)
	cfg := maps.Clone(t.config)
	fields := map[string]any{}
	if fixed, ok := cfg[t.destination].(map[string]any); ok {
		maps.Copy(fields, fixed)
	}
	for k := range args {
		fields[k] = "{{$var._toolArguments." + k + "}}"
	}
	cfg[t.destination] = fields
	if t.executor.NodeType() == "subWorkflow" {
		input, err := ec.MapValue(fields, nil)
		if err != nil {
			return "", err
		}
		ec.SetVariable("_childPayload", input)
		cfg["input"] = "{{$var._childPayload}}"
		cfg["forEach"] = false
	}
	node := &engine.GraphNode{ID: t.node.ID, Type: t.executor.NodeType(), Label: t.node.Label, Config: cfg}
	result := t.executor.Execute(ctx, node, &ec)
	if result.Error != nil {
		return "", result.Error
	}
	data, err := json.Marshal(result.Output)
	if err != nil || len(data) > 256<<10 {
		return "", fmt.Errorf("tool result exceeds 256 KiB, narrow the request")
	}
	return string(data), nil
}

// agentTask runs an enabled, saved agent with a fresh conversation and data
// bus. The only bridge between the two agents is the configured argument
// object and final reply. In particular parent credentials, the graph, tool
// list, pins, memory, skill library and session ID are never inherited.
type agentTask struct{ executor *AgentExecutor }

func (*agentTask) NodeType() string { return "agent" }
func (a *agentTask) Execute(ctx context.Context, n *engine.GraphNode, parent *engine.ExecutionContext) engine.NodeResult {
	args, err := mappedArguments(n, parent)
	if err != nil {
		return engine.NodeResult{Error: err}
	}
	raw, err := json.Marshal(args)
	if err != nil || len(raw) > 256<<10 {
		return fail("agent task input must fit within 256 KiB")
	}
	task := string(raw)
	if input, ok := args["input"].(string); ok && len(args) == 1 {
		task = input
	}
	if strings.TrimSpace(task) == "" || len(args) == 0 {
		return fail("provide an input for the agent task")
	}
	child := engine.NewExecutionContext()
	defer func() { parent.Usage().Add(child.Usage().Calls()...) }()
	child.WorkflowID = parent.WorkflowID
	child.ExecutionID = uuid.NewString()
	child.CorrelationID = parent.CorrelationID
	child.TenantID = parent.TenantID
	child.Gateway = parent.Gateway
	child.Messages = []gw.Message{{Role: gw.RoleUser, Content: []gw.ContentPart{{Type: "text", Text: &task}}}}
	child.SnapshotOriginalMessages()
	if parent.Test != nil {
		child.Test = &engine.TestOptions{AllowExternalCalls: parent.Test.AllowExternalCalls}
	}
	result := a.executor.Execute(ctx, &engine.GraphNode{ID: n.ID, Type: "agent", Label: n.Label, Config: map[string]any{
		"agentId": n.GetConfigString("agentId"), "contextMode": "isolated",
	}}, child)
	if result.Error != nil {
		return fail("saved agent task failed")
	}
	return dataResult(map[string]any{"content": result.Output["content"]})
}

// TestTool accepts model arguments from an explicit interactive test. No
// model, memory, fallback, other tools or downstream nodes are executed here.
// The normal connected tool handles pins, permissions and typed mappings.
func (e *AgentExecutor) TestTool(ctx context.Context, owner, node *engine.GraphNode, ec *engine.ExecutionContext) engine.NodeResult {
	if ec.Test == nil || ec.Test.StopAfter != node.ID || ec.Test.ToolInputs == nil {
		return fail("choose a tool to test")
	}
	inline, _ := owner.Config["inlineAgent"].(map[string]any)
	def := &agentConfig{RuntimeConfig: inline}
	if !owner.GetConfigBool("useInline") && owner.GetConfigString("agentId") != "" {
		saved, err := e.loadAgentFromDB(ctx, owner.GetConfigString("agentId"))
		if err != nil {
			return engine.NodeResult{Error: err}
		}
		def = saved
	} else {
		cfg := engine.GraphNode{Config: inline}
		def.Tools = cfg.GetConfigStringSlice("tools")
	}
	// Validate the chosen connector independently of unrelated draft tools.
	selected := &engine.GraphNode{Agent: engine.AgentConnections{Tools: []*engine.GraphNode{node}}}
	tools, err := e.connectedTools(selected, ec, def)
	if err != nil {
		return engine.NodeResult{Error: err}
	}
	tool := tools["wf_"+strings.TrimSpace(node.GetConfigString("name"))]
	if tool == nil {
		return fail("tool is unavailable")
	}
	ec.SetNodeData("tool_name", tool.Name())
	ec.SetNodeData("connector_id", node.ID)
	if _, ok := ec.Test.PinnedOutputs[node.ID]; ok {
		ec.SetNodeData("pinned", "true")
	}
	raw, err := tool.Execute(ctx, ec.Test.ToolInputs)
	if err != nil {
		return engine.NodeResult{Error: err}
	}
	var output map[string]any
	if json.Unmarshal([]byte(raw), &output) != nil || output == nil {
		return fail("expected a JSON tool result")
	}
	ec.SetNodeData("tool_success", "true")
	ec.Response = &gw.ChatCompletionResponse{Choices: []gw.Choice{{Message: gw.Message{Role: gw.RoleAssistant, Content: []gw.ContentPart{{Type: "text", Text: &raw}}}, FinishReason: "stop"}}}
	return engine.NodeResult{Output: output, NextHandle: "out"}
}
