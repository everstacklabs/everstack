package v1

import (
	"context"
	"errors"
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
	"github.com/everstacklabs/everstack/internal/sandbox/recovery"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/jmoiron/sqlx"
)

func TestRecoveryEstimateRequiresVerifiedManagedTerms(t *testing.T) {
	for _, tc := range []struct {
		name, tier, want      string
		retainedGiB           int64
		managed, missingScope bool
	}{
		{"standalone", "", "0.690000", 1, false, false},
		{"build", " Build ", "0.010000", 10, true, false},
		{"scale", "scale", "0.000000", 50, true, false},
		{"lookup failed", "", "", 0, true, false},
		{"empty plan", " ", "", 0, true, false},
		{"unknown organization", "basic", "", 0, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			mgr := &sandbox.SandboxManager{}
			mgr.SetDBForTest(sqlx.NewDb(db, "sqlmock"))
			if tc.managed {
				// The admission resolver may fall back to Starter. It is not
				// evidence about the allowance for a historical estimate.
				mgr.SetTenantTierResolver(func(string) string { return "" })
				mgr.SetTenantScopeResolver(func(context.Context, string) (sandbox.TenantScope, bool) {
					return sandbox.TenantScope{Key: "org:owner", Aliases: []string{"tenant", "sibling"}}, !tc.missingScope
				})
				mgr.SetComputeTierResolver(func(_ context.Context, id string) (string, error) {
					if id != "tenant" {
						t.Fatalf("tier lookup for %q", id)
					}
					if tc.tier == "" {
						return "", errors.New("private lookup error")
					}
					return tc.tier, nil
				})
			}
			// 101 GiB of work uses 32 GiB on Starter, 100 on Build and
			// fits entirely within Scale. No estimate moves money.
			if tc.want != "" {
				mock.ExpectQuery("WITH intervals").
					WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), tc.retainedGiB*recovery.GiB).
					WillReturnRows(sqlmock.NewRows([]string{
						"retained", "overage", "materialized", "restored", "scanned",
					}).AddRow("0", "0", 101*recovery.GiB, 0, 0))
			}
			s := &Server{sandboxMgr: mgr}
			ctx := contextkeys.WithTenantID(t.Context(), "tenant")
			res, err := s.EstimateSandboxRecoveryCost(ctx, connect.NewRequest(&agentspb.EstimateSandboxRecoveryCostRequest{}))
			if tc.want == "" {
				if res != nil || connect.CodeOf(err) != connect.CodeUnavailable || strings.Contains(err.Error(), "private lookup error") {
					t.Fatalf("unverified recovery estimate = %v, %v", res, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !res.Msg.Shadow || res.Msg.ChargeUsd != "0.000000" || res.Msg.TotalUsd != tc.want || res.Msg.WorkUsd != tc.want {
				t.Errorf("recovery estimate = %v, want %s shadow usage", res.Msg, tc.want)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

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
