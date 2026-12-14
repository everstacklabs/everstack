package invoker

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/functions/executor"
	"github.com/everstacklabs/everstack/internal/functions/isolation"
	"github.com/everstacklabs/everstack/internal/functions/isolation/envmanager"
	"github.com/everstacklabs/everstack/internal/functions/isolation/fnexec"
	functionsquery "github.com/everstacklabs/everstack/internal/query/handlers/functions"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

type fakeLookup struct {
	mu     sync.Mutex
	byID   map[string]*functionsquery.FunctionReadModel
	byName map[string]*functionsquery.FunctionReadModel
	// widened, when set, is returned for any name the tenant does not have:
	// what a lookup that ever left the request tenant would hand back.
	widened   *functionsquery.FunctionReadModel
	byIDErr   error
	byNameErr error
	byIDCalls int
}

func lookupKey(tenant, value string) string { return tenant + "\x00" + value }

func (f *fakeLookup) GetFunctionByID(_ context.Context, id, tenantID string) (*functionsquery.FunctionReadModel, error) {
	f.mu.Lock()
	f.byIDCalls++
	f.mu.Unlock()
	if f.byIDErr != nil {
		return nil, f.byIDErr
	}
	if fn := f.byID[lookupKey(tenantID, id)]; fn != nil {
		return fn, nil
	}
	return nil, sql.ErrNoRows
}

func (f *fakeLookup) GetFunctionByName(_ context.Context, name, tenantID string) (*functionsquery.FunctionReadModel, error) {
	if f.byNameErr != nil {
		return nil, f.byNameErr
	}
	if fn := f.byName[lookupKey(tenantID, name)]; fn != nil {
		return fn, nil
	}
	if f.widened != nil {
		return f.widened, nil
	}
	return nil, sql.ErrNoRows
}

type stringArgumentMatch func(string) bool

func (match stringArgumentMatch) Match(value driver.Value) bool {
	text, ok := value.(string)
	return ok && match(text)
}

func (f *fakeLookup) ListEnabledFunctionNames(context.Context, string) ([]string, error) {
	return nil, nil
}

type fakeExecutor struct {
	mode executor.ExecutionMode
	fn   func(context.Context, map[string]interface{}) (*executor.ToolResult, error)
}

type backendErrorExecer struct{ err error }

func (e backendErrorExecer) Exec(context.Context, fnexec.ExecCall) (*fnexec.ExecOutcome, error) {
	return nil, e.err
}

func (e backendErrorExecer) WriteFile(context.Context, string, []byte) error { return e.err }

type backendFailureExecutor struct{ err error }

func (e backendFailureExecutor) Mode() executor.ExecutionMode { return executor.ModeIsolated }

func (e backendFailureExecutor) Execute(ctx context.Context, _ *executor.ExecutionContext, _ *executor.FunctionConfig, _ map[string]interface{}) (*executor.ToolResult, error) {
	_, err := fnexec.DispatchWithOptions(ctx, backendErrorExecer{err: e.err}, "/tmp/function", fnexec.DispatchOptions{}, isolation.ExecutionRequest{
		Runtime: isolation.RuntimeNodeJS20, Code: "export default () => 1",
	})
	return nil, err
}

type timeoutExecutor struct {
	mode                  executor.ExecutionMode
	configTimeout         time.Duration
	executionTimeout      time.Duration
	webhookTimeout        time.Duration
	deadlineRemaining     time.Duration
	deadlineWasConfigured bool
}

func (e *timeoutExecutor) Mode() executor.ExecutionMode { return e.mode }
func (e *timeoutExecutor) Execute(ctx context.Context, execCtx *executor.ExecutionContext, config *executor.FunctionConfig, _ map[string]interface{}) (*executor.ToolResult, error) {
	e.configTimeout = time.Duration(config.TimeoutMs) * time.Millisecond
	e.executionTimeout = execCtx.Timeout
	e.webhookTimeout = time.Duration(config.WebhookTimeoutMs) * time.Millisecond
	deadline, ok := ctx.Deadline()
	e.deadlineWasConfigured = ok
	if ok {
		e.deadlineRemaining = time.Until(deadline)
	}
	return &executor.ToolResult{Success: true, Content: "done"}, nil
}

func (f *fakeExecutor) Mode() executor.ExecutionMode { return f.mode }
func (f *fakeExecutor) Execute(ctx context.Context, _ *executor.ExecutionContext, _ *executor.FunctionConfig, args map[string]interface{}) (*executor.ToolResult, error) {
	return f.fn(ctx, args)
}

func testFunction(id, tenant, name string, enabled bool) *functionsquery.FunctionReadModel {
	return &functionsquery.FunctionReadModel{
		ID: testUUID(id), TenantID: tenant, Name: name, Mode: string(executor.ModeWebhook),
		Enabled: enabled, TimeoutMs: 1000, MemoryMB: 512,
	}
}

func testUUID(value string) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(value)).String()
}

func newTestInvoker(lookup FunctionLookup, max int, exec executor.Executor) *Invoker {
	registry := executor.NewRegistry()
	if exec != nil {
		registry.RegisterExecutor(exec)
	}
	return New(nil, registry, Config{Lookup: lookup, MaxConcurrentPerTenant: max, TimeoutOverhead: 10 * time.Millisecond})
}

func TestInvokerTenantScopedLookup(t *testing.T) {
	lookup := &fakeLookup{
		byID: map[string]*functionsquery.FunctionReadModel{
			lookupKey("tenant-b", testUUID("fn-b")): testFunction("fn-b", "tenant-b", "shared", true),
		},
		byName: map[string]*functionsquery.FunctionReadModel{
			lookupKey("tenant-b", "shared"): testFunction("fn-b", "tenant-b", "shared", true),
		},
	}
	invoker := newTestInvoker(lookup, 0, &fakeExecutor{mode: executor.ModeWebhook, fn: func(context.Context, map[string]interface{}) (*executor.ToolResult, error) {
		return &executor.ToolResult{Success: true}, nil
	}})
	for _, req := range []Request{
		{TenantID: "tenant-a", FunctionID: testUUID("fn-b"), Source: SourceAPI, Arguments: map[string]interface{}{}},
		{TenantID: "tenant-a", FunctionName: "shared", Source: SourceAgent, Arguments: map[string]interface{}{}},
	} {
		if _, err := invoker.Invoke(context.Background(), req); !errors.Is(err, ErrFunctionNotFound) {
			t.Fatalf("Invoke() error = %v, want not found", err)
		}
	}
}

func TestInvokerRejectsDisabledAndLargeInput(t *testing.T) {
	disabled := testFunction("fn-disabled", "tenant-a", "disabled", false)
	enabled := testFunction("fn-enabled", "tenant-a", "enabled", true)
	lookup := &fakeLookup{byID: map[string]*functionsquery.FunctionReadModel{
		lookupKey("tenant-a", disabled.ID): disabled,
		lookupKey("tenant-a", enabled.ID):  enabled,
	}}
	var calls atomic.Int32
	invoker := newTestInvoker(lookup, 0, &fakeExecutor{mode: executor.ModeWebhook, fn: func(context.Context, map[string]interface{}) (*executor.ToolResult, error) {
		calls.Add(1)
		return &executor.ToolResult{Success: true}, nil
	}})
	if _, err := invoker.Invoke(context.Background(), Request{TenantID: "tenant-a", FunctionID: disabled.ID, Source: SourceAPI, Arguments: map[string]interface{}{}}); !errors.Is(err, ErrFunctionDisabled) {
		t.Fatalf("disabled error = %v", err)
	}
	large := make([]byte, MaxInputBytes+1)
	if _, err := invoker.Invoke(context.Background(), Request{TenantID: "tenant-a", FunctionID: enabled.ID, Source: SourceAPI, Arguments: large}); !errors.Is(err, ErrInputTooLarge) {
		t.Fatalf("large input error = %v", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("executor called %d times", calls.Load())
	}
}

func TestInvokerConcurrencyLimitAndRelease(t *testing.T) {
	fn := testFunction("fn", "tenant-a", "fn", true)
	lookup := &fakeLookup{byID: map[string]*functionsquery.FunctionReadModel{lookupKey("tenant-a", fn.ID): fn}}
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	invoker := newTestInvoker(lookup, 1, &fakeExecutor{mode: executor.ModeWebhook, fn: func(ctx context.Context, _ map[string]interface{}) (*executor.ToolResult, error) {
		entered <- struct{}{}
		select {
		case <-release:
			return &executor.ToolResult{Success: true, Content: "ok"}, nil
		case <-ctx.Done():
			return &executor.ToolResult{Success: false, Error: ctx.Err().Error()}, ctx.Err()
		}
	}})
	done := make(chan error, 1)
	go func() {
		_, err := invoker.Invoke(context.Background(), Request{TenantID: "tenant-a", FunctionID: fn.ID, Source: SourceAPI, Arguments: map[string]interface{}{}})
		done <- err
	}()
	<-entered
	if _, err := invoker.Invoke(context.Background(), Request{TenantID: "tenant-a", FunctionID: fn.ID, Source: SourceAPI, Arguments: map[string]interface{}{}}); !errors.Is(err, ErrTooManyConcurrent) {
		t.Fatalf("second call error = %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestInvokerReleasesSlotAfterErrorAndPanic(t *testing.T) {
	for _, tc := range []struct {
		name string
		fn   func(context.Context, map[string]interface{}) (*executor.ToolResult, error)
	}{
		{name: "error", fn: func(context.Context, map[string]interface{}) (*executor.ToolResult, error) {
			return nil, errors.New("boom")
		}},
		{name: "panic", fn: func(context.Context, map[string]interface{}) (*executor.ToolResult, error) {
			panic("boom")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := testFunction("fn", "tenant-a", "fn", true)
			lookup := &fakeLookup{byID: map[string]*functionsquery.FunctionReadModel{lookupKey("tenant-a", fn.ID): fn}}
			var calls atomic.Int32
			invoker := newTestInvoker(lookup, 1, &fakeExecutor{mode: executor.ModeWebhook, fn: func(ctx context.Context, args map[string]interface{}) (*executor.ToolResult, error) {
				if calls.Add(1) == 1 {
					return tc.fn(ctx, args)
				}
				return &executor.ToolResult{Success: true, Content: "ok"}, nil
			}})
			first, err := invoker.Invoke(context.Background(), Request{TenantID: "tenant-a", FunctionID: fn.ID, Source: SourceAPI, Arguments: map[string]interface{}{}})
			if err != nil || first == nil || first.ToolResult == nil || first.ToolResult.Success {
				t.Fatalf("first result = %+v, err = %v", first, err)
			}
			second, err := invoker.Invoke(context.Background(), Request{TenantID: "tenant-a", FunctionID: fn.ID, Source: SourceAPI, Arguments: map[string]interface{}{}})
			if err != nil || second == nil || !second.ToolResult.Success {
				t.Fatalf("second result = %+v, err = %v", second, err)
			}
		})
	}
}

func TestInvokerTimeoutBoundsCall(t *testing.T) {
	fn := testFunction("fn", "tenant-a", "fn", true)
	fn.TimeoutMs = 10
	lookup := &fakeLookup{byID: map[string]*functionsquery.FunctionReadModel{lookupKey("tenant-a", fn.ID): fn}}
	invoker := newTestInvoker(lookup, 1, &fakeExecutor{mode: executor.ModeWebhook, fn: func(ctx context.Context, _ map[string]interface{}) (*executor.ToolResult, error) {
		<-ctx.Done()
		return &executor.ToolResult{Success: false, Error: ctx.Err().Error(), ErrorType: "timeout"}, ctx.Err()
	}})
	started := time.Now()
	result, err := invoker.Invoke(context.Background(), Request{TenantID: "tenant-a", FunctionID: fn.ID, Source: SourceAPI, Arguments: map[string]interface{}{}})
	if err != nil || result == nil || result.ErrorType != "timeout" {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
	if elapsed := time.Since(started); elapsed > 500*time.Millisecond {
		t.Fatalf("call was not bounded: %v", elapsed)
	}
}

func TestInvokerUsesExplicitTimeoutAsSingleDeadline(t *testing.T) {
	for _, mode := range []executor.ExecutionMode{executor.ModeWebhook, executor.ModeProxy} {
		t.Run(string(mode), func(t *testing.T) {
			fn := testFunction("timeout-"+string(mode), "tenant-a", "fn", true)
			fn.Mode = string(mode)
			fn.TimeoutMs = 5000
			fn.WebhookTimeoutMs = sql.NullInt32{Int32: 7000, Valid: true}
			lookup := &fakeLookup{byID: map[string]*functionsquery.FunctionReadModel{lookupKey("tenant-a", fn.ID): fn}}
			exec := &timeoutExecutor{mode: mode}
			invoker := newTestInvoker(lookup, 1, exec)
			const override = 125 * time.Millisecond

			result, err := invoker.Invoke(context.Background(), Request{
				TenantID: "tenant-a", FunctionID: fn.ID, Source: SourceWorkflow,
				Arguments: map[string]interface{}{}, TimeoutOverride: override,
			})
			if err != nil || result == nil || result.ToolResult == nil || !result.ToolResult.Success {
				t.Fatalf("result = %+v, err = %v", result, err)
			}
			if exec.configTimeout != override || exec.executionTimeout != override || exec.webhookTimeout != 0 {
				t.Fatalf("timeouts: config=%v execution=%v webhook=%v", exec.configTimeout, exec.executionTimeout, exec.webhookTimeout)
			}
			if !exec.deadlineWasConfigured || exec.deadlineRemaining <= 0 || exec.deadlineRemaining > override {
				t.Fatalf("deadline remaining = %v, configured = %v", exec.deadlineRemaining, exec.deadlineWasConfigured)
			}
		})
	}
}

func TestInvokerNoExecutorIsTyped(t *testing.T) {
	fn := testFunction("fn", "tenant-a", "fn", true)
	fn.Mode = string(executor.ModeIsolated)
	lookup := &fakeLookup{byID: map[string]*functionsquery.FunctionReadModel{lookupKey("tenant-a", fn.ID): fn}}
	invoker := newTestInvoker(lookup, 1, nil)
	if _, err := invoker.Invoke(context.Background(), Request{TenantID: "tenant-a", FunctionID: fn.ID, Source: SourceAPI, Arguments: map[string]interface{}{}}); !errors.Is(err, ErrNoExecutorAvailable) {
		t.Fatalf("error = %v", err)
	}
}

func TestIsolatedPublicErrorsExposeOnlyTenantAndKnownSetupFailures(t *testing.T) {
	rawStack := "file:///tmp/function.mjs:1\nError: tenant boom\n    at /tmp/function.mjs:1:1"
	typeName, message := isolatedPublicError(&executor.ToolResult{Error: rawStack, ErrorType: string(isolation.ErrorTypeRuntime)}, nil)
	if typeName != "runtime" || message != "Error: tenant boom" {
		t.Fatalf("tenant error = (%q, %q)", typeName, message)
	}

	internal := errors.New("docker container abc at /private/host/path")
	typeName, message = isolatedPublicError(&executor.ToolResult{Error: internal.Error()}, internal)
	if typeName != "executor_error" || message != "function execution failed" {
		t.Fatalf("internal error leaked: (%q, %q)", typeName, message)
	}

	unavailable := &envmanager.RuntimeUnavailableError{Runtime: isolation.RuntimeDeno, Image: "runtime:test", Cause: internal}
	typeName, message = isolatedPublicError(&executor.ToolResult{}, unavailable)
	if typeName != "setup" || message != "runtime deno is not available in image runtime:test" || strings.Contains(message, "private") {
		t.Fatalf("runtime error = (%q, %q)", typeName, message)
	}
}

func TestBuildFunctionConfigKeepsNetworkPolicy(t *testing.T) {
	fn := testFunction("network", "tenant-a", "network", true)
	fn.NetworkMode = sql.NullString{String: "whitelist", Valid: true}
	fn.AllowedHosts = []string{"pypi.org", "10.0.0.0/8"}
	config := buildFunctionConfig(fn)
	if config.NetworkMode != "whitelist" || len(config.AllowedHosts) != 2 {
		t.Fatalf("network config = %+v", config)
	}
}

// A function is only ever resolved for the tenant that registered it, from
// every source. A row under another tenant id (a function registered under an
// older tenant id of the same self-hosted install included) is not found,
// even if the lookup returned it.
func TestLookupNeverResolvesAnotherTenantsFunction(t *testing.T) {
	lookup := &fakeLookup{byName: map[string]*functionsquery.FunctionReadModel{}, widened: testFunction("legacy", "legacy-tenant", "fn", true)}
	invoker := newTestInvoker(lookup, 1, nil)
	for _, source := range []Source{SourceTool, SourceAPI, SourceWorkflow, SourceAgent} {
		if fn, err := invoker.Lookup(context.Background(), Request{TenantID: "tenant-a", FunctionName: "fn", Source: source}); !errors.Is(err, ErrFunctionNotFound) {
			t.Fatalf("%s lookup = %v, %v; want not found", source, fn, err)
		}
	}
}

// The functions table stores tenant ids as UUIDs and returns them in
// canonical form; a request spelling the same id differently is the same
// tenant, and a different id never is.
func TestSameTenantCanonicalizesUUIDs(t *testing.T) {
	const id = "a1111111-1111-4111-8111-111111111111"
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{id, id, true},
		{id, strings.ToUpper(id), true},
		{id, "b1111111-1111-4111-8111-111111111111", false},
		{"license-org", "license-org", true},
		{"license-org", id, false},
		{"", id, false},
	} {
		if got := SameTenant(tc.a, tc.b); got != tc.want {
			t.Fatalf("SameTenant(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func expectFunctionUsageCommit(mock sqlmock.Sqlmock) {
	mock.ExpectExec("SAVEPOINT function_usage").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec("INSERT INTO billing_usage_records").WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec("INSERT INTO billing_usage_records").WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
}

func TestInvokerRecordsExecutionAndUsageOnceWithSource(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	db := sqlx.NewDb(rawDB, "sqlmock")
	fn := testFunction("fn", "tenant-a", "fn", true)
	lookup := &fakeLookup{byID: map[string]*functionsquery.FunctionReadModel{lookupKey("tenant-a", fn.ID): fn}}
	registry := executor.NewRegistry()
	registry.RegisterExecutor(&fakeExecutor{mode: executor.ModeWebhook, fn: func(context.Context, map[string]interface{}) (*executor.ToolResult, error) {
		return &executor.ToolResult{Success: true, Content: map[string]interface{}{"ok": true}}, nil
	}})
	invoker := New(db, registry, Config{Lookup: lookup})
	mock.ExpectBegin()
	mock.ExpectExec(`INSERT INTO function_executions`).WithArgs(
		sqlmock.AnyArg(), fn.ID, "req-1", "tenant-a", "webhook", "api", nil,
		sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), true,
		nil, nil, `{}`, `{"ok":true}`,
	).WillReturnResult(sqlmock.NewResult(1, 1))
	expectFunctionUsageCommit(mock)

	result, err := invoker.Invoke(context.Background(), Request{
		TenantID: "tenant-a", FunctionID: fn.ID, Source: SourceAPI, RequestID: "req-1", Arguments: map[string]interface{}{},
	})
	if err != nil || result == nil || result.ExecutionID == "" {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestInvokerRefusedCallsDoNotRecordExecutionOrUsage(t *testing.T) {
	enabled := testFunction("fn-enabled", "tenant-a", "enabled", true)
	disabled := testFunction("fn-disabled", "tenant-a", "disabled", false)

	tests := []struct {
		name  string
		setup func(*Invoker)
		req   Request
		want  error
	}{
		{
			name: "function not found",
			req:  Request{TenantID: "tenant-a", FunctionID: testUUID("missing"), Source: SourceAPI, Arguments: map[string]interface{}{}},
			want: ErrFunctionNotFound,
		},
		{
			name: "function disabled",
			req:  Request{TenantID: "tenant-a", FunctionID: disabled.ID, Source: SourceAPI, Arguments: map[string]interface{}{}},
			want: ErrFunctionDisabled,
		},
		{
			name: "input too large",
			req:  Request{TenantID: "tenant-a", FunctionID: enabled.ID, Source: SourceAPI, Arguments: make([]byte, MaxInputBytes+1)},
			want: ErrInputTooLarge,
		},
		{
			name: "concurrency limit",
			setup: func(invoker *Invoker) {
				invoker.active["tenant-a"] = invoker.maxConcurrent
			},
			req:  Request{TenantID: "tenant-a", FunctionID: enabled.ID, Source: SourceAPI, Arguments: map[string]interface{}{}},
			want: ErrTooManyConcurrent,
		},
		{
			name: "executor unavailable",
			req:  Request{TenantID: "tenant-a", FunctionID: enabled.ID, Source: SourceAPI, Arguments: map[string]interface{}{}},
			want: ErrNoExecutorAvailable,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for _, forbiddenInsert := range []string{`INSERT INTO function_executions`, `INSERT INTO billing_usage_records`} {
				rawDB, mock, err := sqlmock.New()
				if err != nil {
					t.Fatal(err)
				}
				db := sqlx.NewDb(rawDB, "sqlmock")
				lookup := &fakeLookup{byID: map[string]*functionsquery.FunctionReadModel{
					lookupKey("tenant-a", enabled.ID):  enabled,
					lookupKey("tenant-a", disabled.ID): disabled,
				}}
				registry := executor.NewRegistry()
				if test.name != "executor unavailable" {
					registry.RegisterExecutor(&fakeExecutor{mode: executor.ModeWebhook, fn: func(context.Context, map[string]interface{}) (*executor.ToolResult, error) {
						t.Fatal("executor called for refused invocation")
						return nil, nil
					}})
				}
				invoker := New(db, registry, Config{Lookup: lookup, MaxConcurrentPerTenant: 1})
				if test.setup != nil {
					test.setup(invoker)
				}
				mock.ExpectBegin()
				mock.ExpectExec(forbiddenInsert).WillReturnResult(sqlmock.NewResult(1, 1))
				_, invokeErr := invoker.Invoke(context.Background(), test.req)
				if !errors.Is(invokeErr, test.want) {
					t.Fatalf("Invoke() error = %v, want %v", invokeErr, test.want)
				}
				if expectationsErr := mock.ExpectationsWereMet(); expectationsErr == nil {
					t.Fatalf("refused invocation performed forbidden insert matching %q", forbiddenInsert)
				}
				_ = rawDB.Close()
			}
		})
	}
}

func TestInvokerRejectsMalformedFunctionIDBeforeLookup(t *testing.T) {
	lookup := &fakeLookup{byID: map[string]*functionsquery.FunctionReadModel{}}
	invoker := newTestInvoker(lookup, 1, nil)
	_, err := invoker.Invoke(context.Background(), Request{
		TenantID: "tenant-a", FunctionID: "not-a-uuid", Source: SourceAPI, Arguments: map[string]interface{}{},
	})
	if !errors.Is(err, ErrFunctionNotFound) {
		t.Fatalf("Invoke() error = %v, want not found", err)
	}
	if lookup.byIDCalls != 0 {
		t.Fatalf("lookup called %d times for malformed id", lookup.byIDCalls)
	}
}

func TestInvokerRecordsMalformedArgumentsAsValidationFailure(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	db := sqlx.NewDb(rawDB, "sqlmock")
	fn := testFunction("fn", "tenant-a", "fn", true)
	lookup := &fakeLookup{byID: map[string]*functionsquery.FunctionReadModel{lookupKey("tenant-a", fn.ID): fn}}
	invoker := New(db, executor.NewRegistry(), Config{Lookup: lookup})
	mock.ExpectBegin()
	mock.ExpectExec(`INSERT INTO function_executions`).WithArgs(
		sqlmock.AnyArg(), fn.ID, sqlmock.AnyArg(), "tenant-a", "webhook", "tool", "call-1",
		sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), false,
		"validation_error", sqlmock.AnyArg(), `null`, "",
	).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	_, invokeErr := invoker.Invoke(context.Background(), Request{
		TenantID: "tenant-a", FunctionID: fn.ID, Source: SourceTool, ToolCallID: "call-1", Arguments: `{not-json}`,
	})
	if !errors.Is(invokeErr, ErrInvalidArguments) {
		t.Fatalf("Invoke() error = %v, want invalid arguments", invokeErr)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestInvokerRecordingSurvivesCallerCancellation(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	db := sqlx.NewDb(rawDB, "sqlmock")
	fn := testFunction("fn", "tenant-a", "fn", true)
	lookup := &fakeLookup{byID: map[string]*functionsquery.FunctionReadModel{lookupKey("tenant-a", fn.ID): fn}}
	ctx, cancel := context.WithCancel(context.Background())
	registry := executor.NewRegistry()
	registry.RegisterExecutor(&fakeExecutor{mode: executor.ModeWebhook, fn: func(context.Context, map[string]interface{}) (*executor.ToolResult, error) {
		cancel()
		return &executor.ToolResult{Success: true, Content: "side effect completed"}, nil
	}})
	invoker := New(db, registry, Config{Lookup: lookup})
	mock.ExpectBegin()
	mock.ExpectExec(`INSERT INTO function_executions`).WillReturnResult(sqlmock.NewResult(1, 1))
	expectFunctionUsageCommit(mock)

	result, invokeErr := invoker.Invoke(ctx, Request{TenantID: "tenant-a", FunctionID: fn.ID, Source: SourceAPI, Arguments: map[string]interface{}{}})
	if invokeErr != nil || result == nil || !result.ToolResult.Success {
		t.Fatalf("result = %+v, err = %v", result, invokeErr)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestInvokerBoundsAndRedactsExecutionErrors(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	db := sqlx.NewDb(rawDB, "sqlmock")
	const secret = "configured-header-secret"
	fn := testFunction("fn", "tenant-a", "fn", true)
	fn.WebhookHeaders = []byte(`{"Authorization":"configured-header-secret"}`)
	lookup := &fakeLookup{byID: map[string]*functionsquery.FunctionReadModel{lookupKey("tenant-a", fn.ID): fn}}
	registry := executor.NewRegistry()
	registry.RegisterExecutor(&fakeExecutor{mode: executor.ModeWebhook, fn: func(context.Context, map[string]interface{}) (*executor.ToolResult, error) {
		return &executor.ToolResult{Success: false, Error: "upstream: " + secret + strings.Repeat("界", 9000)}, errors.New("webhook returned status 500")
	}})
	invoker := New(db, registry, Config{Lookup: lookup})
	mock.ExpectBegin()
	mock.ExpectExec(`INSERT INTO function_executions`).WithArgs(
		sqlmock.AnyArg(), fn.ID, sqlmock.AnyArg(), "tenant-a", "webhook", "api", nil,
		sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), false,
		"executor_error", stringArgumentMatch(func(value string) bool {
			return len([]rune(value)) <= 2000 && strings.HasSuffix(value, " [truncated]") && !strings.Contains(value, secret)
		}), `{}`, sqlmock.AnyArg(),
	).WillReturnResult(sqlmock.NewResult(1, 1))
	expectFunctionUsageCommit(mock)

	result, invokeErr := invoker.Invoke(context.Background(), Request{TenantID: "tenant-a", FunctionID: fn.ID, Source: SourceAPI, Arguments: map[string]interface{}{}})
	if invokeErr != nil || result == nil || result.ToolResult == nil {
		t.Fatalf("result = %+v, err = %v", result, invokeErr)
	}
	if got := result.ToolResult.Error; len([]rune(got)) > 8000 || !strings.HasSuffix(got, " [truncated]") || strings.Contains(got, secret) {
		t.Fatalf("returned error was not safely bounded and redacted: runes=%d contains_secret=%v suffix=%q", len([]rune(got)), strings.Contains(got, secret), got[len(got)-20:])
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestInvokerDoesNotExposeBackendFailureDetails(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	db := sqlx.NewDb(rawDB, "sqlmock")
	private := "dial unix /run/containerd/private.sock: container abc123"
	fn := testFunction("fn", "tenant-a", "fn", true)
	fn.Mode = string(executor.ModeIsolated)
	fn.Runtime = sql.NullString{String: "nodejs20", Valid: true}
	fn.Code = sql.NullString{String: "export default () => 1", Valid: true}
	lookup := &fakeLookup{byID: map[string]*functionsquery.FunctionReadModel{lookupKey("tenant-a", fn.ID): fn}}
	registry := executor.NewRegistry()
	registry.RegisterExecutor(backendFailureExecutor{err: errors.New(private)})
	invoker := New(db, registry, Config{Lookup: lookup})
	mock.ExpectBegin()
	mock.ExpectExec(`INSERT INTO function_executions`).WithArgs(
		sqlmock.AnyArg(), fn.ID, sqlmock.AnyArg(), "tenant-a", "isolated", "api", nil,
		sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), false,
		"executor_error", stringArgumentMatch(func(value string) bool {
			return value == "function execution failed" && !strings.Contains(value, private)
		}), `{}`, stringArgumentMatch(func(value string) bool {
			return strings.Contains(value, "function execution failed") && !strings.Contains(value, "private.sock") && !strings.Contains(value, "abc123")
		}),
	).WillReturnResult(sqlmock.NewResult(1, 1))
	expectFunctionUsageCommit(mock)

	result, invokeErr := invoker.Invoke(context.Background(), Request{
		TenantID: "tenant-a", FunctionID: fn.ID, Source: SourceAPI, Arguments: map[string]interface{}{},
	})
	if invokeErr != nil || result == nil || result.ToolResult == nil || result.ExecutionError == nil {
		t.Fatalf("result = %+v, err = %v", result, invokeErr)
	}
	for name, value := range map[string]string{
		"tool error":     result.ToolResult.Error,
		"stored message": result.ErrorMessage,
		"result error":   result.ExecutionError.Error(),
	} {
		if strings.Contains(value, "private.sock") || strings.Contains(value, "abc123") || value != "function execution failed" {
			t.Fatalf("%s = %q", name, value)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestInvokerRedactsProxyHeaderValuesFromErrors(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	db := sqlx.NewDb(rawDB, "sqlmock")
	const secret = "argument-header-secret"
	fn := testFunction("proxy", "tenant-a", "proxy", true)
	fn.Mode = string(executor.ModeProxy)
	fn.ProxyHeaderMapping = []byte(`{"Authorization":"auth.token"}`)
	lookup := &fakeLookup{byID: map[string]*functionsquery.FunctionReadModel{lookupKey("tenant-a", fn.ID): fn}}
	registry := executor.NewRegistry()
	registry.RegisterExecutor(&fakeExecutor{mode: executor.ModeProxy, fn: func(context.Context, map[string]interface{}) (*executor.ToolResult, error) {
		return &executor.ToolResult{Success: false}, errors.New("proxy failure echoed " + secret)
	}})
	invoker := New(db, registry, Config{Lookup: lookup})
	mock.ExpectBegin()
	mock.ExpectExec(`INSERT INTO function_executions`).WithArgs(
		sqlmock.AnyArg(), fn.ID, sqlmock.AnyArg(), "tenant-a", "proxy", "api", nil,
		sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), false,
		"executor_error", stringArgumentMatch(func(value string) bool {
			return !strings.Contains(value, secret) && strings.Contains(value, "[redacted]")
		}), sqlmock.AnyArg(), sqlmock.AnyArg(),
	).WillReturnResult(sqlmock.NewResult(1, 1))
	expectFunctionUsageCommit(mock)

	result, invokeErr := invoker.Invoke(context.Background(), Request{
		TenantID: "tenant-a", FunctionID: fn.ID, Source: SourceAPI,
		Arguments: map[string]interface{}{"auth": map[string]interface{}{"token": secret}},
	})
	if invokeErr != nil || result == nil || result.ToolResult == nil {
		t.Fatalf("result = %+v, err = %v", result, invokeErr)
	}
	if strings.Contains(result.ToolResult.Error, secret) || !strings.Contains(result.ToolResult.Error, "[redacted]") {
		t.Fatalf("returned proxy error was not redacted: %q", result.ToolResult.Error)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestInvokerReturnsEmptyExecutionIDWhenExecutionInsertFails(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	db := sqlx.NewDb(rawDB, "sqlmock")
	fn := testFunction("fn", "tenant-a", "fn", true)
	lookup := &fakeLookup{byID: map[string]*functionsquery.FunctionReadModel{lookupKey("tenant-a", fn.ID): fn}}
	registry := executor.NewRegistry()
	registry.RegisterExecutor(&fakeExecutor{mode: executor.ModeWebhook, fn: func(context.Context, map[string]interface{}) (*executor.ToolResult, error) {
		return &executor.ToolResult{Success: true, Content: "done"}, nil
	}})
	invoker := New(db, registry, Config{Lookup: lookup})
	mock.ExpectBegin()
	mock.ExpectExec(`INSERT INTO function_executions`).WillReturnError(errors.New("function deleted"))
	mock.ExpectRollback()

	result, invokeErr := invoker.Invoke(context.Background(), Request{TenantID: "tenant-a", FunctionID: fn.ID, Source: SourceAPI, Arguments: map[string]interface{}{}})
	if invokeErr != nil || result == nil {
		t.Fatalf("result = %+v, err = %v", result, invokeErr)
	}
	if result.ExecutionID != "" {
		t.Fatalf("execution id = %q, want empty after insert failure", result.ExecutionID)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
