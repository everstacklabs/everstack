package serve

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/DATA-DOG/go-sqlmock"
	configsvc "github.com/everstacklabs/everstack/internal/api/grpc/config/v1"
	grpcmiddleware "github.com/everstacklabs/everstack/internal/api/grpc/server/middleware"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess/entryaccesstest"
	"github.com/everstacklabs/everstack/internal/auth/sessionlive/sessionlivetest"
	"github.com/everstacklabs/everstack/internal/retention"
	retentionsettings "github.com/everstacklabs/everstack/internal/retention/settings"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/config/v1/configconnect"
	"github.com/jmoiron/sqlx"
)

// A dashboard request on a managed instance is authenticated by the cookie
// session middleware, which records the user as the cloud user ID and nothing
// else. The retention settings page must load for that request shape: reading
// only the API-key/JWT user key answered every owner with PermissionDenied.
//
// The request runs through the real cookie middleware and the Connect
// interceptor chain the gateway registers, so a context key mismatch between
// the two cannot pass here the way hand-built contexts did.
func TestDataRetentionSettingsLoadForManagedDashboardSession(t *testing.T) {
	const (
		userID   = "00000000-0000-0000-0000-000000000009"
		orgID    = "00000000-0000-0000-0000-000000000001"
		instance = "instance-1"
	)
	for _, tc := range []struct {
		role      string
		canManage bool
	}{
		{"owner", true},
		{"admin", false},
	} {
		t.Run(tc.role, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			xdb := sqlx.NewDb(db, "sqlmock")
			entryaccesstest.StartGateway(xdb, mock)

			// Cookie middleware: session, host instance, host membership.
			mock.ExpectQuery(sessionlivetest.QueryPattern).
				WithArgs("cookie-token").
				WillReturnRows(sessionlivetest.LegacyRows(userID, time.Now().Add(time.Hour)))
			mock.ExpectQuery(`FROM everstack\.tenant_config AS tc`).
				WithArgs("prod-a1b2c3").
				WillReturnRows(sqlmock.NewRows([]string{"instance_id", "organization_id", "organization_slug"}).
					AddRow(instance, orgID, "everstack"))
			mock.ExpectQuery(`SELECT COALESCE\(role, ''\) FROM everstack\.organization_members`).
				WithArgs(userID, orgID).
				WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow(tc.role))
			policyRows := func() *sqlmock.Rows {
				return sqlmock.NewRows([]string{"instance_id", "enabled", "version"})
			}
			// Retention interceptor resolves this request's policy.
			mock.ExpectQuery("SELECT instance_id, enabled, version").WithArgs(orgID, instance).WillReturnRows(policyRows())
			// Settings rechecks the role in the database, then reads the policy.
			mock.ExpectQuery("SELECT role FROM everstack.organization_members").
				WithArgs(orgID, userID).
				WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow(tc.role))
			mock.ExpectQuery("SELECT instance_id, enabled, version").WithArgs(orgID, instance).WillReturnRows(policyRows())

			store := retentionsettings.NewStore(xdb, nil, true)
			retention.SetResolver(store.Resolve, store.AnyEnabled)
			t.Cleanup(func() { retention.SetResolver(nil) })

			server := &configsvc.Server{}
			server.SetRetentionStore(store)
			path, connectHandler := configconnect.NewConfigServiceHandler(server, connect.WithInterceptors(
				grpcmiddleware.NewAPIKeyInterceptorWithPolicy(false, nil),
				grpcmiddleware.NewLocalTenantInterceptor(nil, true),
				retention.Interceptor{},
			))
			mux := http.NewServeMux()
			mux.Handle(path, connectHandler)
			h := cookieSessionAuthMiddleware(func() *sqlx.DB { return xdb }, func() *sqlx.DB { return xdb })(mux)

			req := httptest.NewRequest(http.MethodPost,
				"https://prod-a1b2c3.eu-gra-1.everstack.ai/everstack.config.v1.ConfigService/GetDataRetention",
				strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			req.AddCookie(&http.Cookie{Name: "es_everstack_session", Value: "cookie-token"})
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			body, _ := io.ReadAll(rec.Body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, body)
			}
			got := string(body)
			for _, want := range []string{`"organizationId":"` + orgID + `"`, `"instanceId":"` + instance + `"`} {
				if !strings.Contains(got, want) {
					t.Fatalf("response %s is missing %s", got, want)
				}
			}
			if strings.Contains(got, `"canManage":true`) != tc.canManage {
				t.Fatalf("role %s: canManage mismatch in %s", tc.role, got)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Policy changes are a dashboard action for now. A CLI login token belongs to
// the same person, but it lives on a developer's machine and reaches a bounded
// surface (isCLIBearerProcedure) that leaves the retention policy out. An
// owner's token is therefore refused by the API-key interceptor, before the
// store reads or writes anything.
//
// The request takes the same path as a dashboard one: the cookie middleware
// resolves the host's instance for a Bearer request without authenticating
// it, and the interceptor then turns the token away.
func TestDataRetentionPolicyRefusesCLILoginTokens(t *testing.T) {
	tokens, err := deviceauth.NewTokenManager([]byte(strings.Repeat("k", 32)), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	token, err := tokens.Issue(deviceauth.Identity{
		UserID:         "00000000-0000-0000-0000-000000000009",
		Email:          "owner@example.com",
		OrganizationID: "00000000-0000-0000-0000-000000000001",
		ClientID:       "evs-cli",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, procedure := range []string{"GetDataRetention", "UpdateDataRetention"} {
		t.Run(procedure, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			xdb := sqlx.NewDb(db, "sqlmock")
			// The only query allowed: the host's instance. No membership,
			// policy or audit statement may follow.
			mock.ExpectQuery(`FROM everstack\.tenant_config AS tc`).
				WithArgs("prod-a1b2c3").
				WillReturnRows(sqlmock.NewRows([]string{"instance_id", "organization_id", "organization_slug"}).
					AddRow("instance-1", "00000000-0000-0000-0000-000000000001", "everstack"))

			store := retentionsettings.NewStore(xdb, nil, true)
			server := &configsvc.Server{}
			server.SetRetentionStore(store)
			apiKeys := grpcmiddleware.NewAPIKeyInterceptorWithPolicy(false, nil)
			apiKeys.SetCLIDeviceTokenManager(tokens)
			apiKeys.SetCLIAuthorizationDB(xdb)
			path, connectHandler := configconnect.NewConfigServiceHandler(server, connect.WithInterceptors(
				apiKeys,
				grpcmiddleware.NewLocalTenantInterceptor(nil, true),
				retention.Interceptor{},
			))
			mux := http.NewServeMux()
			mux.Handle(path, connectHandler)
			h := cookieSessionAuthMiddleware(func() *sqlx.DB { return xdb }, func() *sqlx.DB { return xdb })(mux)

			req := httptest.NewRequest(http.MethodPost,
				"https://prod-a1b2c3.eu-gra-1.everstack.ai/everstack.config.v1.ConfigService/"+procedure,
				strings.NewReader(`{"scope":"DATA_RETENTION_SCOPE_ORGANIZATION","zeroDataRetention":true}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			body, _ := io.ReadAll(rec.Body)
			if rec.Code != http.StatusUnauthorized || !strings.Contains(string(body), "Invalid authorization token") {
				t.Fatalf("want the interceptor's 401 for a login token, got status %d: %s", rec.Code, body)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
