package middleware

import (
	"context"
	"github.com/DATA-DOG/go-sqlmock"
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

func TestHTTPEntryChecksEvenCachedSession(t *testing.T) {
	for _, mode := range []string{"shadow", "enforce"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("EVS_ACCESS_ENTRY_MODE", mode)
			i, m := newHTTPSessionMock(t)
			i.SetEntryAuthorizationDB(i.sessionDB)
			i.sessionCache.Store("cookie\x00instance-b", sessionAuth{valid: true, userID: "22222222-2222-2222-2222-222222222222", tenantID: "instance-b", role: "member", expiresAt: time.Now().Add(30 * time.Second)})
			expectEntrySnapshot(m, "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222", "instance-b", true)
			for n := 0; n < 2; n++ {
				called := false
				req := httptest.NewRequest(http.MethodGet, "https://instance.test/v1/chat/completions", nil)
				req.AddCookie(&http.Cookie{Name: "es_everstack_session", Value: "cookie"})
				req = req.WithContext(httpHostScopedCtx())
				rec := httptest.NewRecorder()
				i.WithAPIKeyValidation(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true })).ServeHTTP(rec, req)
				if called != (mode == "shadow") || (mode == "enforce" && rec.Code != 401) {
					t.Fatalf("called=%v status=%d body=%s", called, rec.Code, rec.Body.String())
				}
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

func TestCookieControlsUsesPlatformDatabase(t *testing.T) {
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	for _, role := range []string{"owner", "excluded"} {
		t.Run(role, func(t *testing.T) {
			localRaw, local, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer localRaw.Close()
			platformRaw, platform, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer platformRaw.Close()
			localDB, platformDB := sqlx.NewDb(localRaw, "sqlmock"), sqlx.NewDb(platformRaw, "sqlmock")
			i := &APIKeyInterceptor{sessionDB: localDB}
			i.SetEntryAuthorizationDB(platformDB)
			const localID = "33333333-3333-3333-3333-333333333333"
			const platformID = "22222222-2222-2222-2222-222222222222"
			const org = "11111111-1111-1111-1111-111111111111"
			i.sessionCache.Store("cookie\x00instance-b", sessionAuth{valid: true, userID: localID, tenantID: "instance-b", role: "member", expiresAt: time.Now().Add(time.Minute)})
			local.ExpectQuery("SELECT external_id FROM everstack.users").WithArgs(localID).WillReturnRows(sqlmock.NewRows([]string{"external_id"}).AddRow("verified-cloud-subject"))
			platform.ExpectQuery("SELECT id::text FROM everstack.users").WithArgs("verified-cloud-subject").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(platformID))
			if role == "owner" {
				platform.ExpectBegin()
				platform.ExpectQuery("FROM everstack.organization_members").WithArgs(org, platformID).WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow("owner"))
				platform.ExpectCommit()
			} else {
				expectEntrySnapshot(platform, org, platformID, "instance-b", true)
			}
			var ctx context.Context = httpHostScopedCtx()
			result := i.resolveSession(ctx, "cookie")
			if result.valid != (role == "owner") {
				t.Fatalf("result=%+v", result)
			}
			if err := local.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
			if err := platform.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
