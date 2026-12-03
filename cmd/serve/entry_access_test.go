package serve

import (
	"database/sql"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/auth/sessionlive/sessionlivetest"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/jmoiron/sqlx"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// expectEntrySnapshot models an organization-scoped Controls read after the
// path's existing credential and membership checks have succeeded.
func expectEntrySnapshot(m sqlmock.Sqlmock, org, user, instance string, member bool) {
	m.ExpectBegin()
	rows := sqlmock.NewRows([]string{"role"})
	if member {
		rows.AddRow("member")
	}
	m.ExpectQuery("SELECT COALESCE\\(role,''\\) FROM everstack.organization_members").WithArgs(org, user).WillReturnRows(rows)
	if !member {
		m.ExpectRollback()
		return
	}
	m.ExpectQuery("SELECT to_regclass").WillReturnRows(sqlmock.NewRows([]string{"present"}).AddRow(true))
	m.ExpectQuery("JOIN everstack.workspaces").WithArgs(org, instance).WillReturnRows(sqlmock.NewRows([]string{"workspace"}).AddRow("workspace"))
	m.ExpectQuery("SELECT jsonb_build_object").WithArgs(org).WillReturnRows(sqlmock.NewRows([]string{"policy"}).AddRow(`{"Bindings":[{"BuiltinRole":"org_role"}],"Exclusions":[{"UserID":"` + user + `"}],"Roles":[]}`))
	m.ExpectCommit()
}

func TestGatewayCookieEntryExclusion(t *testing.T) {
	for _, mode := range []string{"shadow", "enforce"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("EVS_ACCESS_ENTRY_MODE", mode)
			raw, m, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			db := sqlx.NewDb(raw, "sqlmock")
			m.ExpectQuery(sessionlivetest.QueryPattern).WithArgs("cookie").WillReturnRows(sessionlivetest.LegacyRows("22222222-2222-2222-2222-222222222222", time.Now().Add(time.Hour)))
			m.ExpectQuery(`SELECT[\s\S]*tc\.instance_id::text[\s\S]*FROM everstack\.tenant_config AS tc`).WithArgs("prod-a1b2c3").WillReturnRows(sqlmock.NewRows([]string{"instance_id", "organization_id", "organization_slug"}).AddRow("instance", "11111111-1111-1111-1111-111111111111", "acme"))
			m.ExpectQuery(`SELECT COALESCE\(role, ''\) FROM everstack\.organization_members`).WithArgs("22222222-2222-2222-2222-222222222222", "11111111-1111-1111-1111-111111111111").WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow("member"))
			expectEntrySnapshot(m, "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222", "instance", true)
			req := httptest.NewRequest(http.MethodPost, "https://prod-a1b2c3.dev.eu-gra-1.everstack.ai/everstack.agents.v1.AgentsService/ListAgents", nil)
			req.AddCookie(&http.Cookie{Name: "es_everstack_session", Value: "cookie"})
			reached := false
			cookieSessionAuthMiddleware(func() *sqlx.DB { return db })(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reached = true
				if contextkeys.IsTenantAuthenticated(r.Context()) != (mode == "shadow") {
					t.Fatal("wrong admission")
				}
				if mode == "enforce" && !contextkeys.IsTenantAuthRejected(r.Context()) {
					t.Fatal("downstream can reauthenticate denied cookie")
				}
			})).ServeHTTP(httptest.NewRecorder(), req)
			if !reached {
				t.Fatal("enrichment middleware must preserve handler response")
			}
			if err := waitEntryExpectations(m); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func waitEntryExpectations(m sqlmock.Sqlmock) error {
	deadline := time.Now().Add(time.Second)
	for {
		err := m.ExpectationsWereMet()
		if err == nil || time.Now().After(deadline) {
			return err
		}
		time.Sleep(time.Millisecond)
	}
}

func TestRejectedLocalCookiePreservesPrivateControlsTarget(t *testing.T) {
	t.Setenv("EVS_PLATFORM_DSN", "configured-platform")
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	raw, m, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	db := sqlx.NewDb(raw, "sqlmock")
	m.ExpectQuery(sessionlivetest.QueryPattern).WithArgs("local-only-cookie").WillReturnError(sql.ErrNoRows)
	m.ExpectQuery(`SELECT[\s\S]*tc\.instance_id::text[\s\S]*FROM everstack\.tenant_config AS tc`).WithArgs("prod-a1b2c3").WillReturnRows(sqlmock.NewRows([]string{"instance_id", "organization_id", "organization_slug"}).AddRow("instance", "11111111-1111-1111-1111-111111111111", "acme"))
	expectEntrySnapshot(m, "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222", "instance", true)
	req := httptest.NewRequest(http.MethodPost, "https://prod-a1b2c3.dev.eu-gra-1.everstack.ai/everstack.auth.v1.AuthService/GetSession", nil)
	req.AddCookie(&http.Cookie{Name: "everstack_session", Value: "local-only-cookie"})
	called := false
	cookieSessionAuthMiddleware(func() *sqlx.DB { return db })(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if entryaccess.Allowed(r.Context(), db, "22222222-2222-2222-2222-222222222222", entryaccess.FromContext(r.Context()), "local-cookie-target") {
			t.Fatal("excluded local cookie admitted")
		}
		if _, ok := contextkeys.RequestInstanceScopeFromContext(r.Context()); ok {
			t.Fatal("rejected cookie exposed tenant scope")
		}
		if contextkeys.IsTenantAuthenticated(r.Context()) {
			t.Fatal("target granted identity")
		}
	})).ServeHTTP(httptest.NewRecorder(), req)
	if !called {
		t.Fatal("handler not reached")
	}
	if err := m.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
