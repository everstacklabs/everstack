package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/DATA-DOG/go-sqlmock"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/everstacklabs/everstack/internal/api/surfaceauth"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

// Exercise the real Connect authentication and permission interceptors with
// a signed cloud login and a host-selected instance. The handler only records
// the principal, so neither hosting storage nor a live gateway is needed.
func TestCLISitesBearer(t *testing.T) {
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	const user = "22222222-2222-2222-2222-222222222222"
	const prefix = "/everstack.hosting.v1.SitesService/"
	tokens, token := wiringCLIToken(t, user)

	for method, permission := range map[string]string{
		"GetHostingCapabilities": "sites.read",
		"ListSites":              "sites.read",
		"GetSite":                "sites.read",
		"ListSiteVersions":       "sites.read",
		"PublishSite":            "sites.write",
		"FinalizeSite":           "sites.write",
		"UpdateSite":             "sites.write",
		"RollbackSite":           "sites.write",
		"DeleteSiteVersion":      "sites.delete",
		"DeleteSite":             "sites.delete",
	} {
		proc := prefix + method
		if got, ok := surfaceauth.AccessFor(proc); !ok || got != permission {
			t.Errorf("%s permission = %q, want %q", method, got, permission)
		}
		if surfaceauth.Procedure([]string{apikey.ReadOnlyPolicy}, proc) ||
			surfaceauth.Procedure([]string{apikey.RestrictedPolicy, "api:storage.write"}, proc) {
			t.Errorf("%s admitted a scoped API key", method)
		}

		for _, role := range []string{"owner", "viewer"} {
			t.Run(method+"/"+role, func(t *testing.T) {
				db, mock := newWiringDB(t)
				expectCLIMembership(mock, user, role)
				expectEntryRole(mock, wiringOrg, user, wiringInstance, role)
				i := &APIKeyConnectInterceptor{cliTokens: tokens, cliAuthDB: db}
				called := false
				handler := connect.NewUnaryHandler(proc, func(ctx context.Context, _ *connect.Request[emptypb.Empty]) (*connect.Response[emptypb.Empty], error) {
					called = true
					if !contextkeys.IsDashboardUser(ctx) || contextkeys.GetAuthenticatedUserID(ctx) != user ||
						contextkeys.GetTenantID(ctx) != wiringInstance || database.TenantSchemaFromContext(ctx) != wiringInstance {
						t.Error("Sites did not receive the authenticated user and host-selected instance")
					}
					return connect.NewResponse(&emptypb.Empty{}), nil
				}, connect.WithInterceptors(i))
				req := httptest.NewRequest(http.MethodPost, proc, strings.NewReader("{}")).WithContext(hostScopedCtx())
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Connect-Protocol-Version", "1")
				req.Header.Set("Authorization", "Bearer "+token)
				req.Header.Set("x-evs-org-id", wiringOrg)
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				want := http.StatusOK
				if role == "viewer" && permission != "sites.read" {
					want = http.StatusForbidden
				}
				if rec.Code != want || called != (want == http.StatusOK) {
					t.Fatalf("status %d, handler called=%t, want %d: %s", rec.Code, called, want, rec.Body)
				}
				if err := mock.ExpectationsWereMet(); err != nil {
					t.Fatal(err)
				}
			})
		}
	}

	for _, method := range []string{
		"ClaimSite", "RequestCode", "VerifyCode", "ReportSite", "TakedownSite", "RestoreSite",
		"GetHostingOverview", "ListOperatorSites", "ListAbuseReports", "ReviewAbuseReport", "ListSitesExtra",
	} {
		if isCLIBearerProcedure(prefix + method) {
			t.Errorf("unexpected CLI access to %s", method)
		}
	}

	t.Run("membership removed", func(t *testing.T) {
		db, mock := newWiringDB(t)
		mock.ExpectQuery("FROM everstack.organization_members om").WithArgs(user, wiringOrg, wiringInstance).
			WillReturnRows(sqlmock.NewRows([]string{"role", "user_id"}))
		i := &APIKeyConnectInterceptor{cliTokens: tokens, cliAuthDB: db}
		hdr := http.Header{"Authorization": {"Bearer " + token}}
		ctx, err := i.validateAPIKey(hostScopedCtx(), hdr, prefix+"PublishSite", "corr")
		if connect.CodeOf(err) != connect.CodeUnauthenticated || contextkeys.IsTenantAuthenticated(ctx) {
			t.Fatalf("former member returned %v", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})
}
