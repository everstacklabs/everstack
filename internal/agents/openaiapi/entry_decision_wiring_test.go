package openaiapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

// An OpenAI-compatible bearer request reaches its handler with the entry
// decision for the member the token resolved to, on the token's instance.
func TestOpenAIBearerDecisionReachesHandler(t *testing.T) {
	const user = "33333333-3333-3333-3333-333333333333"
	for _, floor := range []string{"enforce", ""} {
		t.Run("floor="+floor, func(t *testing.T) {
			t.Setenv("EVS_ACCESS_ENTRY_MODE", floor)
			t.Setenv("MF_ACCESS_ENTRY_MODE", "")
			db, m := newBearerAuthMock(t)
			m.ExpectQuery("SELECT COALESCE\\(role,''\\) AS role").WithArgs(user, bearerTestOrg).
				WillReturnRows(sqlmock.NewRows([]string{"role", "user_id"}).AddRow("member", user))
			m.ExpectQuery("user_credential_revocations").WillReturnRows(sqlmock.NewRows([]string{"revoked_at"}).AddRow(nil))
			m.ExpectQuery("FROM everstack.user_bans").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
			m.ExpectQuery("SELECT COUNT").WithArgs(bearerTestInstance, bearerTestOrg).
				WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
			if floor == "" {
				m.ExpectQuery(`to_jsonb\(o\) ->> 'access_enforcement'`).WithArgs(bearerTestOrg).
					WillReturnRows(sqlmock.NewRows([]string{"mode"}).AddRow(""))
			}
			// The admitted member: bindings give the organization role's set.
			m.ExpectBegin()
			m.ExpectQuery("SELECT COALESCE\\(role,''\\) FROM everstack.organization_members").WithArgs(bearerTestOrg, user).
				WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow("member"))
			m.ExpectQuery("SELECT to_regclass").WillReturnRows(sqlmock.NewRows([]string{"present"}).AddRow(true))
			m.ExpectQuery("JOIN everstack.workspaces").WithArgs(bearerTestOrg, bearerTestInstance).
				WillReturnRows(sqlmock.NewRows([]string{"workspace"}).AddRow("workspace"))
			m.ExpectQuery("SELECT jsonb_build_object").WithArgs(bearerTestOrg).
				WillReturnRows(sqlmock.NewRows([]string{"policy"}).AddRow(`{"Bindings":[{"BuiltinRole":"org_role"}],"Exclusions":[],"Roles":[]}`))
			m.ExpectCommit()

			tokens, err := deviceauth.NewTokenManager([]byte("01234567890123456789012345678901"), time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			token, err := tokens.Issue(deviceauth.Identity{UserID: user, OrganizationID: bearerTestOrg, InstanceID: bearerTestInstance})
			if err != nil {
				t.Fatal(err)
			}
			var seen context.Context
			req := httptest.NewRequest(http.MethodGet, "http://instance.test/v1/openai-agents/connections", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			req = req.WithContext(contextkeys.WithRequestInstanceScope(context.Background(), contextkeys.RequestInstanceScope{OrganizationID: bearerTestOrg, InstanceID: bearerTestInstance}))
			rec := httptest.NewRecorder()
			WithDeviceTokenAuth(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { seen = r.Context() }), tokens, db, db).ServeHTTP(rec, req)
			if seen == nil {
				t.Fatalf("handler not reached, status=%d", rec.Code)
			}
			// Read back with the handler's own identity, nothing from the test.
			gotUser, gotInstance := contextkeys.GetUserID(seen), contextkeys.GetTenantID(seen)
			if gotUser != user || gotInstance != bearerTestInstance {
				t.Fatalf("context user=%q tenant=%q", gotUser, gotInstance)
			}
			d, ok := entryaccess.DecisionFrom(seen, gotUser, gotInstance)
			if !ok {
				t.Fatal("handler context carries no decision for its own user and instance")
			}
			known := floor == "enforce"
			if d.UserID != user || d.InstanceID != bearerTestInstance || d.OrgID != bearerTestOrg || !d.Allowed || d.Known != known {
				t.Fatalf("decision = %+v", d)
			}
			if known && (d.Mode != entryaccess.Enforce || d.Role != "member" || d.Perms.Empty()) {
				t.Fatalf("known decision = %+v", d)
			}
			if _, ok := entryaccess.DecisionFrom(seen, "44444444-4444-4444-4444-444444444444", gotInstance); ok {
				t.Fatal("decision served to another user")
			}
			deadline := time.Now().Add(time.Second)
			for m.ExpectationsWereMet() != nil && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
		})
	}
}
