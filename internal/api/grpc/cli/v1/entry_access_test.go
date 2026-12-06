package v1

import (
	"connectrpc.com/connect"
	"context"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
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

func TestCLIHandlerEntryExclusion(t *testing.T) {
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
	s := &CLIServer{deviceTokens: tokens, authDB: sqlx.NewDb(raw, "sqlmock")}
	s.SetEntryAuthorizationDB(s.authDB)
	m.ExpectQuery("FROM everstack.organization_members om").WithArgs("22222222-2222-2222-2222-222222222222", org).WillReturnRows(sqlmock.NewRows([]string{"role", "user_id"}).AddRow("member", "22222222-2222-2222-2222-222222222222"))
	m.ExpectQuery("user_credential_revocations").WillReturnRows(sqlmock.NewRows([]string{"revoked_at"}).AddRow(nil))
	m.ExpectQuery("FROM everstack.user_bans").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	expectEntrySnapshot(m, org, "22222222-2222-2222-2222-222222222222", "instance", true)
	ctx := contextkeys.WithRequestInstanceScope(context.Background(), contextkeys.RequestInstanceScope{OrganizationID: org, InstanceID: "instance"})
	hdr := http.Header{}
	hdr.Set("Authorization", "Bearer "+tok)
	if _, err := s.resolveAPIKeyContext(ctx, hdr); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("err=%v", err)
	}
	if err := m.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCLIHandlerEntryMissingTargetOnManagedGateway(t *testing.T) {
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
	s := &CLIServer{deviceTokens: tokens, authDB: sqlx.NewDb(raw, "sqlmock")}
	s.SetEntryAuthorizationDB(s.authDB)
	m.ExpectQuery("FROM everstack.organization_members om").WithArgs("22222222-2222-2222-2222-222222222222", org).WillReturnRows(sqlmock.NewRows([]string{"role", "user_id"}).AddRow("member", "22222222-2222-2222-2222-222222222222"))
	m.ExpectQuery("user_credential_revocations").WillReturnRows(sqlmock.NewRows([]string{"revoked_at"}).AddRow(nil))
	m.ExpectQuery("FROM everstack.user_bans").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	hdr := http.Header{}
	hdr.Set("Authorization", "Bearer "+tok)
	if _, err := s.resolveAPIKeyContext(context.Background(), hdr); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("err=%v", err)
	}
	if err := m.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCLIMembershipAndPolicyUseSeparatePools(t *testing.T) {
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	raw, m, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	platform, policy, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer platform.Close()
	s := &CLIServer{authDB: sqlx.NewDb(raw, "sqlmock")}
	s.SetEntryAuthorizationDB(sqlx.NewDb(platform, "sqlmock"))
	const user = "22222222-2222-2222-2222-222222222222"
	const org = "11111111-1111-1111-1111-111111111111"
	m.ExpectQuery("FROM everstack.organization_members om").WithArgs(user, org).WillReturnRows(sqlmock.NewRows([]string{"role", "user_id"}).AddRow("owner", user))
	m.ExpectQuery("user_credential_revocations").WillReturnRows(sqlmock.NewRows([]string{"revoked_at"}).AddRow(nil))
	m.ExpectQuery("FROM everstack.user_bans").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	expectEntrySnapshot(policy, org, user, "instance", false)
	ctx := contextkeys.WithRequestInstanceScope(context.Background(), contextkeys.RequestInstanceScope{OrganizationID: org, InstanceID: "instance"})
	if err := s.requireCurrentMembership(ctx, &deviceauth.Identity{UserID: user, OrganizationID: org, IssuedAt: time.Now()}); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("err=%v", err)
	}
	for _, mock := range []sqlmock.Sqlmock{m, policy} {
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	}
}

// The CLI handlers authenticate inside the handler, so the decision travels
// on the principal they resolve. It is the decision for the member the token
// resolved to, on the instance the host selected.
func TestCLIHandlerPrincipalCarriesDecision(t *testing.T) {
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
	const user = "55555555-5555-5555-5555-555555555555"
	tok, err := tokens.Issue(deviceauth.Identity{UserID: user, OrganizationID: org, ClientID: "evs-cli"})
	if err != nil {
		t.Fatal(err)
	}
	s := &CLIServer{deviceTokens: tokens, authDB: sqlx.NewDb(raw, "sqlmock")}
	s.SetEntryAuthorizationDB(s.authDB)
	m.ExpectQuery("FROM everstack.organization_members om").WithArgs(user, org).WillReturnRows(sqlmock.NewRows([]string{"role", "user_id"}).AddRow("owner", user))
	m.ExpectQuery("user_credential_revocations").WillReturnRows(sqlmock.NewRows([]string{"revoked_at"}).AddRow(nil))
	m.ExpectQuery("FROM everstack.user_bans").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	m.ExpectBegin()
	m.ExpectQuery("SELECT COALESCE\\(role,''\\) FROM everstack.organization_members").WithArgs(org, user).WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow("owner"))
	m.ExpectCommit()
	ctx := contextkeys.WithRequestInstanceScope(context.Background(), contextkeys.RequestInstanceScope{OrganizationID: org, InstanceID: "instance"})
	hdr := http.Header{}
	hdr.Set("Authorization", "Bearer "+tok)
	principal, err := s.resolveAPIKeyContext(ctx, hdr)
	if err != nil {
		t.Fatalf("resolveAPIKeyContext: %v", err)
	}
	d := principal.Decision
	if d.UserID != principal.UserID || d.UserID != user || d.InstanceID != "instance" || d.OrgID != org || !d.Known || !d.Allowed || d.Role != "owner" || d.Perms.Empty() {
		t.Fatalf("decision = %+v", d)
	}
	if err := m.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
