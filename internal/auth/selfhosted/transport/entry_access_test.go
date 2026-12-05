package transport

import (
	"connectrpc.com/connect"
	"context"
	"errors"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/auth/selfhosted/service"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	authv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/auth/v1"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"net/http"
	"strings"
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

func TestCloudSignInEntryRefusesForeignUserAndExcludedMember(t *testing.T) {
	for _, member := range []bool{false, true} {
		t.Run(map[bool]string{false: "foreign_member", true: "excluded_member"}[member], func(t *testing.T) {
			t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
			env := newExchangeTestEnv(t, true)
			raw, m, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			env.handler.SetEntryAuthorizationDB(sqlx.NewDb(raw, "sqlmock"))
			user := uuid.New()
			now := time.Now()
			env.mock.ExpectQuery(`SELECT \* FROM everstack\.users WHERE external_id = \$1`).WithArgs("external-user").WillReturnRows(sqlmock.NewRows([]string{"id", "external_id", "email", "created_at", "updated_at"}).AddRow(user, "external-user", "test@example.test", now, now))
			env.mock.ExpectExec("UPDATE auth_config").WillReturnResult(sqlmock.NewResult(0, 0))
			platformUser := uuid.New()
			m.ExpectQuery("SELECT id::text FROM everstack.users").WithArgs("external-user").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(platformUser))
			expectEntrySnapshot(m, exchangeOrgA.String(), platformUser.String(), "instance-aaaa", member)
			rec := env.exchange(exchangeHostA, env.token("https://"+exchangeHostA, exchangeOrgA, "external-user"), &exchangeOrgA)
			if !locationHas(rec, "/login?error=no_organization") {
				t.Fatalf("status=%d location=%s", rec.Code, rec.Header().Get("Location"))
			}
			for _, stmt := range env.statements() {
				if strings.Contains(stmt, "INSERT INTO everstack.sessions") {
					t.Fatal("denied identity minted session")
				}
			}
			if err := m.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestLocalSessionEntryRefusesForeignUser(t *testing.T) {
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	env := newExchangeTestEnv(t, true)
	raw, m, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	env.handler.SetEntryAuthorizationDB(sqlx.NewDb(raw, "sqlmock"))
	user := uuid.New()
	env.mock.ExpectQuery(`SELECT \* FROM everstack\.users WHERE id = \$1`).WithArgs(user).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	expectEntrySnapshot(m, exchangeOrgA.String(), user.String(), "instance-1", false)
	if got := env.handler.resolveSessionUser(managedSessionContext(user, exchangeOrgA, "acme", "member"), http.Header{}); got != nil {
		t.Fatalf("foreign member synthesized session: %+v", got)
	}
	if err := m.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// A host rejection deliberately carries no authenticated tenant scope. The
// private Controls target must still reach the local-cookie fallback.
func TestLocalCookieEntryChecksRejectedHostTarget(t *testing.T) {
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	env := newExchangeTestEnv(t, true)
	raw, m, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	env.handler.SetEntryAuthorizationDB(sqlx.NewDb(raw, "sqlmock"))
	user := uuid.New()
	now := time.Now()
	env.mock.ExpectQuery(`SELECT \* FROM everstack\.sessions WHERE token = \$1`).WithArgs("local-cookie").WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "token", "expires_at", "created_at"}).AddRow(uuid.New(), user, "local-cookie", now.Add(time.Hour), now))
	env.mock.ExpectQuery(`SELECT \* FROM everstack\.users WHERE id = \$1`).WithArgs(user).WillReturnRows(sqlmock.NewRows([]string{"id", "external_id"}).AddRow(user, "cloud-subject"))
	env.mock.ExpectQuery(`SELECT o\.id, o\.slug, o\.name, m\.role`).WithArgs(user).WillReturnRows(sqlmock.NewRows([]string{"id", "slug", "name", "role"}).AddRow(exchangeOrgB, "foreign", "Foreign", "member"))
	platformUser := uuid.New()
	m.ExpectQuery("SELECT id::text FROM everstack.users").WithArgs("cloud-subject").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(platformUser))
	expectEntrySnapshot(m, exchangeOrgA.String(), platformUser.String(), "host-instance", false)
	ctx := entryaccess.WithTarget(contextkeys.WithTenantAuthRejected(context.Background()), entryaccess.Target{OrganizationID: exchangeOrgA.String(), InstanceID: "host-instance"})
	hdr := http.Header{}
	hdr.Set("Cookie", "everstack_session=local-cookie")
	if got := env.handler.resolveSessionUser(ctx, hdr); got != nil {
		t.Fatalf("rejected host local cookie admitted %+v", got)
	}
	if err := m.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSplitDBCloudSignInAndLocalCookieUsePlatformUser(t *testing.T) {
	for _, localCookie := range []bool{false, true} {
		for _, role := range []string{"owner", "excluded"} {
			t.Run(role+"/local="+map[bool]string{true: "yes", false: "no"}[localCookie], func(t *testing.T) {
				t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
				env := newExchangeTestEnv(t, true)
				raw, m, err := sqlmock.New()
				if err != nil {
					t.Fatal(err)
				}
				defer raw.Close()
				env.handler.SetEntryAuthorizationDB(sqlx.NewDb(raw, "sqlmock"))
				local, platform := uuid.New(), uuid.New()
				if local == platform {
					t.Fatal("fixture IDs equal")
				}
				subject := platform.String()
				now := time.Now()
				target := entryaccess.Target{OrganizationID: exchangeOrgA.String(), InstanceID: "configured-instance"}
				ctx := entryaccess.WithTarget(context.Background(), target)
				m.ExpectQuery("SELECT id::text FROM everstack.users").WithArgs(subject).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(platform))
				if role == "owner" {
					m.ExpectBegin()
					m.ExpectQuery("FROM everstack.organization_members").WithArgs(exchangeOrgA.String(), platform.String()).WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow("owner"))
					m.ExpectCommit()
				} else {
					expectEntrySnapshot(m, exchangeOrgA.String(), platform.String(), target.InstanceID, true)
				}
				admitted := false
				if localCookie {
					env.mock.ExpectQuery(`SELECT \* FROM everstack\.sessions WHERE token = \$1`).WithArgs("local-cookie").WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "token", "expires_at", "created_at"}).AddRow(uuid.New(), local, "local-cookie", now.Add(time.Hour), now))
					env.mock.ExpectQuery(`SELECT \* FROM everstack\.users WHERE id = \$1`).WithArgs(local).WillReturnRows(sqlmock.NewRows([]string{"id", "external_id"}).AddRow(local, subject))
					env.mock.ExpectQuery(`SELECT o\.id, o\.slug, o\.name, m\.role`).WithArgs(local).WillReturnRows(sqlmock.NewRows([]string{"id", "slug", "name", "role"}).AddRow(exchangeOrgA, "acme", "Acme", "member"))
					hdr := http.Header{}
					hdr.Set("Cookie", "everstack_session=local-cookie")
					admitted = env.handler.resolveSessionUser(ctx, hdr) != nil
				} else {
					env.mock.ExpectQuery(`SELECT \* FROM everstack\.users WHERE external_id = \$1`).WithArgs(subject).WillReturnRows(sqlmock.NewRows([]string{"id", "external_id", "email", "created_at", "updated_at"}).AddRow(local, subject, "test@example.test", now, now))
					env.mock.ExpectExec("UPDATE auth_config").WillReturnResult(sqlmock.NewResult(0, 0))
					user, err := env.handler.admitCloudSignIn(ctx, cloudSignIn{ExternalID: subject, Email: "test@example.test", OrgID: exchangeOrgA.String()})
					if role == "excluded" && !errors.Is(err, service.ErrNoOrganization) {
						t.Fatalf("err=%v", err)
					}
					admitted = user != nil && err == nil
				}
				if admitted != (role == "owner") {
					t.Fatalf("admitted=%v", admitted)
				}
				if err := m.ExpectationsWereMet(); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestLocalCookieMissingTargetManagedDeniesStandaloneKeepsSession(t *testing.T) {
	for _, managed := range []bool{false, true} {
		t.Run(map[bool]string{true: "managed", false: "standalone"}[managed], func(t *testing.T) {
			t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
			t.Setenv("EVS_PLATFORM_DSN", "")
			env := newExchangeTestEnv(t, managed)
			user := uuid.New()
			now := time.Now()
			env.mock.ExpectQuery(`SELECT \* FROM everstack\.sessions WHERE token = \$1`).WithArgs("local-cookie").WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "token", "expires_at", "created_at"}).AddRow(uuid.New(), user, "local-cookie", now.Add(time.Hour), now))
			env.mock.ExpectQuery(`SELECT \* FROM everstack\.users WHERE id = \$1`).WithArgs(user).WillReturnRows(sqlmock.NewRows([]string{"id", "external_id"}).AddRow(user, "cloud-subject"))
			env.mock.ExpectQuery(`SELECT o\.id, o\.slug, o\.name, m\.role`).WithArgs(user).WillReturnRows(sqlmock.NewRows([]string{"id", "slug", "name", "role"}).AddRow(exchangeOrgA, "acme", "Acme", "member"))
			hdr := http.Header{}
			hdr.Set("Cookie", "everstack_session=local-cookie")
			got := env.handler.resolveSessionUser(context.Background(), hdr)
			if (got == nil) != managed {
				t.Fatalf("managed=%v session=%+v", managed, got)
			}
		})
	}
}

func TestProtectedTeamMethodsCheckLocalCookieEntry(t *testing.T) {
	for _, method := range []string{"InviteTeamMember", "ListTeamMembers", "RemoveTeamMember", "RevokeInvitation"} {
		t.Run(method, func(t *testing.T) {
			t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
			env := newExchangeTestEnv(t, true)
			raw, m, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			env.handler.SetEntryAuthorizationDB(sqlx.NewDb(raw, "sqlmock"))
			user := uuid.New()
			platformUser := uuid.New()
			now := time.Now()
			env.mock.ExpectQuery(`SELECT \* FROM everstack\.sessions WHERE token = \$1`).WithArgs("local-cookie").WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "token", "expires_at", "created_at"}).AddRow(uuid.New(), user, "local-cookie", now.Add(time.Hour), now))
			env.mock.ExpectQuery(`SELECT \* FROM everstack\.users WHERE id = \$1`).WithArgs(user).WillReturnRows(sqlmock.NewRows([]string{"id", "external_id"}).AddRow(user, "cloud-subject"))
			env.mock.ExpectQuery(`SELECT o\.id, o\.slug, o\.name, m\.role`).WithArgs(user).WillReturnRows(sqlmock.NewRows([]string{"id", "slug", "name", "role"}).AddRow(exchangeOrgA, "acme", "Acme", "member"))
			m.ExpectQuery("SELECT id::text FROM everstack.users").WithArgs("cloud-subject").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(platformUser))
			expectEntrySnapshot(m, exchangeOrgA.String(), platformUser.String(), "instance", true)
			ctx := entryaccess.WithTarget(context.Background(), entryaccess.Target{OrganizationID: exchangeOrgA.String(), InstanceID: "instance"})
			hdr := http.Header{"Cookie": []string{"everstack_session=local-cookie"}}
			switch method {
			case "InviteTeamMember":
				req := connect.NewRequest(&authv1.InviteTeamMemberRequest{Email: "invite@example.test"})
				req.Header().Set("Cookie", hdr.Get("Cookie"))
				_, err = env.handler.InviteTeamMember(ctx, req)
			case "ListTeamMembers":
				req := connect.NewRequest(&authv1.ListTeamMembersRequest{})
				req.Header().Set("Cookie", hdr.Get("Cookie"))
				_, err = env.handler.ListTeamMembers(ctx, req)
			case "RemoveTeamMember":
				req := connect.NewRequest(&authv1.RemoveTeamMemberRequest{UserId: uuid.NewString()})
				req.Header().Set("Cookie", hdr.Get("Cookie"))
				_, err = env.handler.RemoveTeamMember(ctx, req)
			case "RevokeInvitation":
				req := connect.NewRequest(&authv1.RevokeInvitationRequest{InvitationId: uuid.NewString()})
				req.Header().Set("Cookie", hdr.Get("Cookie"))
				_, err = env.handler.RevokeInvitation(ctx, req)
			}
			if connect.CodeOf(err) != connect.CodeUnauthenticated {
				t.Fatalf("entry denied user reached %s: %v", method, err)
			}
			if err := m.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
