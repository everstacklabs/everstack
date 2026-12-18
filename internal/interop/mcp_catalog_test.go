package interop

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gorilla/mux"
	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/mcp"
)

type testCatalog struct{}

func (testCatalog) ConfigurableTools(_ context.Context, tenant string) ([]mcp.ConfigurableTool, error) {
	if tenant != "tenant-A" {
		return nil, errors.New("wrong tenant")
	}
	return []mcp.ConfigurableTool{
		{ToolInfo: mcp.ToolInfo{Name: "everstack_echo", InputSchema: map[string]any{"type": "object"}}},
		{ToolInfo: mcp.ToolInfo{Name: "agent_create"}, RequiresWriteTools: true, RequiresFullKey: true},
	}, nil
}

func TestDashboardMCPCatalogAndOverrides(t *testing.T) {
	for _, state := range []string{"explicit off", "default on", "unknown"} {
		t.Run(state, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			rows := sqlmock.NewRows([]string{"tool_name", "enabled"}).AddRow("everstack_echo", false)
			mock.ExpectQuery("SELECT tool_name, enabled FROM mcp_tool_settings WHERE tenant_id").WithArgs("tenant-A").WillReturnRows(rows)
			switch state {
			case "explicit off":
				rows.AddRow(SettingMCPWriteTools, false)
			case "default on":
				mock.ExpectQuery("SELECT NOT .*mcp_write_tools_rollout").WithArgs("tenant-A").WillReturnRows(sqlmock.NewRows([]string{"enabled"}).AddRow(true))
			case "unknown":
				mock.ExpectQuery("SELECT NOT .*mcp_write_tools_rollout").WithArgs("tenant-A").WillReturnError(errors.New("unavailable"))
			}
			r := mux.NewRouter()
			NewHandlers(NewStore(sqlx.NewDb(db, "sqlmock")), false, false).WithMCPCatalog(testCatalog{}).Mount(muxAdapter{r})
			req := httptest.NewRequest(http.MethodGet, "/api/interop/mcp/tools", nil)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req.WithContext(withTestTenant(req)))
			var body struct {
				Tools             map[string]bool        `json:"tools"`
				Catalog           []mcp.ConfigurableTool `json:"catalog"`
				WriteToolsEnabled *bool                  `json:"write_tools_enabled"`
			}
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &body) != nil {
				t.Fatalf("unexpected response %d %s", w.Code, w.Body.String())
			}
			if enabled, ok := body.Tools["everstack_echo"]; !ok || enabled || len(body.Catalog) != 2 || body.Catalog[0].InputSchema["type"] != "object" || !body.Catalog[1].RequiresWriteTools {
				t.Fatalf("incorrect overrides or catalog: %s", w.Body.String())
			}
			if (body.WriteToolsEnabled == nil) != (state == "unknown") || body.WriteToolsEnabled != nil && *body.WriteToolsEnabled != (state == "default on") {
				t.Fatalf("incorrect gate: %s", w.Body.String())
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
