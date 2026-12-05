package openaiapi

import (
	"context"
	"errors"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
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

func TestOpenAIUserBearerEntryExclusionAndForeignOrg(t *testing.T) {
	for _, foreign := range []bool{false, true} {
		t.Run(map[bool]string{false: "excluded", true: "foreign_org"}[foreign], func(t *testing.T) {
			t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
			db, m := newBearerAuthMock(t)
			org := bearerTestOrg
			if foreign {
				org = "33333333-3333-3333-3333-333333333333"
			} else {
				m.ExpectQuery("SELECT COALESCE\\(role,''\\) AS role").WillReturnRows(sqlmock.NewRows([]string{"role", "user_id"}).AddRow("member", "22222222-2222-2222-2222-222222222222"))
				m.ExpectQuery("user_credential_revocations").WillReturnRows(sqlmock.NewRows([]string{"revoked_at"}).AddRow(nil))
				m.ExpectQuery("FROM everstack.user_bans").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
				m.ExpectQuery("SELECT COUNT").WithArgs(bearerTestInstance, bearerTestOrg).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
				expectEntrySnapshot(m, bearerTestOrg, "22222222-2222-2222-2222-222222222222", bearerTestInstance, true)
			}
			status, user := serveBearer(t, db, deviceauth.Identity{UserID: "22222222-2222-2222-2222-222222222222", OrganizationID: org, InstanceID: bearerTestInstance})
			if status != http.StatusForbidden || user != "" {
				t.Fatalf("status=%d user=%q", status, user)
			}
		})
	}
}
func TestRecoveryEntryExcludedUserIsRefused(t *testing.T) {
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	db, m := newBearerAuthMock(t)
	m.ExpectQuery("SELECT COALESCE\\(role,''\\) FROM everstack.organization_members").WithArgs("22222222-2222-2222-2222-222222222222", bearerTestOrg).WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow("member"))
	m.ExpectQuery("SELECT COUNT").WithArgs(bearerTestInstance, bearerTestOrg).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	expectEntrySnapshot(m, bearerTestOrg, "22222222-2222-2222-2222-222222222222", bearerTestInstance, true)
	a, _ := NewPostgresRecoveryAuthorizer(db, db)
	if _, err := a.AuthorizeRecovery(context.Background(), Ownership{OrganizationID: bearerTestOrg, InstanceID: bearerTestInstance, PrincipalID: "22222222-2222-2222-2222-222222222222"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("err=%v", err)
	}
}

func TestBearerAndRecoveryUnavailablePolicyKeepCredentialChecks(t *testing.T) {
	for _, path := range []string{"bearer", "recovery"} {
		t.Run(path, func(t *testing.T) {
			t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
			db, m := newBearerAuthMock(t)
			const user = "22222222-2222-2222-2222-222222222222"
			if path == "bearer" {
				m.ExpectQuery("SELECT COALESCE").WithArgs(user, bearerTestOrg).WillReturnRows(sqlmock.NewRows([]string{"role", "user_id"}).AddRow("owner", user))
				m.ExpectQuery("user_credential_revocations").WillReturnRows(sqlmock.NewRows([]string{"revoked_at"}).AddRow(nil))
				m.ExpectQuery("FROM everstack.user_bans").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
			} else {
				m.ExpectQuery("SELECT COALESCE").WithArgs(user, bearerTestOrg).WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow("owner"))
			}
			m.ExpectQuery("SELECT COUNT").WithArgs(bearerTestInstance, bearerTestOrg).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
			if path == "recovery" {
				a, err := NewPostgresRecoveryAuthorizer(db, nil)
				if err != nil {
					t.Fatal(err)
				}
				// A policy that cannot be read is an outage, not a verdict on
				// the person. Every recovery caller refuses on any error.
				if _, err := a.AuthorizeRecovery(context.Background(), Ownership{OrganizationID: bearerTestOrg, InstanceID: bearerTestInstance, PrincipalID: user}); !errors.Is(err, ErrUnavailable) {
					t.Fatalf("err=%v", err)
				}
			} else {
				tokens, err := deviceauth.NewTokenManager([]byte("01234567890123456789012345678901"), time.Hour)
				if err != nil {
					t.Fatal(err)
				}
				token, err := tokens.Issue(deviceauth.Identity{UserID: user, OrganizationID: bearerTestOrg, InstanceID: bearerTestInstance})
				if err != nil {
					t.Fatal(err)
				}
				req := httptest.NewRequest("POST", "http://instance/v1/responses", nil)
				req.Header.Set("Authorization", "Bearer "+token)
				rec := httptest.NewRecorder()
				WithDeviceTokenAuth(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("nil policy admitted bearer") }), tokens, db, nil).ServeHTTP(rec, req)
				// Refused either way; 503 says the policy was unreadable.
				if rec.Code != http.StatusServiceUnavailable {
					t.Fatalf("status=%d", rec.Code)
				}
			}
			if err := m.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
