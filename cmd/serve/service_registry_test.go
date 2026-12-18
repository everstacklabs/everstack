package serve

import (
	"context"
	"encoding/base64"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess/entryaccesstest"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/api_key/v1/api_keyconnect"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1/gatewayconnect"
	"github.com/jmoiron/sqlx"
	"google.golang.org/protobuf/types/known/emptypb"
)

func TestGatewayStartupRegistryAuthenticatesEarlyCLIServices(t *testing.T) {
	t.Setenv("EVS_M2M_SIGNING_KEY", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("m", 32))))
	for _, tc := range []struct {
		name, procedure, role string
		allowed               bool
	}{
		{"owner creates keys", api_keyconnect.ApiKeyServiceCreateApiKeyProcedure, "owner", true},
		{"member cannot create keys", api_keyconnect.ApiKeyServiceCreateApiKeyProcedure, "member", false},
		{"member lists models", gatewayconnect.GatewayServiceListModelsProcedure, "member", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rawDB, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer rawDB.Close()
			reg, tokens := newGatewayServiceRegistry(nil, nil, sqlx.NewDb(rawDB, "sqlmock"))
			reg.SetManagedMode(true)
			reg.SetEntryAuthorizationDB(entryaccesstest.NewShadowPool(t))
			if tokens == nil {
				t.Fatal("startup did not configure CLI tokens")
			}
			token, err := tokens.Issue(deviceauth.Identity{UserID: "user-1", OrganizationID: "org-1", InstanceID: "instance-1", ClientID: "evs-cli"})
			if err != nil {
				t.Fatal(err)
			}
			mock.ExpectQuery(`SELECT COALESCE\(om\.role, ''\)[\s\S]*FROM everstack\.organization_members om[\s\S]*JOIN everstack\.tenant_config tc`).
				WithArgs("user-1", "org-1", "instance-1").
				WillReturnRows(sqlmock.NewRows([]string{"role", "user_id"}).AddRow(tc.role, "user-1"))
			mock.ExpectQuery(`SELECT revoked_at FROM everstack\.user_credential_revocations`).WithArgs("user-1").
				WillReturnRows(sqlmock.NewRows([]string{"revoked_at"}).AddRow(nil))
			mock.ExpectQuery(`FROM everstack\.user_bans`).WithArgs("user-1").
				WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
			called := false
			handler := connect.NewUnaryHandler(tc.procedure, func(ctx context.Context, req *connect.Request[emptypb.Empty]) (*connect.Response[emptypb.Empty], error) {
				called = true
				if contextkeys.GetTenantID(ctx) != "instance-1" || contextkeys.GetUserID(ctx) != "user-1" || contextkeys.GetUserRole(ctx) != tc.role {
					t.Error("CLI identity or instance scope was not preserved")
				}
				return connect.NewResponse(&emptypb.Empty{}), nil
			}, connect.WithInterceptors(reg.BuildInterceptors(nil)...))
			server := httptest.NewServer(handler)
			defer server.Close()
			client := connect.NewClient[emptypb.Empty, emptypb.Empty](server.Client(), server.URL+tc.procedure)
			req := connect.NewRequest(&emptypb.Empty{})
			req.Header().Set("Authorization", "Bearer "+token)
			_, err = client.CallUnary(context.Background(), req)
			if tc.allowed && err != nil {
				t.Fatalf("startup registry rejected the CLI token: %v", err)
			}
			if !tc.allowed && connect.CodeOf(err) != connect.CodePermissionDenied {
				t.Fatalf("member key creation = %v, want permission denied", err)
			}
			if called != tc.allowed {
				t.Fatalf("handler called = %v, want %v", called, tc.allowed)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
