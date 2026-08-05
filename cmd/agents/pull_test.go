package agents

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/agentproject"
	"github.com/everstacklabs/everstack/internal/cli/client"
	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1/agentsconnect"
	functionsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/functions/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/functions/v1/functionsconnect"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestValidateRemotePathSegment(t *testing.T) {
	t.Parallel()

	for _, value := range []string{"", ".", "..", "../escape", "nested/escape", `nested\escape`, "/absolute"} {
		value := value
		t.Run(value, func(t *testing.T) {
			t.Parallel()
			if err := validateRemotePathSegment(value, "remote name"); err == nil {
				t.Fatalf("validateRemotePathSegment(%q) succeeded", value)
			}
		})
	}
	if err := validateRemotePathSegment("risk-reviewer_2", "remote name"); err != nil {
		t.Fatalf("valid segment rejected: %v", err)
	}
}

type pullGraphAgentsHandler struct {
	agentsconnect.UnimplementedAgentsServiceHandler
	triggers map[string][]*agentsv1.AgentTrigger
	links    map[string][]*agentsv1.AgentLink
	agents   map[string]*agentsv1.AgentDefinition
}

func (h *pullGraphAgentsHandler) ListAgentTriggers(
	_ context.Context,
	req *connect.Request[agentsv1.ListAgentTriggersRequest],
) (*connect.Response[agentsv1.ListAgentTriggersResponse], error) {
	return connect.NewResponse(&agentsv1.ListAgentTriggersResponse{Triggers: h.triggers[req.Msg.GetAgentId()]}), nil
}

func (h *pullGraphAgentsHandler) ListAgentLinks(
	_ context.Context,
	req *connect.Request[agentsv1.ListAgentLinksRequest],
) (*connect.Response[agentsv1.ListAgentLinksResponse], error) {
	return connect.NewResponse(&agentsv1.ListAgentLinksResponse{Links: h.links[req.Msg.GetAgentId()]}), nil
}

func (h *pullGraphAgentsHandler) GetAgent(
	_ context.Context,
	req *connect.Request[agentsv1.GetAgentRequest],
) (*connect.Response[agentsv1.GetAgentResponse], error) {
	agent := h.agents[req.Msg.GetId()]
	if agent == nil {
		return nil, connect.NewError(connect.CodeNotFound, nil)
	}
	return connect.NewResponse(&agentsv1.GetAgentResponse{Agent: agent}), nil
}

func (h *pullGraphAgentsHandler) ListAgents(
	_ context.Context,
	_ *connect.Request[agentsv1.ListAgentsRequest],
) (*connect.Response[agentsv1.ListAgentsResponse], error) {
	agents := make([]*agentsv1.AgentDefinition, 0, len(h.agents))
	for _, agent := range h.agents {
		agents = append(agents, agent)
	}
	return connect.NewResponse(&agentsv1.ListAgentsResponse{Agents: agents}), nil
}

type pullGraphFunctionsHandler struct {
	functionsconnect.UnimplementedFunctionsServiceHandler
	functions map[string]*functionsv1.Function
}

func (h *pullGraphFunctionsHandler) GetFunctionByName(
	_ context.Context,
	req *connect.Request[functionsv1.GetFunctionByNameRequest],
) (*connect.Response[functionsv1.GetFunctionByNameResponse], error) {
	function := h.functions[req.Msg.GetName()]
	if function == nil {
		return nil, connect.NewError(connect.CodeNotFound, nil)
	}
	return connect.NewResponse(&functionsv1.GetFunctionByNameResponse{Function: function}), nil
}

func newPullGraphFactory(
	t *testing.T,
	agentsHandler agentsconnect.AgentsServiceHandler,
	functionsHandler functionsconnect.FunctionsServiceHandler,
) *client.Factory {
	t.Helper()
	mux := http.NewServeMux()
	agentsPath, agentsHTTP := agentsconnect.NewAgentsServiceHandler(agentsHandler)
	functionsPath, functionsHTTP := functionsconnect.NewFunctionsServiceHandler(functionsHandler)
	mux.Handle(agentsPath, agentsHTTP)
	mux.Handle(functionsPath, functionsHTTP)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return client.New(client.Options{APIURL: server.URL})
}

func TestPullRoundTripsSkillDescriptionToolParametersAndDisabledTrigger(t *testing.T) {
	config, err := structpb.NewStruct(map[string]any{
		"skills": []any{map[string]any{
			"name": "style", "description": "House style", "content": "# Style\n\nBe concise.",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	agent := &agentsv1.AgentDefinition{
		Id: "agent-1", Name: "support", Model: "model", SystemPrompt: "Help users.",
		Tools: []string{"lookup"}, Config: config, Mode: agentsv1.AgentMode_AGENT_MODE_PRIMARY,
		TaskPermissionMode: agentsv1.TaskPermissionMode_TASK_PERMISSION_MODE_ASK,
	}
	agentsHandler := &pullGraphAgentsHandler{triggers: map[string][]*agentsv1.AgentTrigger{
		"agent-1": {{
			Id: "trigger-1", AgentId: "agent-1", Name: "daily", TriggerType: "cron",
			Enabled: false, CronExpression: "0 9 * * *", CronTimezone: "UTC",
		}},
	}}
	functionsHandler := &pullGraphFunctionsHandler{functions: map[string]*functionsv1.Function{
		"lookup": {
			Id: "function-1", Name: "lookup", Mode: functionsv1.ExecutionMode_EXECUTION_MODE_ISOLATED,
			Enabled: true, Isolated: &functionsv1.IsolatedConfig{Runtime: "deno", Code: "export default () => 'ok'"},
			Parameters: mustStruct(t, map[string]any{"type": "object", "required": []any{"query"}}),
		},
	}}
	factory := newPullGraphFactory(t, agentsHandler, functionsHandler)
	target := t.TempDir()
	if _, err := pullAgentInto(context.Background(), factory, target, agent, true); err != nil {
		t.Fatalf("pullAgentInto() error = %v", err)
	}

	project, err := agentproject.Load(target)
	if err != nil {
		t.Fatalf("Load(pulled project) error = %v", err)
	}
	if len(project.Skills) != 1 || project.Skills[0].Description != "House style" || !strings.Contains(project.Skills[0].Content, "Be concise.") {
		t.Fatalf("pulled skills = %+v", project.Skills)
	}
	if len(project.ToolFiles) != 1 || !reflect.DeepEqual(project.ToolFiles[0].Parameters, map[string]any{"type": "object", "required": []any{"query"}}) {
		t.Fatalf("pulled tools = %+v", project.ToolFiles)
	}
	if len(project.Config.Triggers) != 1 || project.Config.Triggers[0].IsEnabled() || project.Config.Triggers[0].Timezone != "UTC" {
		t.Fatalf("pulled triggers = %+v", project.Config.Triggers)
	}
}

func TestPullMaterializesSharedFunctionOnce(t *testing.T) {
	root := &agentsv1.AgentDefinition{Id: "root", Name: "root", Model: "model", SystemPrompt: "root", Tools: []string{"shared"}, Mode: agentsv1.AgentMode_AGENT_MODE_PRIMARY}
	child := &agentsv1.AgentDefinition{Id: "child", Name: "child", Model: "model", SystemPrompt: "child", Tools: []string{"shared"}, Mode: agentsv1.AgentMode_AGENT_MODE_SUBAGENT}
	agentsHandler := &pullGraphAgentsHandler{
		triggers: map[string][]*agentsv1.AgentTrigger{},
		links: map[string][]*agentsv1.AgentLink{"root": {{
			Id: "link-1", TargetId: "child", TargetType: agentLinkTargetAgent,
			LinkType: agentsv1.AgentLinkType_AGENT_LINK_TYPE_SUBORDINATE,
		}}},
		agents: map[string]*agentsv1.AgentDefinition{"child": child},
	}
	functionsHandler := &pullGraphFunctionsHandler{functions: map[string]*functionsv1.Function{
		"shared": {Id: "function-1", Name: "shared", Mode: functionsv1.ExecutionMode_EXECUTION_MODE_ISOLATED, Enabled: true, Isolated: &functionsv1.IsolatedConfig{Runtime: "nodejs20", Code: "export default () => null"}},
	}}
	target := t.TempDir()
	if _, err := pullAgentInto(context.Background(), newPullGraphFactory(t, agentsHandler, functionsHandler), target, root, true); err != nil {
		t.Fatal(err)
	}
	project, err := agentproject.Load(target)
	if err != nil {
		t.Fatal(err)
	}
	if len(project.ToolFiles) != 1 || len(project.Subagents) != 1 || !reflect.DeepEqual(project.Subagents[0].BuiltinTools, []string{"shared"}) {
		t.Fatalf("shared function projection = root tools %+v child builtins %+v", project.ToolFiles, project.Subagents[0].BuiltinTools)
	}
}

func TestPullRejectsDanglingSubagentLinkBeforeWriting(t *testing.T) {
	root := &agentsv1.AgentDefinition{
		Id: "root", Name: "root", Model: "model", SystemPrompt: "root",
		Mode: agentsv1.AgentMode_AGENT_MODE_PRIMARY,
	}
	agentsHandler := &pullGraphAgentsHandler{
		triggers: map[string][]*agentsv1.AgentTrigger{},
		links: map[string][]*agentsv1.AgentLink{"root": {{
			Id: "link-1", TargetId: "missing-child", TargetName: "missing",
			TargetType: agentLinkTargetAgent,
			LinkType:   agentsv1.AgentLinkType_AGENT_LINK_TYPE_SUBORDINATE,
		}}},
		agents: map[string]*agentsv1.AgentDefinition{},
	}
	factory := newPullGraphFactory(t, agentsHandler, &pullGraphFunctionsHandler{})
	target := t.TempDir()
	original := []byte("existing instructions\n")
	if err := os.WriteFile(filepath.Join(target, "instructions.md"), original, 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := pullAgentInto(context.Background(), factory, target, root, true)
	if err == nil || !strings.Contains(err.Error(), "missing-child") {
		t.Fatalf("pullAgentInto() error = %v, want dangling target ID", err)
	}
	got, readErr := os.ReadFile(filepath.Join(target, "instructions.md"))
	if readErr != nil || string(got) != string(original) {
		t.Fatalf("target changed after graph fetch failure: content=%q error=%v", got, readErr)
	}
}

func TestPullRejectsLinkedPrimaryAgent(t *testing.T) {
	root := &agentsv1.AgentDefinition{
		Id: "root", Name: "root", Model: "model", SystemPrompt: "root",
		Mode: agentsv1.AgentMode_AGENT_MODE_PRIMARY,
	}
	child := &agentsv1.AgentDefinition{
		Id: "child", Name: "child", Model: "model", SystemPrompt: "child",
		Mode: agentsv1.AgentMode_AGENT_MODE_PRIMARY,
	}
	agentsHandler := &pullGraphAgentsHandler{
		triggers: map[string][]*agentsv1.AgentTrigger{},
		links: map[string][]*agentsv1.AgentLink{"root": {{
			Id: "link-1", TargetId: "child", TargetName: "child",
			TargetType: agentLinkTargetAgent,
			LinkType:   agentsv1.AgentLinkType_AGENT_LINK_TYPE_SUBORDINATE,
		}}},
		agents: map[string]*agentsv1.AgentDefinition{"child": child},
	}
	factory := newPullGraphFactory(t, agentsHandler, &pullGraphFunctionsHandler{})

	_, err := pullAgentInto(context.Background(), factory, t.TempDir(), root, true)
	if err == nil || !strings.Contains(err.Error(), "without subagent mode") {
		t.Fatalf("pullAgentInto() error = %v, want mode mismatch", err)
	}
}

func TestPullRejectsUnsupportedFunctionRuntimeAndName(t *testing.T) {
	for name, function := range map[string]*functionsv1.Function{
		"unsupported runtime": {Name: "lookup", Mode: functionsv1.ExecutionMode_EXECUTION_MODE_ISOLATED, Isolated: &functionsv1.IsolatedConfig{Runtime: "nodejs22", Code: "x"}},
		"unsafe local name":   {Name: "lookup-order", Mode: functionsv1.ExecutionMode_EXECUTION_MODE_ISOLATED, Isolated: &functionsv1.IsolatedConfig{Runtime: "nodejs20", Code: "x"}},
	} {
		t.Run(name, func(t *testing.T) {
			factory := newPullGraphFactory(t, &pullGraphAgentsHandler{}, &pullGraphFunctionsHandler{functions: map[string]*functionsv1.Function{function.GetName(): function}})
			if _, _, _, err := fetchPulledTool(context.Background(), factory, function.GetName()); err == nil {
				t.Fatal("fetchPulledTool() succeeded")
			}
		})
	}
}

func TestPullRejectsStandaloneSubagentRoot(t *testing.T) {
	agent := &agentsv1.AgentDefinition{Name: "child", Mode: agentsv1.AgentMode_AGENT_MODE_SUBAGENT}
	if _, err := pullAgentInto(context.Background(), nil, t.TempDir(), agent, true); err == nil || !strings.Contains(err.Error(), "primary parent") {
		t.Fatalf("pullAgentInto() error = %v, want parent hint", err)
	}
}

func TestPullTreatsRemoteNameAsOpaqueWhenDirIsExplicit(t *testing.T) {
	agent := &agentsv1.AgentDefinition{
		Id: "agent-1", Name: "team/support", Model: "model", SystemPrompt: "help",
		Mode: agentsv1.AgentMode_AGENT_MODE_PRIMARY,
	}
	agentsHandler := &pullGraphAgentsHandler{agents: map[string]*agentsv1.AgentDefinition{"agent-1": agent}}
	functionsHandler := &pullGraphFunctionsHandler{}
	mux := http.NewServeMux()
	agentsPath, agentsHTTP := agentsconnect.NewAgentsServiceHandler(agentsHandler)
	functionsPath, functionsHTTP := functionsconnect.NewFunctionsServiceHandler(functionsHandler)
	mux.Handle(agentsPath, agentsHTTP)
	mux.Handle(functionsPath, functionsHTTP)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	target := t.TempDir()
	options := &connectionOptions{apiURL: server.URL, apiKey: "key"}
	cmd := newPullCmd(options)
	cmd.SetArgs([]string{"team/support", "--dir", target})
	cmd.SetOut(&strings.Builder{})
	cmd.SetErr(&strings.Builder{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("pull explicit directory error = %v", err)
	}
	project, err := agentproject.Load(target)
	if err != nil || project.Config.Name != "team/support" {
		t.Fatalf("pulled project = %+v error=%v", project, err)
	}
}

func TestSecureProjectPathRejectsSymlinkParent(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "skills")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := secureProjectPath(root, "skills", "billing", "SKILL.md"); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("secureProjectPath() error = %v, want symlink rejection", err)
	}
}

func TestPullAgentRejectsUnsafeInlineSkillName(t *testing.T) {
	t.Parallel()

	config, err := structpb.NewStruct(map[string]any{
		"skills": []any{map[string]any{
			"name":    "../../escape",
			"content": "unsafe",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	agent := &agentsv1.AgentDefinition{
		Name:         "safe-agent",
		Model:        "model",
		SystemPrompt: "instructions",
		Config:       config,
	}

	_, err = pullAgentInto(context.Background(), nil, t.TempDir(), agent, false)
	if err == nil || !strings.Contains(err.Error(), "skill name") {
		t.Fatalf("pullAgentInto() error = %v, want unsafe skill name rejection", err)
	}
}

type failingTriggerListHandler struct {
	agentsconnect.UnimplementedAgentsServiceHandler
}

func newPullAgentsTestServer(t *testing.T, handler agentsconnect.AgentsServiceHandler) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	path, connectHandler := agentsconnect.NewAgentsServiceHandler(handler)
	mux.Handle(path, connectHandler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func (failingTriggerListHandler) ListAgentTriggers(
	context.Context,
	*connect.Request[agentsv1.ListAgentTriggersRequest],
) (*connect.Response[agentsv1.ListAgentTriggersResponse], error) {
	return nil, connect.NewError(connect.CodeUnavailable, nil)
}

func TestPullAgentReturnsTriggerListError(t *testing.T) {
	t.Parallel()

	server := newPullAgentsTestServer(t, failingTriggerListHandler{})
	factory := client.New(client.Options{APIURL: server.URL, APIKey: "test-key"})
	agent := &agentsv1.AgentDefinition{
		Id:           "agent-1",
		Name:         "safe-agent",
		Model:        "model",
		SystemPrompt: "instructions",
		Config:       &structpb.Struct{},
	}

	target := t.TempDir()
	original := []byte("existing instructions\n")
	if err := os.WriteFile(filepath.Join(target, "instructions.md"), original, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := pullAgentInto(context.Background(), factory, target, agent, false)
	if err == nil || !strings.Contains(err.Error(), "server unavailable") {
		t.Fatalf("pullAgentInto() error = %v, want trigger list error", err)
	}
	got, readErr := os.ReadFile(filepath.Join(target, "instructions.md"))
	if readErr != nil || string(got) != string(original) {
		t.Fatalf("target changed after fetch failure: content=%q error=%v", got, readErr)
	}
	if _, statErr := os.Stat(filepath.Join(target, "agent.yaml")); !os.IsNotExist(statErr) {
		t.Fatalf("agent.yaml exists after fetch failure: %v", statErr)
	}
}
