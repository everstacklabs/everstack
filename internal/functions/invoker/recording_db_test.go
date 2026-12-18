package invoker

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/everstacklabs/everstack/internal/commands"
	usagecmd "github.com/everstacklabs/everstack/internal/commands/handlers/usage"
	"github.com/everstacklabs/everstack/internal/cqrs"
	"github.com/everstacklabs/everstack/internal/database/migrations"
	"github.com/everstacklabs/everstack/internal/functions/executor"
	"github.com/everstacklabs/everstack/internal/functions/isolation/envmanager"
	functionsquery "github.com/everstacklabs/everstack/internal/query/handlers/functions"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func recordingDB(t *testing.T) *sqlx.DB {
	t.Helper()
	dsn := os.Getenv("EVS_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("EVS_TEST_PG_DSN not set")
	}
	db, err := sqlx.Connect("pgx", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	t.Chdir("../../..")
	require.NoError(t, migrations.Ensure(t.Context(), db, "postgres"))
	return db
}

func recordingInvocation(t *testing.T, db *sqlx.DB, exec executor.Executor) (*Invoker, Request) {
	t.Helper()
	fn := testFunction(uuid.NewString(), uuid.NewString(), "metered", true)
	fn.Mode = string(exec.Mode())
	_, err := db.Exec(`INSERT INTO functions(id,tenant_id,name,mode,enabled) VALUES($1,$2,$3,$4,true)`, fn.ID, fn.TenantID, fn.Name, fn.Mode)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, e := db.Exec("DELETE FROM billing_usage_records WHERE tenant_id=$1", fn.TenantID)
		require.NoError(t, e)
		_, e = db.Exec("DELETE FROM functions WHERE id=$1", fn.ID)
		require.NoError(t, e)
	})
	registry := executor.NewRegistry()
	registry.RegisterExecutor(exec)
	lookup := &fakeLookup{byID: map[string]*functionsquery.FunctionReadModel{lookupKey(fn.TenantID, fn.ID): fn}}
	inv := New(db, registry, Config{Lookup: lookup})
	return inv, Request{TenantID: fn.TenantID, FunctionID: fn.ID, Source: SourceTool, RequestID: "client-request", ToolCallID: "client-call"}
}

func assertFunctionRows(t *testing.T, db *sqlx.DB, tenant string, history, usage int) {
	t.Helper()
	var n int
	require.NoError(t, db.Get(&n, `SELECT count(*) FROM function_executions WHERE tenant_id=$1`, tenant))
	require.Equal(t, history, n, "execution history")
	require.NoError(t, db.Get(&n, `SELECT count(*) FROM billing_usage_records WHERE tenant_id=$1`, tenant))
	require.Equal(t, usage, n, "usage projections")
}

type recordingBus struct {
	commands.CommandBus
	db  *sqlx.DB
	mu  sync.Mutex
	n   int
	err error
}

func (b *recordingBus) Dispatch(ctx context.Context, c commands.Command) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.n++
	rec := c.(*usagecmd.RecordBillingUsageCommand)
	var n int
	err := b.db.GetContext(ctx, &n, `SELECT count(*) FROM billing_usage_records WHERE tenant_id=$1 AND source_ref=$2`, rec.TenantID, rec.SourceRef)
	if err != nil || n != 2 {
		b.err = fmt.Errorf("dispatch before commit, got %d rows: %v", n, err)
	}
	return b.err
}

func TestFunctionMeterConcurrentExecutionsWithReusedClientIDs(t *testing.T) {
	db := recordingDB(t)
	same := uuid.NewString()
	exec := &fakeExecutor{mode: executor.ModeWebhook, fn: func(context.Context, map[string]interface{}) (*executor.ToolResult, error) {
		return &executor.ToolResult{Success: false, Error: "user code failed"}, nil
	}}
	bus := &recordingBus{db: db}
	ctx := cqrs.WithSystem(t.Context(), &cqrs.System{CommandBus: bus})
	var wg sync.WaitGroup
	var tenants []string
	for range 2 {
		inv, req := recordingInvocation(t, db, exec)
		req.RequestID = same
		tenants = append(tenants, req.TenantID)
		for range 3 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r, err := inv.Invoke(ctx, req)
				if err != nil || r == nil || r.ExecutionID == "" || r.ToolResult.Success {
					t.Errorf("unexpected result: %+v %v", r, err)
				}
			}()
		}
	}
	wg.Wait()
	for _, tenant := range tenants {
		assertFunctionRows(t, db, tenant, 3, 6)
		var n int
		require.NoError(t, db.Get(&n, `SELECT count(*) FROM function_executions e
            JOIN billing_usage_records u ON u.source_ref=e.id::text AND u.tenant_id=e.tenant_id::text AND u.resource_id=e.function_id::text
            WHERE e.tenant_id=$1 AND u.cost_usd=0 AND u.metadata->>'request_id'=e.request_id AND u.metadata->>'tool_call_id'=e.tool_call_id
              AND u.metadata->>'execution_id'=e.id::text AND u.metadata->>'success'='false'
              AND ((u.metric_type='function.invocations' AND u.quantity=1 AND u.unit='count') OR
                   (u.metric_type='function.duration_ms' AND u.quantity=e.duration_ms AND u.unit='ms'))`, tenant))
		require.Equal(t, 6, n)
	}
	require.NoError(t, bus.err)
	require.Equal(t, 12, bus.n)
}

func TestFunctionMeterRejectedInvocations(t *testing.T) {
	db := recordingDB(t)
	capacity := &fakeExecutor{mode: executor.ModeIsolated, fn: func(context.Context, map[string]interface{}) (*executor.ToolResult, error) {
		return nil, &envmanager.CapacityError{Kind: "tenant", Limit: 1}
	}}
	for _, tc := range []struct {
		name      string
		exec      executor.Executor
		args      any
		expectErr error
		history   int
	}{
		{"malformed", capacity, "[", ErrInvalidArguments, 1},
		{"capacity", capacity, nil, ErrEnvironmentCapacity, 1},
		{"missing_webhook", executor.NewWebhookExecutor(), nil, nil, 1},
		{"missing_proxy", executor.NewProxyExecutor(), nil, nil, 1},
		{"policy", capacity, nil, retention.ErrContentPersistence, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inv, req := recordingInvocation(t, db, tc.exec)
			req.Arguments = tc.args
			ctx := t.Context()
			if tc.name == "policy" {
				ctx = retention.WithPolicy(ctx, true)
			}
			r, err := inv.Invoke(ctx, req)
			if tc.expectErr != nil {
				require.ErrorIs(t, err, tc.expectErr)
			} else {
				require.NoError(t, err)
				require.True(t, r != nil && !r.ToolResult.Success)
			}
			assertFunctionRows(t, db, req.TenantID, tc.history, 0)
		})
	}
}

func TestFunctionMeterPersistenceFailure(t *testing.T) {
	for _, failure := range []string{"history", "duration", "unicode"} {
		t.Run(failure, func(t *testing.T) {
			db := recordingDB(t)
			db.SetMaxOpenConns(1)
			bus := &recordingBus{db: db}
			ctx := cqrs.WithSystem(t.Context(), &cqrs.System{CommandBus: bus})
			inv, req := recordingInvocation(t, db, &fakeExecutor{mode: executor.ModeWebhook, fn: func(context.Context, map[string]interface{}) (*executor.ToolResult, error) {
				if failure == "unicode" {
					return &executor.ToolResult{Success: true, Content: strings.Repeat("界", 1400) + "\x00"}, nil
				}
				return &executor.ToolResult{Success: true}, nil
			}})
			wantHistory, wantUsage := 1, 0
			switch failure {
			case "history":
				_, err := db.Exec("DELETE FROM functions WHERE id=$1", req.FunctionID)
				require.NoError(t, err)
				wantHistory = 0
			case "duration":
				// Shadow only this test connection. Reject the second metric after the first was accepted.
				_, err := db.Exec(`CREATE TEMP TABLE billing_usage_records (LIKE billing_usage_records INCLUDING ALL,CHECK(metric_type<>'function.duration_ms'))`)
				require.NoError(t, err)
			case "unicode":
				req.RequestID = strings.Repeat("z", 400)
				req.ToolCallID = strings.Repeat("み", 150)
				req.Arguments = map[string]any{"k": strings.Repeat("犬", 900)}
				wantUsage = 2
			}
			r, err := inv.Invoke(ctx, req)
			require.NoError(t, err)
			require.Equal(t, wantHistory == 1, r.ExecutionID != "")
			assertFunctionRows(t, db, req.TenantID, wantHistory, wantUsage)
			require.NoError(t, bus.err)
			require.Equal(t, wantUsage, bus.n)
		})
	}
}

func TestFunctionMeterUsesCanonicalOwner(t *testing.T) {
	db := recordingDB(t)
	inv, req := recordingInvocation(t, db, &fakeExecutor{mode: executor.ModeWebhook, fn: func(context.Context, map[string]interface{}) (*executor.ToolResult, error) {
		return &executor.ToolResult{Success: true}, nil
	}})
	inv.lookup = NewDBFunctionLookup(db)
	owner := req.TenantID
	req.TenantID = "{" + strings.ToUpper(owner) + "}"
	t.Cleanup(func() { _, _ = db.Exec("DELETE FROM billing_usage_records WHERE tenant_id=$1", req.TenantID) })
	r, err := inv.Invoke(t.Context(), req)
	require.NoError(t, err)
	require.NotEmpty(t, r.ExecutionID)
	assertFunctionRows(t, db, owner, 1, 2)
	var aliases int
	require.NoError(t, db.Get(&aliases, `SELECT count(*) FROM billing_usage_records WHERE tenant_id=$1`, req.TenantID))
	require.Zero(t, aliases)
}
