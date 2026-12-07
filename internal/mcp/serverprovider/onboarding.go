package serverprovider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	tools "github.com/everstacklabs/everstack/internal/agents/runtime/tools"
	"github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/onboarding"
	"github.com/everstacklabs/everstack/internal/query"
	tracesquery "github.com/everstacklabs/everstack/internal/query/handlers/traces"
	"github.com/everstacklabs/everstack/internal/sandbox"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	"github.com/google/uuid"
)

type OnboardingReader interface {
	Progress(context.Context, string) (onboarding.Progress, error)
}
type WriteToolsResolver interface {
	MCPWriteToolsEnabled(context.Context, string) (bool, error)
}
type ModelService interface {
	ListModels(context.Context, *connect.Request[gatewaypb.ListModelsRequest]) (*connect.Response[gatewaypb.ListModelsResponse], error)
}

// These are the console's Connect handlers, not a sandbox manager. In particular,
// CreateSandbox retains billing, credits, machine policy and identity admission.
type SandboxService interface {
	CreateSandbox(context.Context, *connect.Request[agentspb.CreateSandboxRequest]) (*connect.Response[agentspb.CreateSandboxResponse], error)
	ListSandboxInstances(context.Context, *connect.Request[agentspb.ListSandboxInstancesRequest]) (*connect.Response[agentspb.ListSandboxInstancesResponse], error)
	ListSandboxMachines(context.Context, *connect.Request[agentspb.ListSandboxMachinesRequest]) (*connect.Response[agentspb.ListSandboxMachinesResponse], error)
	GetSandboxInstance(context.Context, *connect.Request[agentspb.GetSandboxInstanceRequest]) (*connect.Response[agentspb.GetSandboxInstanceResponse], error)
	StopSandbox(context.Context, *connect.Request[agentspb.StopSandboxRequest]) (*connect.Response[agentspb.StopSandboxResponse], error)
	ExecuteSandboxCommand(context.Context, string, string, time.Duration) (*sandbox.ExecResult, error)
}
type AgentService interface {
	CreateAgent(context.Context, *connect.Request[agentspb.CreateAgentRequest]) (*connect.Response[agentspb.CreateAgentResponse], error)
	CreateAgentTrigger(context.Context, *connect.Request[agentspb.CreateAgentTriggerRequest]) (*connect.Response[agentspb.CreateAgentTriggerResponse], error)
}
type TraceQuerier interface {
	Execute(context.Context, query.Query) (interface{}, error)
}

type toolPermission string

const (
	readPermission  toolPermission = "read"
	writePermission toolPermission = "write"
)

type onboardingTool struct {
	name, description string
	permission        toolPermission
	schema            map[string]interface{}
	execute           func(context.Context, map[string]interface{}) (interface{}, error)
}

func (t *onboardingTool) Name() string { return t.name }
func (t *onboardingTool) Definition() gw.ToolDefinition {
	return gw.ToolDefinition{Type: "function", Function: gw.ToolFunctionDef{Name: t.name, Description: t.description, Parameters: t.schema}}
}
func (t *onboardingTool) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	out, err := t.execute(ctx, args)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(out)
	return string(b), err
}
func (t *onboardingTool) allowed(ctx context.Context, writes bool) bool {
	surfaces := contextkeys.GetAPIKeySurfaces(ctx)
	if t.permission == writePermission {
		return contextkeys.GetAPIKeyID(ctx) != "" && surfaces == nil && writes
	}
	return apikey.Allowed(surfaces, apikey.SurfaceMCP)
}

func (p *Provider) writesAllowed(ctx context.Context, tenant string, settings map[string]bool, settingsErr error) bool {
	if contextkeys.GetAPIKeyID(ctx) == "" || contextkeys.GetAPIKeySurfaces(ctx) != nil || settingsErr != nil {
		return false
	}
	// Unlike the legacy tools, new write tools must never fail open.
	if enabled, ok := settings["mcp_write_tools_enabled"]; ok {
		return enabled
	}
	if p.d.WriteTools != nil {
		enabled, err := p.d.WriteTools.MCPWriteToolsEnabled(ctx, tenant)
		return err == nil && enabled
	}
	// Non-persistent embedders still need positive evidence that the tenant is new.
	if p.d.Onboarding == nil || p.d.AgentsDB != nil {
		return false
	}
	progress, err := p.d.Onboarding.Progress(ctx, tenant)
	if err != nil {
		return false
	}
	for _, m := range progress.Milestones {
		if m.ID == onboarding.AgentConnected && m.Backfilled {
			return false
		}
	}
	return true
}

type writeBucket struct {
	tokens float64
	at     time.Time
}

func (p *Provider) allowWrite(ctx context.Context, tenant string) bool {
	key := tenant + ":" + contextkeys.GetAPIKeyID(ctx)
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	now := p.now()
	// Bound memory by evicting buckets that have fully replenished.
	for k, b := range p.writeBuckets {
		if now.Sub(b.at) >= time.Minute {
			delete(p.writeBuckets, k)
		}
	}
	b, exists := p.writeBuckets[key]
	if !exists {
		b = writeBucket{tokens: 30, at: now}
	}
	b.tokens = math.Min(30, b.tokens+now.Sub(b.at).Seconds()*0.5)
	b.at = now
	allowed := b.tokens >= 1
	if allowed {
		b.tokens--
	}
	p.writeBuckets[key] = b
	return allowed
}

func (p *Provider) baseURL(ctx context.Context) (string, error) {
	base := strings.TrimRight(p.d.PublicBaseURL, "/")
	if base == "" {
		base = contextkeys.RequestBaseURL(ctx)
	}
	if base == "" {
		return "", errors.New("public base URL unavailable")
	}
	return base, nil
}
func stringArg(args map[string]interface{}, name string, required bool) (string, error) {
	v, exists := args[name]
	if !exists && !required {
		return "", nil
	}
	s, ok := v.(string)
	if !ok || (required && strings.TrimSpace(s) == "") {
		return "", fmt.Errorf("%s is required and must be a string", name)
	}
	return s, nil
}
func intArg(args map[string]interface{}, name string, fallback, max int) (int, error) {
	v, ok := args[name]
	if !ok {
		return fallback, nil
	}
	f, ok := v.(float64)
	if !ok || math.IsNaN(f) || f < 1 || f > float64(max) || math.Trunc(f) != f {
		return 0, fmt.Errorf("%s must be an integer between 1 and %d", name, max)
	}
	return int(f), nil
}

var stringProperty = map[string]interface{}{"type": "string"}

func (p *Provider) onboardingHandlers(tenant string) []tools.SyntheticToolHandler {
	var hs []tools.SyntheticToolHandler
	add := func(name, desc string, perm toolPermission, props map[string]interface{}, fn func(context.Context, map[string]interface{}) (interface{}, error), required ...string) {
		schema := objectSchema(props, required...)
		schema["additionalProperties"] = false
		hs = append(hs, &onboardingTool{name: name, description: desc, permission: perm, schema: schema, execute: fn})
	}
	if p.d.Models != nil {
		add("everstack_setup", "Read gateway URLs, environment variables and SDK setup snippets. Never returns credentials.", readPermission, nil, p.setup)
		add("everstack_models", "Read models this tenant's gateway can currently route.", readPermission, nil, func(ctx context.Context, _ map[string]interface{}) (interface{}, error) { return p.models(ctx) })
	}
	if p.d.Onboarding != nil {
		add("everstack_check", "Read onboarding milestones and the next step for this tenant.", readPermission, nil, func(ctx context.Context, _ map[string]interface{}) (interface{}, error) { return p.check(ctx, tenant) })
	}
	if p.d.Sandboxes != nil {
		add("sandbox_create", "Create a sandbox (billable compute), with 30 minute idle retention and at most three active MCP sandboxes.", writePermission, map[string]interface{}{"size": stringProperty}, func(ctx context.Context, a map[string]interface{}) (interface{}, error) {
			return p.createSandbox(ctx, tenant, a)
		})
		add("sandbox_list", "Read this tenant's sandboxes.", readPermission, nil, func(ctx context.Context, _ map[string]interface{}) (interface{}, error) {
			return p.listSandboxes(ctx, tenant)
		})
		add("sandbox_exec", "Run a shell command in this tenant's sandbox. Output is capped at 16 KB per stream.", writePermission, map[string]interface{}{"sandbox_id": stringProperty, "command": stringProperty, "timeout_seconds": map[string]interface{}{"type": "integer", "minimum": 1, "maximum": 120}}, func(ctx context.Context, a map[string]interface{}) (interface{}, error) {
			id, err := stringArg(a, "sandbox_id", true)
			if err != nil {
				return nil, err
			}
			command, err := stringArg(a, "command", true)
			if err != nil {
				return nil, err
			}
			timeout, err := intArg(a, "timeout_seconds", 60, 120)
			if err != nil {
				return nil, err
			}
			inst, err := p.ownedSandbox(ctx, tenant, id)
			if err != nil {
				return nil, err
			}
			execCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
			defer cancel()
			res, err := p.d.Sandboxes.ExecuteSandboxCommand(execCtx, inst.Id, command, time.Duration(timeout)*time.Second)
			if err != nil {
				return nil, err
			}
			return map[string]interface{}{"exit_code": res.ExitCode, "stdout": truncateOutput(res.Stdout), "stderr": truncateOutput(res.Stderr)}, nil
		}, "sandbox_id", "command")
		add("sandbox_stop", "Stop this tenant's sandbox to release running compute.", writePermission, map[string]interface{}{"sandbox_id": stringProperty}, func(ctx context.Context, a map[string]interface{}) (interface{}, error) {
			id, err := stringArg(a, "sandbox_id", true)
			if err != nil {
				return nil, err
			}
			inst, err := p.ownedSandbox(ctx, tenant, id)
			if err != nil {
				return nil, err
			}
			res, err := p.d.Sandboxes.StopSandbox(ctx, connect.NewRequest(&agentspb.StopSandboxRequest{SandboxId: inst.Id}))
			if err != nil {
				return nil, err
			}
			return map[string]interface{}{"success": res.Msg.Success}, nil
		}, "sandbox_id")
	}
	if p.d.AgentCommands != nil {
		add("agent_create", "Create an agent in this tenant.", writePermission, map[string]interface{}{"name": stringProperty, "system_prompt": stringProperty, "model": stringProperty}, func(ctx context.Context, a map[string]interface{}) (interface{}, error) {
			name, err := stringArg(a, "name", true)
			if err != nil {
				return nil, err
			}
			prompt, err := stringArg(a, "system_prompt", true)
			if err != nil {
				return nil, err
			}
			model, err := stringArg(a, "model", false)
			if err != nil {
				return nil, err
			}
			if model == "" {
				models, e := p.models(ctx)
				if e != nil {
					return nil, e
				}
				if len(models) == 0 {
					return nil, errors.New("no routable models configured")
				}
				model = models[0]
			}
			res, err := p.d.AgentCommands.CreateAgent(ctx, connect.NewRequest(&agentspb.CreateAgentRequest{TenantId: tenant, Name: name, SystemPrompt: &prompt, Model: model}))
			if err != nil {
				return nil, err
			}
			return map[string]string{"id": res.Msg.GetAgent().GetId(), "name": res.Msg.GetAgent().GetName()}, nil
		}, "name", "system_prompt")
		add("trigger_create_webhook", "Create a webhook trigger for an agent owned by this tenant and return its full URL.", writePermission, map[string]interface{}{"agent_id": stringProperty}, func(ctx context.Context, a map[string]interface{}) (interface{}, error) {
			id, err := stringArg(a, "agent_id", true)
			if err != nil {
				return nil, err
			}
			base, err := p.baseURL(ctx)
			if err != nil {
				return nil, err
			}
			// CreateAgentTrigger resolves requireOwnedAgent before creating the trigger.
			res, err := p.d.AgentCommands.CreateAgentTrigger(ctx, connect.NewRequest(&agentspb.CreateAgentTriggerRequest{TenantId: tenant, AgentId: id, Name: "MCP webhook " + uuid.NewString(), TriggerType: "webhook"}))
			if err != nil {
				return nil, err
			}
			url := base + res.Msg.GetWebhookUrl()
			// The HMAC key is the hex SHA-256 of the secret (trigger.WebhookSigningKey).
			// Sign exactly the raw body bytes sent with --data-binary.
			curl := "body='{}'\nkey=$(printf '%s' \"$EVERSTACK_WEBHOOK_SECRET\" | openssl dgst -sha256 -hex | sed 's/^.* //')\nsignature=$(printf '%s' \"$body\" | openssl dgst -sha256 -hmac \"$key\" -hex | sed 's/^.* //')\ncurl -X POST " + "'" + strings.ReplaceAll(url, "'", "'\"'\"'") + "'" + " -H 'Content-Type: application/json' -H \"X-Webhook-Signature: sha256=$signature\" --data-binary \"$body\""
			return map[string]interface{}{
				"id": res.Msg.GetTrigger().GetId(), "webhook_url": url,
				"webhook_secret": res.Msg.GetWebhookSecret(),
				"signing":        map[string]string{"header": "X-Webhook-Signature", "format": "sha256=<hex HMAC-SHA256 of the raw body, keyed with the hex SHA-256 of the secret>", "curl": curl},
			}, nil
		}, "agent_id")
	}
	if p.d.Traces != nil {
		add("traces_recent", "Read recent trace metadata only, never prompts, responses, events or arbitrary attributes.", readPermission, map[string]interface{}{"limit": map[string]interface{}{"type": "integer", "minimum": 1, "maximum": 20}}, func(ctx context.Context, a map[string]interface{}) (interface{}, error) {
			limit, err := intArg(a, "limit", 5, 20)
			if err != nil {
				return nil, err
			}
			q := tracesquery.NewListTracesQuery(tenant, time.Now().Add(-24*time.Hour), time.Time{}, "", "", "", "", "", "")
			q.Limit = limit
			result, err := p.d.Traces.Execute(ctx, q)
			if err != nil {
				return nil, err
			}
			if response, ok := result.(*query.Response); ok {
				result = response.Data
			}
			rows, ok := result.([]query.TraceReadModel)
			if !ok {
				return nil, errors.New("invalid traces response")
			}
			out := make([]traceMetadata, 0, len(rows))
			for _, r := range rows {
				if r.TenantID != "" && r.TenantID != tenant {
					continue
				}
				if len(out) >= limit {
					break
				}
				model := r.ServedModel
				if model == "" {
					model = r.LLMModel
				}
				if model == "" {
					model = r.RequestedModel
				}
				name := r.TraceNameAttr
				if name == "" {
					name = r.RootSpanName
				}
				status := r.RootStatus
				if r.ErrorCount > 0 {
					status = "Error"
				}
				out = append(out, traceMetadata{r.TraceID, name, r.StartTime, float64(r.TotalDuration) / 1e6, status, r.SpanCount, model, r.InputTokens, r.OutputTokens})
			}
			return out, nil
		})
	}
	return hs
}

// Explicit output allowlist. Never marshal the trace read model or its maps.
type traceMetadata struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	StartTime    time.Time `json:"start_time"`
	DurationMS   float64   `json:"duration_ms"`
	Status       string    `json:"status"`
	SpanCount    uint64    `json:"span_count"`
	Model        string    `json:"model"`
	InputTokens  int64     `json:"input_tokens"`
	OutputTokens int64     `json:"output_tokens"`
}

func truncateOutput(s string) string {
	if len(s) > 16*1024 {
		s = s[:16*1024]
	}
	// The backend cap may cut mid-character; drop at most one partial rune.
	for i := 0; i < utf8.UTFMax && len(s) > 0 && !utf8.ValidString(s); i++ {
		s = s[:len(s)-1]
	}
	return s
}
func (p *Provider) models(ctx context.Context) ([]string, error) {
	if p.d.Models == nil {
		return nil, errors.New("models service unavailable")
	}
	res, err := p.d.Models.ListModels(ctx, connect.NewRequest(&gatewaypb.ListModelsRequest{}))
	if err != nil {
		return nil, err
	}
	out := []string{}
	seen := map[string]bool{}
	for _, provider := range res.Msg.Providers {
		for _, id := range provider.Models {
			if id != "" && !seen[id] {
				out = append(out, id)
				seen[id] = true
			}
		}
	}
	return out, nil
}
func (p *Provider) setup(ctx context.Context, _ map[string]interface{}) (interface{}, error) {
	base, err := p.baseURL(ctx)
	if err != nil {
		return nil, err
	}
	models, err := p.models(ctx)
	if err != nil {
		return nil, err
	}
	if len(models) == 0 {
		return nil, errors.New("no routable models configured")
	}
	model := models[0]
	return map[string]interface{}{
		"base_url": base, "openai_base_url": base + "/v1", "default_model": model, "docs": "https://docs.everstack.ai/llms.txt",
		"env": map[string]string{"EVERSTACK_API_KEY": "${EVERSTACK_API_KEY}", "EVERSTACK_BASE_URL": base},
		"snippets": map[string]interface{}{
			"python": map[string]string{"install": "pip install everstack", "client": "from everstack import Everstack\nclient = Everstack()", "openai": "import os\nfrom openai import OpenAI\nclient = OpenAI(api_key=os.environ[\"EVERSTACK_API_KEY\"], base_url=os.environ[\"EVERSTACK_BASE_URL\"] + \"/v1\")"},
			"node":   map[string]string{"install": "npm install @everstack/node", "client": "import Everstack from \"@everstack/node\";\nconst client = new Everstack();", "openai": "import OpenAI from \"openai\";\nconst client = new OpenAI({ apiKey: process.env.EVERSTACK_API_KEY, baseURL: process.env.EVERSTACK_BASE_URL + \"/v1\" });"}},
		"otel_env": map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": base, "OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf", "OTEL_EXPORTER_OTLP_HEADERS": "x-everstack-api-key=${EVERSTACK_API_KEY}"}}, nil
}
func (p *Provider) check(ctx context.Context, tenant string) (interface{}, error) {
	progress, err := p.d.Onboarding.Progress(ctx, tenant)
	if err != nil {
		return nil, err
	}
	type milestone struct {
		ID         string    `json:"id"`
		FirstAt    time.Time `json:"first_at"`
		Backfilled bool      `json:"backfilled"`
	}
	marks := []milestone{}
	done := map[string]bool{}
	for _, m := range progress.Milestones {
		marks = append(marks, milestone{m.ID, m.FirstAt, m.Backfilled})
		done[m.ID] = true
	}
	hints := map[string]string{
		"agent_connected": "Connect this agent to Everstack over MCP.", "r1": "Send a successful model request from the console playground.", "r2": "Send a successful model request using an Everstack API key.", "r3": "Add your provider key in the console.",
		"t1": "Send an instrumented trace to the gateway OTLP endpoint.", "t2": "Open a trace in the console.", "t3": "Create an alert in the console.", "s1": "Create a sandbox with sandbox_create.", "s2": "Run a command using sandbox_exec.", "s3": "Open the sandbox terminal in the console.", "a1": "Create an agent using agent_create.", "a2": "Run the agent using run_agent.", "a3": "Call an agent webhook with X-Webhook-Signature (use the signing example trigger_create_webhook returns, keyed with the hex SHA-256 of the webhook secret) and confirm its execution succeeds."}
	var next interface{}
	for _, step := range progress.Steps {
		if !done[step] {
			next = map[string]string{"id": step, "instruction": hints[step]}
			break
		}
	}
	return map[string]interface{}{"steps": progress.Steps, "milestones": marks, "next": next}, nil
}

func (p *Provider) ownedSandbox(ctx context.Context, tenant, id string) (*agentspb.SandboxInstance, error) {
	res, err := p.d.Sandboxes.GetSandboxInstance(ctx, connect.NewRequest(&agentspb.GetSandboxInstanceRequest{TenantId: tenant, SandboxId: id}))
	if err != nil {
		if connect.CodeOf(err) == connect.CodeNotFound {
			return nil, errors.New("sandbox not found")
		}
		return nil, err
	}
	inst := res.Msg.GetInstance()
	if inst == nil || inst.TenantId != tenant {
		return nil, errors.New("sandbox not found")
	}
	return inst, nil
}
func (p *Provider) listSandboxes(ctx context.Context, tenant string) (interface{}, error) {
	// Page the console service. Return a compact view, never config/env secrets.
	out := []map[string]interface{}{}
	limit := int32(100)
	for offset := int32(0); ; offset += limit {
		res, err := p.d.Sandboxes.ListSandboxInstances(ctx, connect.NewRequest(&agentspb.ListSandboxInstancesRequest{TenantId: tenant, Limit: &limit, Offset: &offset}))
		if err != nil {
			return nil, err
		}
		for _, inst := range res.Msg.Instances {
			if inst.TenantId == tenant {
				out = append(out, map[string]interface{}{"id": inst.Id, "name": inst.Name, "status": inst.Status.String(), "state": inst.State})
			}
		}
		if len(res.Msg.Instances) < int(limit) || offset+limit >= res.Msg.Total {
			break
		}
	}
	return out, nil
}
func (p *Provider) createSandbox(ctx context.Context, tenant string, args map[string]interface{}) (interface{}, error) {
	size, err := stringArg(args, "size", false)
	if err != nil {
		return nil, err
	}
	req := &agentspb.CreateSandboxRequest{TenantId: tenant, IdleRetentionSeconds: 1800, Labels: map[string]string{"everstack.created_by": "mcp"}}
	if size != "" {
		machines, e := p.d.Sandboxes.ListSandboxMachines(ctx, connect.NewRequest(&agentspb.ListSandboxMachinesRequest{}))
		if e != nil {
			return nil, e
		}
		found := false
		for _, class := range machines.Msg.Machines {
			for _, s := range class.Sizes {
				if s.Id == size {
					found = true
					req.MachineClass = class.Id
					req.CpuLimit = s.CpuLimit
					req.MemoryMb = s.MemoryMb
					req.DiskMb = s.DiskMb
				}
			}
		}
		if !found {
			return nil, errors.New("size is not an allowed sandbox machine size")
		}
	}
	// Serialize count + admission per tenant. The process lock comes first so a
	// burst from one tenant holds at most one pooled connection per replica while
	// waiting; the PostgreSQL advisory lock then serializes across replicas.
	unlock := p.lockTenantCreate(tenant)
	defer unlock()
	if p.d.AgentsDB != nil {
		// CreateSandbox's sync path deliberately survives client cancellation.
		// Keep the advisory lock alive until that path has returned as well.
		lockCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		tx, e := p.d.AgentsDB.BeginTxx(lockCtx, nil)
		if e != nil {
			return nil, e
		}
		defer tx.Rollback()
		if _, e = tx.ExecContext(lockCtx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "mcp-sandbox-create:"+tenant); e != nil {
			return nil, e
		}
		// Include pending/transitioning reservations so concurrent creates cannot
		// exceed the cap while the lifecycle reconciler is still provisioning.
		var count int
		e = tx.GetContext(lockCtx, &count, `SELECT count(*) FROM sandbox_instances WHERE tenant_id=$1
   AND (labels->>'everstack.created_by'='mcp' OR config->'labels'->>'everstack.created_by'='mcp')
   AND COALESCE(NULLIF(lifecycle_state,''),status) NOT IN ('sleeping','stopped','archived','terminated','destroyed','failed','error')`, tenant)
		if e != nil {
			return nil, e
		}
		if count >= 3 {
			return nil, errors.New("MCP sandbox cap reached (3)")
		}
		return p.admitSandbox(ctx, req)
	}
	// In-memory embedders rely on the tenant lock above and explicit owner checks.
	limit := int32(100)
	count := 0
	for offset := int32(0); ; offset += limit {
		res, e := p.d.Sandboxes.ListSandboxInstances(ctx, connect.NewRequest(&agentspb.ListSandboxInstancesRequest{TenantId: tenant, Limit: &limit, Offset: &offset}))
		if e != nil {
			return nil, e
		}
		for _, inst := range res.Msg.Instances {
			if inst.TenantId != tenant || inst.Labels["everstack.created_by"] != "mcp" {
				continue
			}
			switch inst.Status {
			case agentspb.SandboxStatus_SANDBOX_STATUS_RUNNING, agentspb.SandboxStatus_SANDBOX_STATUS_PENDING:
				count++
			}
		}
		if len(res.Msg.Instances) < int(limit) || offset+limit >= res.Msg.Total {
			break
		}
	}
	if count >= 3 {
		return nil, errors.New("MCP sandbox cap reached (3)")
	}
	return p.admitSandbox(ctx, req)
}
func (p *Provider) admitSandbox(ctx context.Context, req *agentspb.CreateSandboxRequest) (interface{}, error) {
	res, err := p.d.Sandboxes.CreateSandbox(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return map[string]string{"id": res.Msg.Id, "status": res.Msg.Status, "name": res.Msg.Name}, nil
}

// Reference counts include waiters, so cleanup cannot create a second mutex
// while another create for the same tenant is waiting.
type tenantCreateLock struct {
	mu   sync.Mutex
	refs int
}

func (p *Provider) lockTenantCreate(tenant string) func() {
	p.createMu.Lock()
	lock := p.createLocks[tenant]
	if lock == nil {
		lock = &tenantCreateLock{}
		p.createLocks[tenant] = lock
	}
	lock.refs++
	p.createMu.Unlock()
	lock.mu.Lock()
	return func() {
		lock.mu.Unlock()
		p.createMu.Lock()
		lock.refs--
		if lock.refs == 0 {
			delete(p.createLocks, tenant)
		}
		p.createMu.Unlock()
	}
}
