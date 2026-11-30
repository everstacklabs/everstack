package toolloop

// The ownership gate, exercised the way the gateway handlers use it: a reply
// passes CanExecuteToolLoop before ExecuteToolLoop is allowed to run. The
// lookup here is scoped per tenant, like the DB one, and the executor counts
// what actually ran and for which tenant.

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/functions/executor"
	functioninvoker "github.com/everstacklabs/everstack/internal/functions/invoker"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	functionsquery "github.com/everstacklabs/everstack/internal/query/handlers/functions"
	"github.com/sirupsen/logrus"
)

const (
	gateTenantA = "a1111111-1111-4111-8111-111111111111"
	gateTenantB = "b1111111-1111-4111-8111-111111111111"
	// A marker that must never reach a log line.
	gateSecretArguments = `{"password":"hunter2-do-not-log"}`
)

// tenantLookup resolves a name only inside the tenant that registered it, as
// DBFunctionLookup does. widened is what a lookup that ever left the request
// tenant would return: a row under another tenant id.
type tenantLookup struct {
	byTenant map[string]map[string]*functionsquery.FunctionReadModel
	widened  map[string]*functionsquery.FunctionReadModel
	err      error
	asked    []string // tenant of every lookup
}

func (l *tenantLookup) GetFunctionByID(context.Context, string, string) (*functionsquery.FunctionReadModel, error) {
	return nil, sql.ErrNoRows
}

func (l *tenantLookup) GetFunctionByName(_ context.Context, name, tenant string) (*functionsquery.FunctionReadModel, error) {
	l.asked = append(l.asked, tenant)
	if l.err != nil {
		return nil, l.err
	}
	if fn := l.byTenant[tenant][name]; fn != nil {
		return fn, nil
	}
	if fn := l.widened[name]; fn != nil {
		return fn, nil
	}
	return nil, sql.ErrNoRows
}

func (l *tenantLookup) ListEnabledFunctionNames(context.Context, string) ([]string, error) {
	return nil, nil
}

// countingExecutor stands in for a function backend.
type countingExecutor struct {
	calls   int
	tenants []string
}

func (*countingExecutor) Mode() executor.ExecutionMode { return executor.ModeWebhook }
func (e *countingExecutor) Execute(_ context.Context, execCtx *executor.ExecutionContext, _ *executor.FunctionConfig, _ map[string]interface{}) (*executor.ToolResult, error) {
	e.calls++
	e.tenants = append(e.tenants, execCtx.TenantID)
	return &executor.ToolResult{Success: true, Content: map[string]interface{}{"ok": true}}, nil
}

func gateFunction(tenant, name string) *functionsquery.FunctionReadModel {
	return &functionsquery.FunctionReadModel{
		ID: "fn-" + name, TenantID: tenant, Name: name, Enabled: true, Mode: "webhook", TimeoutMs: 1000,
	}
}

func gateManager(lookup functioninvoker.FunctionLookup) (*LoopManager, *countingExecutor) {
	exec := &countingExecutor{}
	registry := executor.NewRegistry()
	registry.RegisterExecutor(exec)
	fnInvoker := functioninvoker.New(nil, registry, functioninvoker.Config{Lookup: lookup})
	return &LoopManager{enabled: true, invoker: fnInvoker, handler: NewHandler(fnInvoker, DefaultConfig())}, exec
}

func gateReply(names ...string) *gw.ChatCompletionResponse {
	resp := &gw.ChatCompletionResponse{Choices: []gw.Choice{{FinishReason: "tool_calls", Message: gw.Message{Role: gw.RoleAssistant}}}}
	for _, name := range names {
		resp.Choices[0].Message.ToolCalls = append(resp.Choices[0].Message.ToolCalls, gw.ToolCall{
			ID: "call_" + name, Type: "function",
			Function: gw.ToolCallFunction{Name: name, Arguments: gateSecretArguments},
		})
	}
	return resp
}

// gated is what a handler does with a reply: execute only past the gate.
func gated(m *LoopManager, tenant string, resp *gw.ChatCompletionResponse) []gw.Message {
	ctx := context.Background()
	if !m.CanExecuteToolLoop(ctx, tenant, resp) {
		return nil
	}
	msgs, _ := m.ExecuteToolLoop(ctx, &ExecutionContext{RequestID: "r", TenantID: tenant, CorrelationID: "r"}, resp)
	return msgs
}

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	l := logrus.StandardLogger()
	prevOut, prevLevel := l.Out, l.GetLevel()
	out := &bytes.Buffer{}
	l.SetOutput(out)
	l.SetLevel(logrus.DebugLevel)
	t.Cleanup(func() { l.SetOutput(prevOut); l.SetLevel(prevLevel) })
	return out
}

func TestOwnershipGateDecidesWhoRunsTheCalls(t *testing.T) {
	registry := func() *tenantLookup {
		return &tenantLookup{byTenant: map[string]map[string]*functionsquery.FunctionReadModel{
			gateTenantA: {
				"owned":    gateFunction(gateTenantA, "owned"),
				"owned_2":  gateFunction(gateTenantA, "owned_2"),
				"disabled": {ID: "fn-disabled", TenantID: gateTenantA, Name: "disabled", Mode: "webhook"},
			},
		}}
	}
	for _, tc := range []struct {
		name     string
		tenant   string
		calls    []string
		executed int
	}{
		// Every call is the client's. Nothing runs.
		{"all client-owned", gateTenantA, []string{"shell", "apply_patch"}, 0},
		// Every call is a registered function of the tenant.
		{"all gateway-owned", gateTenantA, []string{"owned", "owned_2"}, 2},
		// Mixed, in either order. Nothing runs, not even the owned call.
		{"mixed, owned first", gateTenantA, []string{"owned", "shell"}, 0},
		{"mixed, client first", gateTenantA, []string{"shell", "owned"}, 0},
		// Tenant A's function name in tenant B's request is tenant B's own
		// client tool: never resolved, never executed.
		{"another tenant's function", gateTenantB, []string{"owned"}, 0},
		{"disabled function", gateTenantA, []string{"disabled"}, 0},
		{"no tenant on the request", "", []string{"owned"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lookup := registry()
			m, exec := gateManager(lookup)
			resp := gateReply(tc.calls...)
			msgs := gated(m, tc.tenant, resp)

			if exec.calls != tc.executed {
				t.Fatalf("executed %d functions, want %d", exec.calls, tc.executed)
			}
			for _, tenant := range append(lookup.asked, exec.tenants...) {
				if tenant != tc.tenant {
					t.Fatalf("lookup or execution left the request tenant: %q", tenant)
				}
			}
			if tc.executed == 0 {
				if msgs != nil {
					t.Fatalf("a reply the client owns produced loop messages: %+v", msgs)
				}
				// The reply is untouched: the handler returns it as it is.
				if got := resp.Choices[0].Message.ToolCalls; len(got) != len(tc.calls) || resp.Choices[0].FinishReason != "tool_calls" {
					t.Fatalf("reply was altered: %+v", resp.Choices[0])
				}
				return
			}
			// Unchanged loop output: the assistant turn, then one result per call.
			if len(msgs) != 1+len(tc.calls) || msgs[0].Role != gw.RoleAssistant || len(msgs[0].ToolCalls) != len(tc.calls) {
				t.Fatalf("loop messages = %+v", msgs)
			}
			for i, name := range tc.calls {
				if msgs[i+1].Role != gw.RoleTool || msgs[i+1].ToolCallID != "call_"+name {
					t.Fatalf("message %d = %+v, want the result of %s", i+1, msgs[i+1], name)
				}
			}
		})
	}
}

// A client that declares a tool under the name of one of its tenant's enabled
// functions is asking the gateway to run it: that is how a registered function
// is used on the chat API, where the gateway offers no tools of its own. The
// same name under another tenant stays a client tool.
func TestOwnershipGateSameNameAsRegisteredFunction(t *testing.T) {
	lookup := &tenantLookup{byTenant: map[string]map[string]*functionsquery.FunctionReadModel{
		gateTenantA: {"get_weather": gateFunction(gateTenantA, "get_weather")},
	}}
	m, exec := gateManager(lookup)
	if msgs := gated(m, gateTenantA, gateReply("get_weather")); len(msgs) != 2 || exec.calls != 1 {
		t.Fatalf("the tenant's own function did not run: calls=%d msgs=%+v", exec.calls, msgs)
	}
	if msgs := gated(m, gateTenantB, gateReply("get_weather")); msgs != nil || exec.calls != 1 {
		t.Fatalf("another tenant's same-named tool ran server-side: calls=%d msgs=%+v", exec.calls, msgs)
	}
}

// A row under another tenant id is never the request tenant's, whatever the
// lookup returned: the gate refuses it and the call goes back to the client.
func TestOwnershipGateRefusesARowUnderAnotherTenant(t *testing.T) {
	lookup := &tenantLookup{widened: map[string]*functionsquery.FunctionReadModel{
		"owned": gateFunction("license-org", "owned"),
	}}
	m, exec := gateManager(lookup)
	resp := gateReply("owned")
	if msgs := gated(m, gateTenantA, resp); msgs != nil || exec.calls != 0 {
		t.Fatalf("ran a function registered under another tenant id: calls=%d msgs=%+v", exec.calls, msgs)
	}
	if got := resp.Choices[0].Message.ToolCalls; len(got) != 1 || got[0].Function.Name != "owned" {
		t.Fatalf("the call was not returned to the client as it came: %+v", got)
	}
}

// Ownership that cannot be determined is not ownership: nothing executes, the
// failure is logged at warn, and the log carries neither the call's arguments
// nor its name.
func TestOwnershipGateFailsSafeOnLookupError(t *testing.T) {
	logs := captureLogs(t)
	lookup := &tenantLookup{err: errors.New("connection refused")}
	m, exec := gateManager(lookup)

	if msgs := gated(m, gateTenantA, gateReply("owned", "shell")); msgs != nil || exec.calls != 0 {
		t.Fatalf("executed with ownership undetermined: calls=%d msgs=%+v", exec.calls, msgs)
	}
	if len(lookup.asked) != 1 {
		t.Fatalf("kept looking up after a failed lookup: %d lookups", len(lookup.asked))
	}
	out := logs.String()
	if !strings.Contains(out, "level=warning") || !strings.Contains(out, "function ownership lookup failed") {
		t.Fatalf("lookup failure was not logged at warn:\n%s", out)
	}
	for _, leaked := range []string{"hunter2", "password", "owned", "shell"} {
		if strings.Contains(strings.ReplaceAll(out, "function ownership lookup failed", ""), leaked) {
			t.Fatalf("log leaks %q:\n%s", leaked, out)
		}
	}
}

// A function the tenant never registered is the ordinary case for a client
// that runs its own tools. It is not a failure and must not warn on every
// reply.
func TestOwnershipGateDoesNotWarnForClientTools(t *testing.T) {
	logs := captureLogs(t)
	m, _ := gateManager(&tenantLookup{})
	if m.CanExecuteToolLoop(context.Background(), gateTenantA, gateReply("shell")) {
		t.Fatal("unregistered tool admitted")
	}
	if out := logs.String(); strings.Contains(out, "level=warning") || strings.Contains(out, "hunter2") {
		t.Fatalf("client tool call logged a warning or its arguments:\n%s", out)
	}
}

// Malformed arguments on an owned call are reported to the model, not to the
// log: the parse error quotes the arguments.
func TestToolCallArgumentsAreNotLogged(t *testing.T) {
	logs := captureLogs(t)
	lookup := &tenantLookup{byTenant: map[string]map[string]*functionsquery.FunctionReadModel{
		gateTenantA: {"owned": gateFunction(gateTenantA, "owned")},
	}}
	m, exec := gateManager(lookup)
	resp := gateReply("owned")
	resp.Choices[0].Message.ToolCalls[0].Function.Arguments = `{"password":"hunter2-do-not-log" oops`
	msgs := gated(m, gateTenantA, resp)
	if exec.calls != 0 || len(msgs) != 2 || msgs[1].Content[0].Text == nil || !strings.Contains(*msgs[1].Content[0].Text, "invalid arguments") {
		t.Fatalf("malformed arguments: calls=%d msgs=%+v", exec.calls, msgs)
	}
	if out := logs.String(); strings.Contains(out, "hunter2") {
		t.Fatalf("log leaks tool arguments:\n%s", out)
	}
}

// The gate compares tenant ids as the functions table does: a UUID spelled
// in upper case is the same tenant as the row's canonical one, and a
// different UUID never is.
func TestOwnershipGateComparesTenantUUIDsCanonically(t *testing.T) {
	fn := gateFunction(gateTenantA, "owned")
	if !ownedByTenant(fn, strings.ToUpper(gateTenantA)) {
		t.Fatal("the same tenant in another spelling was refused")
	}
	if ownedByTenant(fn, gateTenantB) {
		t.Fatal("another tenant's row was accepted")
	}
}
