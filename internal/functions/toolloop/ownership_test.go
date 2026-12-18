package toolloop

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/functions/executor"
	functioninvoker "github.com/everstacklabs/everstack/internal/functions/invoker"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	functionsquery "github.com/everstacklabs/everstack/internal/query/handlers/functions"
	"github.com/jmoiron/sqlx"
)

type ownershipLookup struct {
	entries map[string]*functionsquery.FunctionReadModel
	tenants []string
}

func (l *ownershipLookup) GetFunctionByID(context.Context, string, string) (*functionsquery.FunctionReadModel, error) {
	return nil, sql.ErrNoRows
}

func (l *ownershipLookup) GetFunctionByName(_ context.Context, name, tenant string) (*functionsquery.FunctionReadModel, error) {
	l.tenants = append(l.tenants, tenant)
	if fn := l.entries[name]; fn != nil {
		return fn, nil
	}
	return nil, sql.ErrNoRows
}

func (l *ownershipLookup) ListEnabledFunctionNames(context.Context, string) ([]string, error) {
	return nil, nil
}

func ownershipManager(lookup functioninvoker.FunctionLookup) *LoopManager {
	registry := executor.NewRegistry()
	fnInvoker := functioninvoker.New(nil, registry, functioninvoker.Config{Lookup: lookup})
	return &LoopManager{enabled: true, invoker: fnInvoker, handler: NewHandler(fnInvoker, DefaultConfig())}
}

func TestLiveToolOwnershipPreflight(t *testing.T) {
	for _, tc := range []struct {
		name  string
		calls []string
		want  bool
	}{{"client only", []string{"weather"}, false}, {"registered", []string{"owned"}, true}, {"mixed", []string{"owned", "weather"}, false}, {"disabled", []string{"disabled"}, false}, {"another tenant", []string{"foreign"}, false}, {"no calls", nil, false}} {
		t.Run(tc.name, func(t *testing.T) {
			lookup := &ownershipLookup{entries: map[string]*functionsquery.FunctionReadModel{
				"owned":    {Name: "owned", TenantID: "tenant-a", Enabled: true},
				"disabled": {TenantID: "tenant-a"},
				"foreign":  {TenantID: "tenant-b", Enabled: true},
			}}
			manager := ownershipManager(lookup)
			resp := &gw.ChatCompletionResponse{Choices: []gw.Choice{{FinishReason: "tool_calls"}}}
			for _, name := range tc.calls {
				resp.Choices[0].Message.ToolCalls = append(resp.Choices[0].Message.ToolCalls, gw.ToolCall{Type: "function", Function: gw.ToolCallFunction{Name: name}})
			}
			if got := manager.CanExecuteToolLoop(context.Background(), "tenant-a", resp); got != tc.want {
				t.Fatal(got, tc.want)
			}
			for _, tenant := range lookup.tenants {
				if tenant != "tenant-a" {
					t.Fatal(tenant)
				}
			}
			if manager.CanExecuteToolLoop(context.Background(), "", resp) {
				t.Fatal("missing tenant admitted")
			}
		})
	}
}

func TestLiveOwnershipChecksAllChoices(t *testing.T) {
	lookup := &ownershipLookup{entries: map[string]*functionsquery.FunctionReadModel{"owned": {TenantID: "a", Enabled: true}}}
	manager := ownershipManager(lookup)
	resp := &gw.ChatCompletionResponse{Choices: []gw.Choice{{Message: gw.Message{ToolCalls: []gw.ToolCall{{Function: gw.ToolCallFunction{Name: "owned"}}}}}, {Message: gw.Message{ToolCalls: []gw.ToolCall{{Function: gw.ToolCallFunction{Name: "client"}}}}}}}
	if manager.CanExecuteToolLoop(context.Background(), "a", resp) {
		t.Fatal("mixed choices admitted")
	}
}

func TestLiveDBFunctionLookupTenantFilter(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	lookup := functioninvoker.NewDBFunctionLookup(sqlx.NewDb(rawDB, "sqlmock"))
	const query = `SELECT .* FROM functions\s+WHERE name = \$1 AND tenant_id = \$2 AND enabled = true`
	mock.ExpectQuery(query).WithArgs("weather", "tenant-a").WillReturnRows(sqlmock.NewRows([]string{"id", "name", "tenant_id", "enabled"}).AddRow("fn-a", "weather", "tenant-a", true))
	fn, err := lookup.GetFunctionByName(context.Background(), "weather", "tenant-a")
	if err != nil || fn.TenantID != "tenant-a" {
		t.Fatal(fn, err)
	}
	mock.ExpectQuery(query).WithArgs("weather", "tenant-b").WillReturnError(sql.ErrNoRows)
	if _, err = lookup.GetFunctionByName(context.Background(), "weather", "tenant-b"); err == nil {
		t.Fatal("cross tenant lookup succeeded")
	}
	if _, err = lookup.GetFunctionByName(context.Background(), "weather", ""); err == nil {
		t.Fatal("unscoped lookup succeeded")
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// The DB lookup has one scope on every deployment: the request tenant. A
// function registered under another tenant id (on a self-hosted install, an
// older tenant id of the same deployment) is not found by its name, and the
// lookup never issues a query without the tenant.
func TestDBLookupNeverResolvesByNameAlone(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	lookup := functioninvoker.NewDBFunctionLookup(sqlx.NewDb(rawDB, "sqlmock"))
	const scoped = `SELECT .* FROM functions\s+WHERE name = \$1 AND tenant_id = \$2 AND enabled = true`

	// Only the scoped query is expected. A further query (a name-only
	// fallback) would get sqlmock's "unexpected query" error instead of the
	// scoped query's ErrNoRows, so the error must be exactly ErrNoRows.
	mock.ExpectQuery(scoped).WithArgs("weather", "request-tenant").WillReturnError(sql.ErrNoRows)
	if _, err = lookup.GetFunctionByName(context.Background(), "weather", "request-tenant"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("lookup error = %v, want the scoped query's ErrNoRows and nothing else", err)
	}
	if _, err = lookup.ListEnabledFunctionNames(context.Background(), ""); err == nil {
		t.Fatal("listed functions without a tenant")
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
