package middleware

import (
	"connectrpc.com/connect"
	"context"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess/entryaccesstest"
	"github.com/jmoiron/sqlx"
	"net/http"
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

func TestConnectEntryChecksEvenCachedSession(t *testing.T) {
	for _, mode := range []string{"shadow", "enforce"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("EVS_ACCESS_ENTRY_MODE", mode)
			raw, m, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			i := NewAPIKeyInterceptorWithSessionDB(false, nil, sqlx.NewDb(raw, "sqlmock"))
			entryaccesstest.StartGateway(i.entryDB, m)
			i.sessionCache.Store("cookie\x00instance-b", sessionAuth{valid: true, userID: "22222222-2222-2222-2222-222222222222", tenantID: "instance-b", role: "member", expiresAt: time.Now().Add(30 * time.Second)})
			expectEntrySnapshot(m, "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222", "instance-b", true)
			hdr := http.Header{}
			hdr.Set("Cookie", "es_everstack_session=cookie")
			for n := 0; n < 2; n++ {
				_, err := i.validateAPIKey(hostScopedCtx(), hdr, "/everstack.providers.v1.ProvidersService/GetConfigYAML", "corr")
				if (err == nil) != (mode == "shadow") {
					t.Fatalf("err=%v mode=%s", err, mode)
				}
			}
			if err := waitEntryExpectations(m); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestConnectCLIEntryExclusion(t *testing.T) {
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	raw, m, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	tokens, err := deviceauth.NewTokenManager([]byte("01234567890123456789012345678901"), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	const org = "11111111-1111-1111-1111-111111111111"
	tok, err := tokens.Issue(deviceauth.Identity{UserID: "22222222-2222-2222-2222-222222222222", OrganizationID: org, ClientID: "evs-cli"})
	if err != nil {
		t.Fatal(err)
	}
	i := &APIKeyConnectInterceptor{cliTokens: tokens, cliAuthDB: sqlx.NewDb(raw, "sqlmock")}
	m.ExpectQuery("FROM everstack.organization_members om").WithArgs("22222222-2222-2222-2222-222222222222", org, "instance-b").WillReturnRows(sqlmock.NewRows([]string{"role", "user_id"}).AddRow("member", "22222222-2222-2222-2222-222222222222"))
	m.ExpectQuery("user_credential_revocations").WillReturnRows(sqlmock.NewRows([]string{"revoked_at"}).AddRow(nil))
	m.ExpectQuery("FROM everstack.user_bans").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	expectEntrySnapshot(m, org, "22222222-2222-2222-2222-222222222222", "instance-b", true)
	hdr := http.Header{}
	hdr.Set("Authorization", "Bearer "+tok)
	if _, err := i.applyCLIBearerContext(hostScopedCtx(), hdr, "/everstack.agents.v1.AgentsService/ListAgents", "corr"); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("err=%v", err)
	}
	if err := waitEntryExpectations(m); err != nil {
		t.Fatal(err)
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
			i := &APIKeyConnectInterceptor{sessionDB: localDB}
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
			var ctx context.Context = hostScopedCtx()
			result := i.lookupSession(ctx, "cookie")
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

func TestConnectCLIEntryMissingTargetOnManagedGateway(t *testing.T) {
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	t.Setenv("EVS_PLATFORM_DSN", "configured-platform")
	raw, m, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	tokens, err := deviceauth.NewTokenManager([]byte("01234567890123456789012345678901"), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	const org = "11111111-1111-1111-1111-111111111111"
	tok, err := tokens.Issue(deviceauth.Identity{UserID: "22222222-2222-2222-2222-222222222222", OrganizationID: org, ClientID: "evs-cli"})
	if err != nil {
		t.Fatal(err)
	}
	i := &APIKeyConnectInterceptor{cliTokens: tokens, cliAuthDB: sqlx.NewDb(raw, "sqlmock")}
	m.ExpectQuery("FROM everstack.organization_members om").WithArgs("22222222-2222-2222-2222-222222222222", org).WillReturnRows(sqlmock.NewRows([]string{"role", "user_id"}).AddRow("member", "22222222-2222-2222-2222-222222222222"))
	m.ExpectQuery("user_credential_revocations").WillReturnRows(sqlmock.NewRows([]string{"revoked_at"}).AddRow(nil))
	m.ExpectQuery("FROM everstack.user_bans").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	hdr := http.Header{}
	hdr.Set("Authorization", "Bearer "+tok)
	if _, err := i.applyCLIBearerContext(context.Background(), hdr, "/everstack.agents.v1.AgentsService/ListAgents", "corr"); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("err=%v", err)
	}
	if err := waitEntryExpectations(m); err != nil {
		t.Fatal(err)
	}
}
