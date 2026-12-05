package v1

import (
	"connectrpc.com/connect"
	"context"
	"database/sql/driver"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	mcppb "github.com/everstacklabs/everstack/pkg/grpc/everstack/mcp/v1"
	"github.com/jmoiron/sqlx"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"
	"strings"
	"testing"
	"time"
)

func TestScopedKeyMCPMetadataCannotExposeConnectionSecrets(t *testing.T) {
	for _, caps := range [][]string{{apikey.ReadOnlyPolicy}, {apikey.RestrictedPolicy, "api:mcp.read"}, {apikey.RestrictedPolicy, "api:mcp.write"}, nil} {
		auth, _ := structpb.NewStruct(map[string]any{"api_key": "auth-secret"})
		server := &mcppb.McpServer{Id: "server-1", Name: "Tools", Url: "https://secret-in-path.example/key", AuthConfig: auth, Headers: map[string]string{"Authorization": "header-secret"}, StdioConfig: &mcppb.McpStdioConfig{Args: []string{"arg-secret"}, Env: map[string]string{"TOKEN": "env-secret"}}}
		out := serverForKeyPolicy(contextkeys.WithAPIKeySurfaces(context.Background(), caps), server)
		if out.Id != "server-1" || out.Name != "Tools" {
			t.Fatal("lost server identity")
		}
		encoded, err := protojson.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		if caps != nil && strings.Contains(string(encoded), "secret") {
			t.Fatalf("scoped key received connection credentials: %s", encoded)
		}
		if caps == nil && (out.AuthConfig == nil || out.StdioConfig == nil || out.Url == "") {
			t.Fatal("legacy editor contract changed")
		}
	}
}

func TestMCPReadHandlersApplyScopedCredentialRedaction(t *testing.T) {
	for _, list := range []bool{false, true} {
		raw, mock, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { raw.Close() })
		server := &Server{db: sqlx.NewDb(raw, "postgres")}
		columns := []string{"id", "tenant_id", "name", "url", "transport_type", "auth_type", "auth_config", "tool_filter", "headers", "stdio_config", "enabled", "health_status", "health_last_check", "created_at", "updated_at"}
		values := []driver.Value{int64(7), "tenant-a", "Tools", "https://path-secret.example", "streamable_http", "api_key", `{"key":"auth-secret"}`, "{}", `{"Authorization":"header-secret"}`, `{"args":["arg-secret"],"env":{"KEY":"env-secret"}}`, true, "unknown", nil, time.Now(), time.Now()}
		if list {
			columns = append(columns, "tool_count")
			values = append(values, int64(1))
		}
		mock.ExpectQuery(`SELECT`).WillReturnRows(sqlmock.NewRows(columns).AddRow(values...))
		if !list {
			mock.ExpectQuery(`SELECT COUNT`).WithArgs(int64(7)).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
		}
		ctx := contextkeys.WithAPIKeySurfaces(contextkeys.WithTenantID(context.Background(), "tenant-a"), []string{apikey.ReadOnlyPolicy})
		var body []byte
		if list {
			res, err := server.ListMcpServers(ctx, connect.NewRequest(&mcppb.ListMcpServersRequest{}))
			if err != nil {
				t.Fatal(err)
			}
			body, err = protojson.Marshal(res.Msg)
			if err != nil {
				t.Fatal(err)
			}
		} else {
			res, err := server.GetMcpServer(ctx, connect.NewRequest(&mcppb.GetMcpServerRequest{Id: "7"}))
			if err != nil {
				t.Fatal(err)
			}
			body, err = protojson.Marshal(res.Msg)
			if err != nil {
				t.Fatal(err)
			}
		}
		if strings.Contains(string(body), "secret") || !strings.Contains(string(body), "Tools") {
			t.Fatalf("unsafe metadata: %s", body)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	}
}
