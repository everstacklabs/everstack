package invoker

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/functions/executor"
	functionsquery "github.com/everstacklabs/everstack/internal/query/handlers/functions"
	"github.com/jmoiron/sqlx"
)

type fakeLookup struct {
	mu            sync.Mutex
	byID          map[string]*functionsquery.FunctionReadModel
	byName        map[string]*functionsquery.FunctionReadModel
	fallback      *functionsquery.FunctionReadModel
	fallbackFlags []bool
}

func lookupKey(tenant, value string) string { return tenant + "\x00" + value }

func (f *fakeLookup) GetFunctionByID(_ context.Context, id, tenantID string) (*functionsquery.FunctionReadModel, error) {
	if fn := f.byID[lookupKey(tenantID, id)]; fn != nil {
		return fn, nil
	}
	return nil, sql.ErrNoRows
}

func (f *fakeLookup) GetFunctionByName(_ context.Context, name, tenantID string, allowFallback bool) (*functionsquery.FunctionReadModel, error) {
	f.mu.Lock()
	f.fallbackFlags = append(f.fallbackFlags, allowFallback)
	f.mu.Unlock()
	if fn := f.byName[lookupKey(tenantID, name)]; fn != nil {
		return fn, nil
	}
	if allowFallback && f.fallback != nil {
		return f.fallback, nil
	}
	return nil, sql.ErrNoRows
}

func (f *fakeLookup) ListEnabledFunctionNames(context.Context, string, bool) ([]string, error) {
	return nil, nil
}

type fakeExecutor struct {
	mode executor.ExecutionMode
	fn   func(context.Context, map[string]interface{}) (*executor.ToolResult, error)
}

func (f *fakeExecutor) Mode() executor.ExecutionMode { return f.mode }
func (f *fakeExecutor) Execute(ctx context.Context, _ *executor.ExecutionContext, _ *executor.FunctionConfig, args map[string]interface{}) (*executor.ToolResult, error) {
	return f.fn(ctx, args)
}

func testFunction(id, tenant, name string, enabled bool) *functionsquery.FunctionReadModel {
	return &functionsquery.FunctionReadModel{
		ID: id, TenantID: tenant, Name: name, Mode: string(executor.ModeWebhook),
		Enabled: enabled, TimeoutMs: 1000, MemoryMB: 512,
	}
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
			lookupKey("tenant-b", "fn-b"): testFunction("fn-b", "tenant-b", "shared", true),
		},
		byName: map[string]*functionsquery.FunctionReadModel{
			lookupKey("tenant-b", "shared"): testFunction("fn-b", "tenant-b", "shared", true),
		},
	}
	invoker := newTestInvoker(lookup, 0, &fakeExecutor{mode: executor.ModeWebhook, fn: func(context.Context, map[string]interface{}) (*executor.ToolResult, error) {
		return &executor.ToolResult{Success: true}, nil
	}})
	for _, req := range []Request{
		{TenantID: "tenant-a", FunctionID: "fn-b", Source: SourceAPI, Arguments: map[string]interface{}{}},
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

func TestInvokerNoExecutorIsTyped(t *testing.T) {
	fn := testFunction("fn", "tenant-a", "fn", true)
	fn.Mode = string(executor.ModeIsolated)
	lookup := &fakeLookup{byID: map[string]*functionsquery.FunctionReadModel{lookupKey("tenant-a", fn.ID): fn}}
	invoker := newTestInvoker(lookup, 1, nil)
	if _, err := invoker.Invoke(context.Background(), Request{TenantID: "tenant-a", FunctionID: fn.ID, Source: SourceAPI, Arguments: map[string]interface{}{}}); !errors.Is(err, ErrNoExecutorAvailable) {
		t.Fatalf("error = %v", err)
	}
}

func TestSingleTenantFallbackOnlyAppliesToToolSource(t *testing.T) {
	lookup := &fakeLookup{byName: map[string]*functionsquery.FunctionReadModel{}, fallback: testFunction("legacy", "legacy-tenant", "fn", true)}
	invoker := newTestInvoker(lookup, 1, nil)
	if _, err := invoker.Lookup(context.Background(), Request{TenantID: "tenant-a", FunctionName: "fn", Source: SourceTool}); err != nil {
		t.Fatal(err)
	}
	if _, err := invoker.Lookup(context.Background(), Request{TenantID: "tenant-a", FunctionName: "fn", Source: SourceAPI}); !errors.Is(err, ErrFunctionNotFound) {
		t.Fatalf("API lookup error = %v", err)
	}
	lookup.mu.Lock()
	defer lookup.mu.Unlock()
	if len(lookup.fallbackFlags) != 2 || !lookup.fallbackFlags[0] || lookup.fallbackFlags[1] {
		t.Fatalf("fallback flags = %v", lookup.fallbackFlags)
	}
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
	mock.ExpectExec(`INSERT INTO function_executions`).WithArgs(
		sqlmock.AnyArg(), fn.ID, "req-1", "tenant-a", "webhook", "api", nil,
		sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), true,
		nil, nil, `{}`, `{"ok":true}`,
	).WillReturnResult(sqlmock.NewResult(1, 1))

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
