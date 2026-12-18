package serverprovider

import (
	"connectrpc.com/connect"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/adk"
	"github.com/everstacklabs/everstack/internal/agents/trigger"
	"github.com/everstacklabs/everstack/internal/database"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/onboarding"
	"github.com/everstacklabs/everstack/internal/query"
	tracesquery "github.com/everstacklabs/everstack/internal/query/handlers/traces"
	"github.com/everstacklabs/everstack/internal/sandbox"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	"github.com/jmoiron/sqlx"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func names(p *Provider, tenantID string, t *testing.T) []string {
	t.Helper()
	tools, err := p.ListTools(contextkeys.WithAPIKeyID(context.Background(), "key-A"), tenantID)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	out := make([]string, len(tools))
	for i, tl := range tools {
		out[i] = tl.Name
	}
	return out
}

func TestListToolsRequiresTenant(t *testing.T) {
	p := New(Deps{})
	if _, err := p.ListTools(context.Background(), ""); err == nil {
		t.Fatal("expected error for empty tenant")
	}
}

func TestCallToolRequiresTenant(t *testing.T) {
	p := New(Deps{})
	if _, err := p.CallTool(context.Background(), "", "everstack_echo", nil); err == nil {
		t.Fatal("expected error for empty tenant")
	}
}

func TestBuiltinsPresentWithoutMemoryBackend(t *testing.T) {
	p := New(Deps{})
	got := names(p, "tenant-A", t)
	want := map[string]bool{"everstack_whoami": false, "everstack_echo": false}
	for _, n := range got {
		if _, ok := want[n]; ok {
			want[n] = true
		}
	}
	for n, seen := range want {
		if !seen {
			t.Errorf("missing builtin tool %q (got %v)", n, got)
		}
	}
	// No memory backend => memory tools must be absent.
	for _, n := range got {
		if strings.HasPrefix(n, "memory_") {
			t.Errorf("memory tool %q exposed without a backend", n)
		}
	}
}

func TestToolsCarryInputSchema(t *testing.T) {
	p := New(Deps{})
	tools, err := p.ListTools(context.Background(), "tenant-A")
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range tools {
		if tl.InputSchema == nil {
			t.Errorf("tool %q has nil input schema", tl.Name)
		}
		if tl.InputSchema["type"] != "object" {
			t.Errorf("tool %q schema type = %v, want object", tl.Name, tl.InputSchema["type"])
		}
	}
}

func TestWhoamiReturnsAuthenticatedTenant(t *testing.T) {
	p := New(Deps{})
	res, err := p.CallTool(context.Background(), "tenant-XYZ", "everstack_whoami", nil)
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if res.IsError || len(res.Content) == 0 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if !strings.Contains(res.Content[0].Text, "tenant-XYZ") {
		t.Errorf("whoami did not report the authenticated tenant: %s", res.Content[0].Text)
	}
}

func TestEchoRoundTrips(t *testing.T) {
	p := New(Deps{})
	res, err := p.CallTool(context.Background(), "tenant-A", "everstack_echo", map[string]interface{}{"message": "ping"})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if len(res.Content) == 0 || res.Content[0].Text != "ping" {
		t.Errorf("echo = %+v, want 'ping'", res.Content)
	}
}

func TestUnknownToolErrors(t *testing.T) {
	p := New(Deps{})
	if _, err := p.CallTool(context.Background(), "tenant-A", "does_not_exist", nil); err == nil {
		t.Fatal("expected error for unknown tool")
	}
}

func TestRestrictedContextCannotListOrCallADK(t *testing.T) {
	p := New(Deps{ADK: &adk.Runtime{}})
	for _, surfaces := range [][]string{nil, {}, {"mcp"}, {"inference", "mcp", "telemetry", "a2a"}} {
		ctx := contextkeys.WithAPIKeySurfaces(context.Background(), surfaces)
		tools, err := p.ListTools(ctx, "tenant")
		if err != nil {
			t.Fatal(err)
		}
		seen := false
		for _, tool := range tools {
			if tool.Name == "run_adk_agent" {
				seen = true
			}
		}
		if seen != (surfaces == nil) {
			t.Fatal("list restriction missing")
		}
		_, err = p.CallTool(ctx, "tenant", "run_adk_agent", nil)
		expected := "unknown tool: run_adk_agent"
		if surfaces == nil {
			expected = "agent_code is required"
		}
		if err == nil || err.Error() != expected {
			t.Fatalf("ADK restriction=%v: %v", surfaces != nil, err)
		}
	}
}

type onboardingFake struct {
	existing bool
	err      error
}

func (f onboardingFake) Progress(_ context.Context, tenant string) (onboarding.Progress, error) {
	if tenant != "tenant-A" {
		return onboarding.Progress{}, errors.New("wrong tenant")
	}
	return onboarding.Progress{Steps: []string{"agent_connected", "r1", "s1"}, Milestones: []onboarding.Milestone{{ID: "agent_connected", FirstAt: time.Unix(100, 0).UTC(), Backfilled: f.existing}}}, f.err
}

type settingsFake struct {
	settings map[string]bool
	err      error
}

func (f settingsFake) ToolSettings(context.Context, string) (map[string]bool, error) {
	return f.settings, f.err
}

type onboardingBackend struct {
	t                 *testing.T
	mu                sync.Mutex
	instances         []*agentspb.SandboxInstance
	created           *agentspb.CreateSandboxRequest
	agent             *agentspb.CreateAgentRequest
	trigger           *agentspb.CreateAgentTriggerRequest
	executed, stopped string
	serviceErr        error
	limit             int
}

func (f *onboardingBackend) tenant(ctx context.Context) {
	f.t.Helper()
	if contextkeys.GetTenantID(ctx) != "tenant-A" || database.TenantSchemaFromContext(ctx) != "tenant-A" {
		f.t.Fatalf("service missing tenant: %v", contextkeys.GetTenantID(ctx))
	}
}
func (f *onboardingBackend) ListModels(ctx context.Context, _ *connect.Request[gatewaypb.ListModelsRequest]) (*connect.Response[gatewaypb.ListModelsResponse], error) {
	f.tenant(ctx)
	return connect.NewResponse(&gatewaypb.ListModelsResponse{Providers: []*gatewaypb.ProviderModels{{Provider: "test", Models: []string{"routable-model"}}}}), nil
}
func (f *onboardingBackend) ListSandboxMachines(ctx context.Context, _ *connect.Request[agentspb.ListSandboxMachinesRequest]) (*connect.Response[agentspb.ListSandboxMachinesResponse], error) {
	f.tenant(ctx)
	return connect.NewResponse(&agentspb.ListSandboxMachinesResponse{Machines: []*agentspb.SandboxMachineClass{{Id: "linux-cpu", Sizes: []*agentspb.SandboxMachineSize{{Id: "small", CpuLimit: 1, MemoryMb: 1024, DiskMb: 1024}}}}}), nil
}
func (f *onboardingBackend) CreateSandbox(ctx context.Context, r *connect.Request[agentspb.CreateSandboxRequest]) (*connect.Response[agentspb.CreateSandboxResponse], error) {
	f.tenant(ctx)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.created = r.Msg
	if f.serviceErr != nil {
		return nil, f.serviceErr
	}
	id := fmt.Sprintf("sbx-%d", len(f.instances))
	f.instances = append(f.instances, &agentspb.SandboxInstance{Id: id, TenantId: "tenant-A", Labels: r.Msg.Labels, Status: agentspb.SandboxStatus_SANDBOX_STATUS_PENDING})
	return connect.NewResponse(&agentspb.CreateSandboxResponse{Id: id, Status: "pending"}), nil
}
func (f *onboardingBackend) ListSandboxInstances(ctx context.Context, r *connect.Request[agentspb.ListSandboxInstancesRequest]) (*connect.Response[agentspb.ListSandboxInstancesResponse], error) {
	f.tenant(ctx)
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Msg.TenantId != "tenant-A" {
		f.t.Fatal("wrong request tenant")
	}
	return connect.NewResponse(&agentspb.ListSandboxInstancesResponse{Instances: append([]*agentspb.SandboxInstance{}, f.instances...), Total: int32(len(f.instances))}), nil
}
func (f *onboardingBackend) GetSandboxInstance(ctx context.Context, r *connect.Request[agentspb.GetSandboxInstanceRequest]) (*connect.Response[agentspb.GetSandboxInstanceResponse], error) {
	f.tenant(ctx)
	owner := "tenant-A"
	if r.Msg.SandboxId == "foreign" {
		owner = "tenant-B"
	}
	if r.Msg.SandboxId == "missing" {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("sandbox not found"))
	}
	// Deliberately return another tenant's row to exercise the tool's own check.
	return connect.NewResponse(&agentspb.GetSandboxInstanceResponse{Instance: &agentspb.SandboxInstance{Id: r.Msg.SandboxId, TenantId: owner}}), nil
}
func (f *onboardingBackend) ExecuteSandboxCommand(ctx context.Context, id, command string, timeout time.Duration) (*sandbox.ExecResult, error) {
	f.tenant(ctx)
	f.executed = id
	if command != "echo hello" || timeout != 120*time.Second {
		f.t.Fatalf("exec args %s %v", command, timeout)
	}
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 120*time.Second {
		f.t.Fatal("missing timeout")
	}
	return &sandbox.ExecResult{ExitCode: 7, Stdout: strings.Repeat("x", 17000), Stderr: strings.Repeat("é", 17000)}, nil
}
func (f *onboardingBackend) StopSandbox(ctx context.Context, r *connect.Request[agentspb.StopSandboxRequest]) (*connect.Response[agentspb.StopSandboxResponse], error) {
	f.tenant(ctx)
	f.stopped = r.Msg.SandboxId
	return connect.NewResponse(&agentspb.StopSandboxResponse{Success: true}), nil
}
func (f *onboardingBackend) CreateAgent(ctx context.Context, r *connect.Request[agentspb.CreateAgentRequest]) (*connect.Response[agentspb.CreateAgentResponse], error) {
	f.tenant(ctx)
	f.agent = r.Msg
	return connect.NewResponse(&agentspb.CreateAgentResponse{Agent: &agentspb.AgentDefinition{Id: "agent-12345678", Name: r.Msg.Name}}), nil
}
func (f *onboardingBackend) CreateAgentTrigger(ctx context.Context, r *connect.Request[agentspb.CreateAgentTriggerRequest]) (*connect.Response[agentspb.CreateAgentTriggerResponse], error) {
	f.tenant(ctx)
	if r.Msg.AgentId == "foreign" || r.Msg.AgentId == "missing" {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("agent not found"))
	}
	f.trigger = r.Msg
	return connect.NewResponse(&agentspb.CreateAgentTriggerResponse{Trigger: &agentspb.AgentTrigger{Id: "trigger-id"}, WebhookUrl: "/v1/triggers/webhook/generated-path", WebhookSecret: "once-only-secret"}), nil
}
func (f *onboardingBackend) Execute(ctx context.Context, q query.Query) (interface{}, error) {
	f.tenant(ctx)
	tq := q.(*tracesquery.ListTracesQuery)
	f.limit = tq.Limit
	if tq.TenantID != "tenant-A" {
		f.t.Fatal("trace query tenant missing")
	}
	return &query.Response{Data: []query.TraceReadModel{{TraceID: "trace", TenantID: "tenant-A", StartTime: time.Unix(100, 0).UTC(), TotalDuration: 2500000, RootStatus: "Ok", RootSpanName: "request", SpanCount: 3, ServedModel: "routable-model", InputTokens: 4, OutputTokens: 5,
		TraceInput: "PROMPT SECRET", TraceOutput: "COMPLETION SECRET", Metadata: "EVENT SECRET", ModelParameters: "ATTRIBUTE SECRET", CustomAttrValues: map[string]string{"prompt": "SECRET"}}}}, nil
}
func newOnboardingProvider(t *testing.T) (*Provider, *onboardingBackend) {
	f := &onboardingBackend{t: t}
	return New(Deps{PublicBaseURL: "https://gateway.example", Onboarding: onboardingFake{}, Models: f, Sandboxes: f, AgentCommands: f, Traces: f}), f
}
func callJSON(t *testing.T, p *Provider, name string, args map[string]interface{}) interface{} {
	t.Helper()
	ctx := contextkeys.WithAPIKeyID(context.Background(), "key-A")
	result, err := p.CallTool(ctx, "tenant-A", name, args)
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError {
		t.Fatal(result)
	}
	var out interface{}
	if err := json.Unmarshal([]byte(result.Content[0].Text), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

var newWrites = []string{"sandbox_create", "sandbox_exec", "sandbox_stop", "agent_create", "trigger_create_webhook"}
var newReads = []string{"everstack_setup", "everstack_check", "everstack_models", "sandbox_list", "traces_recent"}

func TestOnboardingToolGates(t *testing.T) {
	for _, tc := range []struct {
		name            string
		surfaces        []string
		existing, optIn bool
		settingsErr     error
		reads, writes   bool
	}{
		{name: "unscoped", reads: true, writes: true},
		{name: "scoped MCP", surfaces: []string{"mcp"}, reads: true},
		{name: "bot", surfaces: []string{"inference", "mcp", "telemetry"}, reads: true},
		{name: "scoped without MCP", surfaces: []string{"inference"}},
		{name: "empty scoped", surfaces: []string{}},
		{name: "existing", existing: true, reads: true},
		{name: "existing opted in", existing: true, optIn: true, reads: true, writes: true},
		{name: "settings outage", settingsErr: errors.New("offline"), reads: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := newOnboardingProvider(t)
			p.d.Onboarding = onboardingFake{existing: tc.existing}
			if tc.optIn || tc.settingsErr != nil {
				p.d.ToolSettings = settingsFake{settings: map[string]bool{"mcp_write_tools_enabled": true}, err: tc.settingsErr}
			}
			ctx := contextkeys.WithAPIKeySurfaces(contextkeys.WithAPIKeyID(context.Background(), "key-A"), tc.surfaces)
			listed, err := p.ListTools(ctx, "tenant-A")
			if err != nil {
				t.Fatal(err)
			}
			seen := map[string]bool{}
			for _, tool := range listed {
				seen[tool.Name] = true
			}
			for _, name := range newReads {
				if seen[name] != tc.reads {
					t.Errorf("%s listed=%v", name, seen[name])
				}
			}
			for _, name := range newWrites {
				if seen[name] != tc.writes {
					t.Errorf("%s listed=%v", name, seen[name])
				}
				if !tc.writes {
					_, err := p.CallTool(ctx, "tenant-A", name, nil)
					if err == nil || err.Error() != "unknown tool: "+name {
						t.Errorf("%s gate: %v", name, err)
					}
				}
			}
			if !tc.reads {
				for _, name := range newReads {
					_, err := p.CallTool(ctx, "tenant-A", name, nil)
					if err == nil || err.Error() != "unknown tool: "+name {
						t.Errorf("%s gate: %v", name, err)
					}
				}
			}
		})
	}
}
func TestOnboardingToolsHappyPaths(t *testing.T) {
	p, f := newOnboardingProvider(t)
	setup := callJSON(t, p, "everstack_setup", nil).(map[string]interface{})
	if setup["base_url"] != "https://gateway.example" || setup["openai_base_url"] != "https://gateway.example/v1" || setup["default_model"] != "routable-model" {
		t.Fatal(setup)
	}
	b, _ := json.Marshal(setup)
	for _, want := range []string{"pip install everstack", "npm install @everstack/node", "Everstack()", "${EVERSTACK_API_KEY}", "http/protobuf"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("setup missing %s", want)
		}
	}
	if strings.Contains(string(b), "key-A") {
		t.Fatal("credential leaked")
	}
	if got := callJSON(t, p, "everstack_models", nil); !reflect.DeepEqual(got, []interface{}{"routable-model"}) {
		t.Fatal(got)
	}
	progress := callJSON(t, p, "everstack_check", nil).(map[string]interface{})
	if progress["next"].(map[string]interface{})["id"] != "r1" {
		t.Fatal(progress)
	}
	if got := progress["milestones"].([]interface{})[0].(map[string]interface{}); got["backfilled"] != false || got["first_at"] != "1970-01-01T00:01:40Z" {
		t.Fatal(got)
	}
	created := callJSON(t, p, "sandbox_create", map[string]interface{}{"size": "small", "tenant_id": "tenant-B"}).(map[string]interface{})
	if created["id"] != "sbx-0" {
		t.Fatal(created)
	}
	if f.created.TenantId != "tenant-A" || f.created.IdleRetentionSeconds != 1800 || f.created.CpuLimit != 1 || f.created.Labels["everstack.created_by"] != "mcp" {
		t.Fatal(f.created)
	}
	if listed := callJSON(t, p, "sandbox_list", nil).([]interface{}); len(listed) != 1 {
		t.Fatal(listed)
	}
	exec := callJSON(t, p, "sandbox_exec", map[string]interface{}{"sandbox_id": "sbx-0", "command": "echo hello", "timeout_seconds": float64(120)}).(map[string]interface{})
	if exec["exit_code"] != float64(7) || len(exec["stdout"].(string)) != 16384 || len(exec["stderr"].(string)) != 16384 || f.executed != "sbx-0" {
		t.Fatal("exec result invalid")
	}
	callJSON(t, p, "sandbox_stop", map[string]interface{}{"sandbox_id": "sbx-0"})
	if f.stopped != "sbx-0" {
		t.Fatal("not stopped")
	}
	agent := callJSON(t, p, "agent_create", map[string]interface{}{"name": "Example", "system_prompt": "Help", "tenant_id": "tenant-B"}).(map[string]interface{})
	if agent["name"] != "Example" || f.agent.TenantId != "tenant-A" || f.agent.Model != "routable-model" || f.agent.GetSystemPrompt() != "Help" {
		t.Fatal(agent)
	}
	trigger := callJSON(t, p, "trigger_create_webhook", map[string]interface{}{"agent_id": "agent-12345678"}).(map[string]interface{})
	if trigger["webhook_url"] != "https://gateway.example/v1/triggers/webhook/generated-path" || f.trigger.TenantId != "tenant-A" || f.trigger.TriggerType != "webhook" {
		t.Fatal(trigger)
	}
	traces := callJSON(t, p, "traces_recent", nil).([]interface{})
	if len(traces) != 1 || f.limit != 5 {
		t.Fatal(traces)
	}
	fields := traces[0].(map[string]interface{})
	want := []string{"id", "name", "start_time", "duration_ms", "status", "span_count", "model", "input_tokens", "output_tokens"}
	if len(fields) != len(want) {
		t.Fatal(fields)
	}
	for _, key := range want {
		if _, ok := fields[key]; !ok {
			t.Errorf("missing metadata %s", key)
		}
	}
	if fields["duration_ms"] != 2.5 || fields["input_tokens"] != float64(4) || fields["output_tokens"] != float64(5) {
		t.Fatal(fields)
	}
	encoded, _ := json.Marshal(fields)
	if strings.Contains(string(encoded), "SECRET") {
		t.Fatal("trace text leaked")
	}
	callJSON(t, p, "traces_recent", map[string]interface{}{"limit": float64(20)})
	if f.limit != 20 {
		t.Fatal(f.limit)
	}
}
func TestOnboardingCrossTenantIDsNotFound(t *testing.T) {
	for _, name := range []string{"sandbox_exec", "sandbox_stop", "trigger_create_webhook"} {
		t.Run(name, func(t *testing.T) {
			p, f := newOnboardingProvider(t)
			for _, id := range []string{"foreign", "missing"} {
				_, err := p.CallTool(contextkeys.WithAPIKeyID(context.Background(), "key-A"), "tenant-A", name, map[string]interface{}{"sandbox_id": id, "agent_id": id, "command": "echo hello"})
				if err == nil || !strings.Contains(err.Error(), "not found") {
					t.Fatalf("%s: %v", id, err)
				}
			}
			if f.executed != "" || f.stopped != "" || f.trigger != nil {
				t.Fatal("foreign resource was used")
			}
		})
	}
}
func TestMCPSandboxCapAndAdmission(t *testing.T) {
	p, f := newOnboardingProvider(t)
	// Neither console-created nor other-tenant sandboxes consume MCP slots.
	f.instances = []*agentspb.SandboxInstance{{TenantId: "tenant-A", Status: agentspb.SandboxStatus_SANDBOX_STATUS_STOPPED, Labels: map[string]string{"everstack.created_by": "mcp"}}, {TenantId: "tenant-A", Status: agentspb.SandboxStatus_SANDBOX_STATUS_RUNNING}, {TenantId: "tenant-B", Status: agentspb.SandboxStatus_SANDBOX_STATUS_RUNNING, Labels: map[string]string{"everstack.created_by": "mcp"}}}
	var wg sync.WaitGroup
	success := 0
	var mu sync.Mutex
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := p.CallTool(contextkeys.WithAPIKeyID(context.Background(), "key-A"), "tenant-A", "sandbox_create", nil)
			if err == nil {
				mu.Lock()
				success++
				mu.Unlock()
			} else if !strings.Contains(err.Error(), "cap reached") {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if success != 3 {
		t.Fatalf("created %d want 3", success)
	}
	f.instances = nil
	f.serviceErr = errors.New("insufficient credits")
	if _, err := p.CallTool(contextkeys.WithAPIKeyID(context.Background(), "key-A"), "tenant-A", "sandbox_create", nil); err == nil || err.Error() != "insufficient credits" {
		t.Fatalf("console admission error lost: %v", err)
	}
	f.created = nil
	if _, err := p.CallTool(contextkeys.WithAPIKeyID(context.Background(), "key-A"), "tenant-A", "sandbox_create", map[string]interface{}{"size": "arbitrary"}); err == nil || f.created != nil {
		t.Fatal("invalid size admitted")
	}
}
func TestWriteToolRateLimit(t *testing.T) {
	p, _ := newOnboardingProvider(t)
	now := time.Unix(100, 0)
	p.now = func() time.Time { return now }
	ctx := contextkeys.WithAPIKeyID(context.Background(), "key-A")
	for i := 0; i < 30; i++ {
		res, err := p.CallTool(ctx, "tenant-A", "agent_create", map[string]interface{}{"name": "x", "system_prompt": "y"})
		if err != nil || res.IsError {
			t.Fatalf("call %d: %v %+v", i, err, res)
		}
	}
	for _, name := range newWrites {
		res, err := p.CallTool(ctx, "tenant-A", name, nil)
		if err != nil || !res.IsError {
			t.Fatalf("limit for %s: %v %+v", name, err, res)
		}
	}
	callJSON(t, p, "everstack_models", nil)
	other := contextkeys.WithAPIKeyID(context.Background(), "key-B")
	res, err := p.CallTool(other, "tenant-A", "agent_create", map[string]interface{}{"name": "x", "system_prompt": "y"})
	if err != nil || res.IsError {
		t.Fatal("key buckets shared")
	}
	now = now.Add(2 * time.Second)
	res, err = p.CallTool(ctx, "tenant-A", "agent_create", map[string]interface{}{"name": "x", "system_prompt": "y"})
	if err != nil || res.IsError {
		t.Fatal("bucket did not refill")
	}
}
func TestOnboardingInvalidBounds(t *testing.T) {
	for _, tc := range []struct {
		name string
		args map[string]interface{}
	}{
		{"traces_recent", map[string]interface{}{"limit": float64(21)}}, {"traces_recent", map[string]interface{}{"limit": float64(1.5)}},
		{"sandbox_exec", map[string]interface{}{"sandbox_id": "owned", "command": "echo hello", "timeout_seconds": float64(121)}},
		{"sandbox_exec", map[string]interface{}{"sandbox_id": "owned", "command": "echo hello", "timeout_seconds": float64(0)}},
	} {
		p, _ := newOnboardingProvider(t)
		if _, err := p.CallTool(contextkeys.WithAPIKeyID(context.Background(), "key-A"), "tenant-A", tc.name, tc.args); err == nil {
			t.Fatalf("invalid arguments accepted: %v", tc)
		}
	}
}

func TestPersistentMCPSandboxAdmissionLockAndCap(t *testing.T) {
	for _, count := range []int{2, 3} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			p, f := newOnboardingProvider(t)
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			p.d.AgentsDB = sqlx.NewDb(db, "sqlmock")
			p.d.WriteTools = writesResolverFake{enabled: true}
			mock.ExpectBegin()
			mock.ExpectExec(`SELECT pg_advisory_xact_lock`).WithArgs("mcp-sandbox-create:tenant-A").WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectQuery(`SELECT count\(\*\) FROM sandbox_instances WHERE tenant_id=\$1.*NOT IN \('sleeping','stopped','archived','terminated','destroyed','failed','error'\)`).WithArgs("tenant-A").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(count))
			mock.ExpectRollback()
			_, err = p.CallTool(contextkeys.WithAPIKeyID(context.Background(), "key-A"), "tenant-A", "sandbox_create", nil)
			if count == 3 {
				if err == nil || !strings.Contains(err.Error(), "cap reached") || f.created != nil {
					t.Fatalf("cap bypassed: %v", err)
				}
			} else if err != nil || f.created == nil {
				t.Fatalf("admission failed: %v", err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

type writesResolverFake struct {
	enabled bool
	err     error
}

func (f writesResolverFake) MCPWriteToolsEnabled(context.Context, string) (bool, error) {
	return f.enabled, f.err
}
func TestWriteOptInFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name       string
		resolver   WriteToolsResolver
		settings   ToolSettingsResolver
		onboarding OnboardingReader
		allowed    bool
	}{
		{name: "new persisted", resolver: writesResolverFake{enabled: true}, allowed: true},
		{name: "existing persisted", resolver: writesResolverFake{}},
		{name: "history outage", resolver: writesResolverFake{enabled: true, err: errors.New("offline")}},
		{name: "missing history"},
		{name: "progress outage", onboarding: onboardingFake{err: errors.New("offline")}},
		{name: "explicit off", settings: settingsFake{settings: map[string]bool{"mcp_write_tools_enabled": false}}, onboarding: onboardingFake{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := newOnboardingProvider(t)
			p.d.WriteTools = tc.resolver
			p.d.ToolSettings = tc.settings
			p.d.Onboarding = tc.onboarding
			seen := false
			for _, name := range names(p, "tenant-A", t) {
				if name == "agent_create" {
					seen = true
				}
			}
			if seen != tc.allowed {
				t.Fatalf("listed=%v want %v", seen, tc.allowed)
			}
			if !tc.allowed {
				if _, err := p.CallTool(contextkeys.WithAPIKeyID(context.Background(), "key-A"), "tenant-A", "agent_create", nil); err == nil || err.Error() != "unknown tool: agent_create" {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestScopedKeysCanExecuteOnboardingReads(t *testing.T) {
	for _, surfaces := range [][]string{{"mcp"}, {"mcp", "inference", "telemetry"}} {
		p, _ := newOnboardingProvider(t)
		ctx := contextkeys.WithAPIKeySurfaces(context.Background(), surfaces)
		for _, name := range newReads {
			result, err := p.CallTool(ctx, "tenant-A", name, nil)
			if err != nil || result.IsError {
				t.Fatalf("read %s for %v: %v", name, surfaces, err)
			}
		}
	}
}

type transientSettings struct{ calls int }

func (f *transientSettings) ToolSettings(context.Context, string) (map[string]bool, error) {
	f.calls++
	if f.calls == 1 {
		return nil, errors.New("temporary settings outage")
	}
	return map[string]bool{"mcp_write_tools_enabled": true, "agent_create": false}, nil
}
func TestWriteToolsDoNotRetryPastSettingsFailure(t *testing.T) {
	p, f := newOnboardingProvider(t)
	p.d.ToolSettings = &transientSettings{}
	_, err := p.CallTool(contextkeys.WithAPIKeyID(context.Background(), "key-A"), "tenant-A", "agent_create", map[string]interface{}{"name": "x", "system_prompt": "y"})
	if err == nil || err.Error() != "unknown tool: agent_create" || f.agent != nil {
		t.Fatalf("write admitted after settings failure: %v", err)
	}
}

func TestWriteToolsRequireKeyID(t *testing.T) {
	p, f := newOnboardingProvider(t)
	p.d.WriteTools = writesResolverFake{enabled: true}
	ctx := context.Background()
	if p.writesAllowed(ctx, "tenant-A", map[string]bool{"mcp_write_tools_enabled": true}, nil) {
		t.Fatal("write gate accepted missing key ID")
	}
	if (&onboardingTool{permission: writePermission}).allowed(ctx, true) {
		t.Fatal("tool gate accepted missing key ID")
	}
	listed, err := p.ListTools(ctx, "tenant-A")
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range listed {
		for _, name := range newWrites {
			if tool.Name == name {
				t.Fatalf("listed write %s", name)
			}
		}
	}
	for _, name := range newWrites {
		if _, err := p.CallTool(ctx, "tenant-A", name, nil); err == nil || err.Error() != "unknown tool: "+name {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if f.created != nil || f.agent != nil || len(p.writeBuckets) != 0 {
		t.Fatal("missing ID spent token or executed write")
	}
}

func TestDisabledToolDoesNotSpendWriteToken(t *testing.T) {
	p, f := newOnboardingProvider(t)
	p.d.ToolSettings = settingsFake{settings: map[string]bool{"mcp_write_tools_enabled": true, "agent_create": false}}
	ctx := contextkeys.WithAPIKeyID(context.Background(), "key-A")
	for i := 0; i < 31; i++ {
		if _, err := p.CallTool(ctx, "tenant-A", "agent_create", nil); err == nil || !strings.Contains(err.Error(), "disabled") {
			t.Fatalf("disabled tool: %v", err)
		}
	}
	if len(p.writeBuckets) != 0 || f.agent != nil {
		t.Fatal("disabled calls consumed write tokens")
	}
	p.d.ToolSettings = settingsFake{settings: map[string]bool{"mcp_write_tools_enabled": true}}
	res, err := p.CallTool(ctx, "tenant-A", "agent_create", map[string]interface{}{"name": "x", "system_prompt": "y"})
	if err != nil || res.IsError || f.agent == nil {
		t.Fatalf("enabled call: %v %+v", err, res)
	}
}

func TestTenantCreateLocksAreIndependentAndCleaned(t *testing.T) {
	p := New(Deps{})
	unlock := p.lockTenantCreate("tenant-A")
	done := make(chan struct{})
	go func() { release := p.lockTenantCreate("tenant-B"); release(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		unlock()
		t.Fatal("unrelated tenants shared a process lock")
	}
	p.createMu.Lock()
	if len(p.createLocks) != 1 || p.createLocks["tenant-A"] == nil {
		t.Error("expected exactly one tenant lock")
	}
	p.createMu.Unlock()
	unlock()
	if len(p.createLocks) != 0 {
		t.Fatal("idle lock leaked")
	}
}

func TestPersistentCreateIsTenantScopedAndUsesDetachedContext(t *testing.T) {
	p, f := newOnboardingProvider(t)
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p.d.AgentsDB = sqlx.NewDb(db, "sqlmock")
	p.d.WriteTools = writesResolverFake{enabled: true}
	// Another tenant's in-flight create must not block this one.
	unlock := p.lockTenantCreate("tenant-B")
	defer unlock()
	mock.ExpectBegin()
	mock.ExpectExec(`SELECT pg_advisory_xact_lock`).WithArgs("mcp-sandbox-create:tenant-A").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT count\(\*\) FROM sandbox_instances`).WithArgs("tenant-A").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectRollback()
	ctx, cancel := context.WithCancel(contextkeys.WithAPIKeyID(context.Background(), "key-A"))
	cancel()
	done := make(chan error, 1)
	go func() { _, err := p.CallTool(ctx, "tenant-A", "sandbox_create", nil); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("create blocked on another tenant's lock")
	}
	if f.created == nil {
		t.Fatal("sandbox not created")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestWebhookSigningExample(t *testing.T) {
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl unavailable")
	}
	p, _ := newOnboardingProvider(t)
	result := callJSON(t, p, "trigger_create_webhook", map[string]interface{}{"agent_id": "agent-12345678"}).(map[string]interface{})
	if result["webhook_secret"] != "once-only-secret" {
		t.Fatal("one-time secret missing")
	}
	signing := result["signing"].(map[string]interface{})
	if signing["header"] != "X-Webhook-Signature" || signing["format"] != "sha256=<hex HMAC-SHA256 of the raw body, keyed with the hex SHA-256 of the secret>" {
		t.Fatal(signing)
	}
	// Execute the published example, replacing only curl with an argument recorder.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "curl"), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", signing["curl"].(string))
	cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "EVERSTACK_WEBHOOK_SECRET="+result["webhook_secret"].(string))
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("example: %v %s", err, output)
	}
	// Key exactly as the webhook handler verifies: on the stored secret hash.
	mac := hmac.New(sha256.New, []byte(trigger.WebhookSigningKey(result["webhook_secret"].(string))))
	mac.Write([]byte("{}"))
	want := "X-Webhook-Signature: sha256=" + hex.EncodeToString(mac.Sum(nil))
	if !strings.Contains(string(output), want+"\n--data-binary\n{}\n") || !strings.Contains(string(output), result["webhook_url"].(string)) {
		t.Fatalf("wrong signature/body: %s", output)
	}
}

type webhookProgress struct{}

func (webhookProgress) Progress(context.Context, string) (onboarding.Progress, error) {
	return onboarding.Progress{Steps: []string{"a3"}}, nil
}
func TestWebhookHintMentionsSigning(t *testing.T) {
	p, _ := newOnboardingProvider(t)
	p.d.Onboarding = webhookProgress{}
	result := callJSON(t, p, "everstack_check", nil).(map[string]interface{})
	hint := result["next"].(map[string]interface{})["instruction"].(string)
	if !strings.Contains(hint, "X-Webhook-Signature") || !strings.Contains(hint, "secret") {
		t.Fatal(hint)
	}
}

func TestMCPSandboxFallbackIgnoresStoppedAndError(t *testing.T) {
	p, f := newOnboardingProvider(t)
	// The service maps lifecycle state error to SANDBOX_STATUS_FAILED.
	for _, status := range []agentspb.SandboxStatus{agentspb.SandboxStatus_SANDBOX_STATUS_STOPPED, agentspb.SandboxStatus_SANDBOX_STATUS_FAILED} {
		for i := 0; i < 3; i++ {
			f.instances = append(f.instances, &agentspb.SandboxInstance{TenantId: "tenant-A", Status: status, Labels: map[string]string{"everstack.created_by": "mcp"}})
		}
	}
	callJSON(t, p, "sandbox_create", nil)
	if f.created == nil {
		t.Fatal("inactive sandboxes counted toward cap")
	}
}

func TestPersistentCreateWaitsOnSameTenantLock(t *testing.T) {
	p, _ := newOnboardingProvider(t)
	db, _, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p.d.AgentsDB = sqlx.NewDb(db, "sqlmock")
	p.d.WriteTools = writesResolverFake{enabled: true}
	unlock := p.lockTenantCreate("tenant-A")
	done := make(chan struct{})
	go func() {
		_, _ = p.CallTool(contextkeys.WithAPIKeyID(context.Background(), "key-A"), "tenant-A", "sandbox_create", nil)
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("same-tenant create did not wait for the process lock, so it would hold a pooled connection")
	case <-time.After(150 * time.Millisecond):
	}
	unlock()
	<-done
}

func TestTruncateOutputDropsPartialRune(t *testing.T) {
	cut := strings.Repeat("a", 16*1024-1) + "\xe2\x82" // backend cap split a 3-byte rune
	if got := truncateOutput(cut); !utf8.ValidString(got) || len(got) != 16*1024-1 {
		t.Fatalf("len=%d valid=%v", len(got), utf8.ValidString(got))
	}
	long := strings.Repeat("é", 10000)
	if got := truncateOutput(long); !utf8.ValidString(got) || len(got) > 16*1024 {
		t.Fatalf("len=%d valid=%v", len(got), utf8.ValidString(got))
	}
}
