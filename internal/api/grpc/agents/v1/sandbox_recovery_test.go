package v1

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/DATA-DOG/go-sqlmock"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	sandboxlc "github.com/everstacklabs/everstack/internal/orchestrator/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/jmoiron/sqlx"
)

func TestRecoveryHistoricalOwnershipUsesExactScope(t *testing.T) {
	for _, kind := range []string{"fork", "capture", "list"} {
		for _, found := range []bool{false, true} {
			t.Run(kind+map[bool]string{false: "/foreign", true: "/owner"}[found], func(t *testing.T) {
				db, mock, err := sqlmock.New()
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				xdb := sqlx.NewDb(db, "sqlmock")
				mgr := &sandbox.SandboxManager{}
				mgr.SetDBForTest(xdb)
				s := &Server{sandboxMgr: mgr, lifecycleRepo: sandboxlc.NewRepository(xdb), sandboxOwnershipEnforce: true}
				var req any
				switch kind {
				case "fork":
					rows := sqlmock.NewRows([]string{"id", "child_sandbox_id", "request_sha256", "kind", "state"})
					if found {
						rows.AddRow("op", "child", "hash", "filesystem_fork", "running")
					}
					mock.ExpectQuery("SELECT o.id").WithArgs("instance", "instance", "key").WillReturnRows(rows)
					req = &agentspb.ForkSandboxRequest{SandboxId: "deleted-source", IdempotencyKey: "key"}
				case "capture":
					mock.ExpectQuery("SELECT EXISTS").WithArgs("instance", "instance", "key", "deleted-source").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(found))
					req = &agentspb.CaptureSandboxCheckpointRequest{SandboxId: "deleted-source", IdempotencyKey: "key"}
				case "list":
					rows := sqlmock.NewRows([]string{"id", "source_sandbox_id", "manifest", "source_config", "created_at", "expires_at"})
					if found {
						rows.AddRow("point", "deleted-source", []byte(`{}`), []byte(`{}`), time.Now(), time.Now().Add(time.Hour))
					}
					mock.ExpectQuery("SELECT id,source_sandbox_id").WithArgs("instance", "instance", "deleted-source").WillReturnRows(rows)
					req = &agentspb.ListSandboxCheckpointsRequest{SandboxId: "deleted-source"}
				}
				owned, err := s.ownsHistoricalRecoveryRequest(context.Background(), sandbox.TenantInstanceScope{TenantID: "workspace", InstanceID: "instance", OrganizationID: "org"}, req)
				if err != nil || owned != found {
					t.Fatalf("historical authorization: %t %v", owned, err)
				}
				if err := mock.ExpectationsWereMet(); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestRecoveryRESTAndConnectRejectForeignSource(t *testing.T) {
	s := &Server{sandboxMgr: ownershipTestManager(), sandboxOwnershipEnforce: true}
	mux := runtime.NewServeMux()
	if err := s.RegisterGateway(context.Background(), mux, "", nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ method, path, body string }{
		{"POST", "/v1/sandbox/sbx-b/fork", `{"idempotencyKey":"key"}`},
		{"POST", "/v1/sandbox/sbx-b/checkpoints", `{"idempotencyKey":"key"}`},
		{"GET", "/v1/sandbox/sbx-b/backup-settings", ""},
		{"PUT", "/v1/sandbox/sbx-b/backup-policy", `{"policy":{"enabled":false}}`},
		{"GET", "/v1/sandbox-recovery/checkpoints?sandbox_id=sbx-b", ""},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(contextkeys.WithTenantID(req.Context(), "tenant-a"))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s reached handler: %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	called := false
	next := s.sandboxOwnershipInterceptor().WrapUnary(func(context.Context, connect.AnyRequest) (connect.AnyResponse, error) { called = true; return nil, nil })
	for _, req := range []connect.AnyRequest{
		connect.NewRequest(&agentspb.ForkSandboxRequest{SandboxId: "sbx-b", IdempotencyKey: "key"}),
		connect.NewRequest(&agentspb.CaptureSandboxCheckpointRequest{SandboxId: "sbx-b", IdempotencyKey: "key"}),
		connect.NewRequest(&agentspb.ListSandboxCheckpointsRequest{SandboxId: "sbx-b"}),
		connect.NewRequest(&agentspb.GetSandboxBackupSettingsRequest{SandboxId: "sbx-b"}),
		connect.NewRequest(&agentspb.UpdateSandboxBackupPolicyRequest{SandboxId: "sbx-b"}),
	} {
		if _, err := next(contextkeys.WithTenantID(context.Background(), "tenant-a"), req); connect.CodeOf(err) != connect.CodeNotFound {
			t.Fatalf("Connect crossed tenant: %v", err)
		}
	}
	if called {
		t.Fatal("foreign request reached recovery handler")
	}
}
