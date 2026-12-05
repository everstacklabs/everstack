package entryaccess

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"
)

const testOrg = "11111111-1111-1111-1111-111111111111"
const testUser = "22222222-2222-2222-2222-222222222222"

func mockStore(t *testing.T) (*sqlx.DB, sqlmock.Sqlmock) {
	raw, m, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := m.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
		raw.Close()
	})
	return sqlx.NewDb(raw, "sqlmock"), m
}
func expectMember(m sqlmock.Sqlmock, role string) {
	m.ExpectQuery("SELECT COALESCE\\(role,''\\) FROM everstack.organization_members").WithArgs(testOrg, testUser).WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow(role))
}
func expectPresence(m sqlmock.Sqlmock, present bool) {
	m.ExpectQuery("SELECT to_regclass").WillReturnRows(sqlmock.NewRows([]string{"present"}).AddRow(present))
}
func expectWorkspace(m sqlmock.Sqlmock) {
	m.ExpectQuery("JOIN everstack.workspaces w ON w.organization_id=tc.organization_id AND w.id=tc.workspace_id").WithArgs(testOrg, "instance").WillReturnRows(sqlmock.NewRows([]string{"workspace"}).AddRow("workspace"))
}
func TestSQLDefaultPolicyAndOrgScope(t *testing.T) {
	db, m := mockStore(t)
	m.ExpectBegin()
	expectMember(m, "member")
	expectPresence(m, true)
	expectWorkspace(m)
	m.ExpectQuery("SELECT jsonb_build_object").WithArgs(testOrg).WillReturnRows(sqlmock.NewRows([]string{"policy"}).AddRow(`{"Bindings":[{"BuiltinRole":"org_role"}],"Exclusions":[],"Roles":[]}`))
	m.ExpectCommit()
	s, err := loadSnapshot(context.Background(), db, Target{OrganizationID: testOrg, InstanceID: "instance"}, testUser)
	if err != nil || !decide(testUser, s).allowed {
		t.Fatalf("snapshot=%+v err=%v", s, err)
	}
}
func TestSQLNonmemberBeforePolicyAndAdminBeforeWorkspace(t *testing.T) {
	for _, role := range []string{"not_member", "owner", "admin"} {
		t.Run(role, func(t *testing.T) {
			db, m := mockStore(t)
			m.ExpectBegin()
			if role == "not_member" {
				m.ExpectQuery("FROM everstack.organization_members").WithArgs(testOrg, testUser).WillReturnError(sql.ErrNoRows)
				m.ExpectRollback()
			} else {
				expectMember(m, role)
				m.ExpectCommit()
			}
			s, err := loadSnapshot(context.Background(), db, Target{OrganizationID: testOrg, InstanceID: "instance"}, testUser)
			if err != nil || decide(testUser, s).allowed != (role != "not_member") {
				t.Fatalf("snapshot=%+v err=%v", s, err)
			}
		})
	}
}
func TestSQLMissingWorkspace(t *testing.T) {
	for _, role := range []string{"member", "viewer"} {
		t.Run(role, func(t *testing.T) {
			db, m := mockStore(t)
			m.ExpectBegin()
			expectMember(m, role)
			expectPresence(m, true)
			m.ExpectQuery("JOIN everstack.workspaces").WithArgs(testOrg, "instance").WillReturnError(sql.ErrNoRows)
			m.ExpectRollback()
			s, err := loadSnapshot(context.Background(), db, Target{OrganizationID: testOrg, InstanceID: "instance"}, testUser)
			if err != nil || decide(testUser, s).reason != "workspace_missing" {
				t.Fatalf("snapshot=%+v err=%v", s, err)
			}
		})
	}
}
func TestSQLLegacyFallback(t *testing.T) {
	for _, undefined := range []bool{false, true} {
		t.Run(boolName(undefined), func(t *testing.T) {
			db, m := mockStore(t)
			m.ExpectBegin()
			expectMember(m, "member")
			expectPresence(m, undefined)
			if undefined {
				expectWorkspace(m)
				m.ExpectQuery("SELECT jsonb_build_object").WithArgs(testOrg).WillReturnError(&pgconn.PgError{Code: "42P01", Message: `relation "everstack.org_access_bindings" does not exist`})
				m.ExpectRollback()
			} else {
				m.ExpectCommit()
			}
			c := newChecker()
			logs := 0
			c.warn = func(string, ...any) { logs++ }
			for i := 0; i < 2; i++ {
				if !c.allowed(context.Background(), db, testUser, Target{OrganizationID: testOrg, InstanceID: "instance"}, "test", Enforce) {
					t.Fatal("legacy member refused")
				}
			}
			if logs != 1 {
				t.Fatalf("fallback logged %d times", logs)
			}
		})
	}
}
func TestSQLMissingOtherTableFailsClosed(t *testing.T) {
	db, m := mockStore(t)
	m.ExpectBegin()
	expectMember(m, "member")
	expectPresence(m, true)
	expectWorkspace(m)
	m.ExpectQuery("SELECT jsonb_build_object").WillReturnError(&pgconn.PgError{Code: "42P01", Message: `relation "everstack.org_roles" does not exist`})
	m.ExpectRollback()
	s, err := loadSnapshot(context.Background(), db, Target{OrganizationID: testOrg, InstanceID: "instance"}, testUser)
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || s.legacy {
		t.Fatalf("snapshot=%+v err=%v", s, err)
	}
}
func TestSQLInstanceResolvesConfiguredOrg(t *testing.T) {
	db, m := mockStore(t)
	m.ExpectBegin()
	m.ExpectQuery("SELECT tc.organization_id::text").WithArgs("instance", "configured-slug").WillReturnRows(sqlmock.NewRows([]string{"org"}).AddRow(testOrg))
	m.ExpectQuery("FROM everstack.organization_members").WithArgs(testOrg, testUser).WillReturnError(sql.ErrNoRows)
	m.ExpectRollback()
	s, err := loadSnapshot(context.Background(), db, Target{OrganizationSlug: "configured-slug", InstanceID: "instance"}, testUser)
	if err != nil || decide(testUser, s).allowed {
		t.Fatalf("foreign member admitted: %+v err=%v", s, err)
	}
}

func TestNonUUIDIsNonmemberWithoutDatabaseCall(t *testing.T) {
	db, _ := mockStore(t)
	s, err := loadSnapshot(context.Background(), db, Target{OrganizationID: testOrg, InstanceID: "instance"}, "admin")
	if err != nil || decide("admin", s).reason != "not_org_member" {
		t.Fatalf("snapshot=%+v err=%v", s, err)
	}
	c := newChecker()
	c.warn = func(string, ...any) {}
	if c.allowed(context.Background(), db, "admin", Target{OrganizationID: testOrg, InstanceID: "instance"}, "test", Enforce) {
		t.Fatal("non-UUID admitted")
	}
}

func TestUnresolvedCloudIdentityDeniesAndWarnsOnce(t *testing.T) {
	db, m := mockStore(t)
	c := newChecker()
	logs := 0
	c.warn = func(string, ...any) { logs++ }
	for i := 0; i < 2; i++ {
		m.ExpectQuery("SELECT id::text FROM everstack.users").WithArgs("unknown-subject").WillReturnRows(sqlmock.NewRows([]string{"id"}))
		if c.check(context.Background(), db, "unknown-subject", Target{OrganizationID: testOrg, InstanceID: "instance"}, "signin", Enforce, true, nil) {
			t.Fatal("unknown identity admitted")
		}
	}
	if logs != 1 {
		t.Fatalf("warnings=%d", logs)
	}
}

func TestShadowUnresolvedIdentityLogsOnce(t *testing.T) {
	db, m := mockStore(t)
	c := newChecker()
	logs := 0
	c.warn = func(string, ...any) { logs++ }
	target := Target{OrganizationID: testOrg, InstanceID: "instance"}
	key := cacheKey{db: db, target: target, userID: "unknown-subject", path: "signin", external: true}
	for n := 0; n < 2; n++ {
		m.ExpectQuery("SELECT id::text FROM everstack.users").WithArgs("unknown-subject").WillDelayFor(10 * time.Millisecond).WillReturnRows(sqlmock.NewRows([]string{"id"}))
		if !c.check(context.Background(), db, "unknown-subject", target, "signin", Shadow, true, nil) {
			t.Fatal("shadow changed admission")
		}
		// Join only from the test; the request itself never waits.
		c.mu.Lock()
		pending := c.flights[key]
		c.mu.Unlock()
		if pending != nil {
			<-pending.done
		}
	}
	if logs != 1 {
		t.Fatalf("warnings=%d", logs)
	}
}

// Adapted from sshproxy_nildb_probe_test.go: assert the policy-pool contract
// instead of merely logging the nil-pool denial. The cmd/serve startup tests
// separately ensure that the real standalone SSH process supplies this pool.
func TestSSHProxyPolicyPoolContract(t *testing.T) {
	t.Setenv("EVS_PLATFORM_DSN", "configured-platform")
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	target := Target{OrganizationID: testOrg, InstanceID: "instance"}
	c := newChecker()
	logs := 0
	c.warn = func(string, ...any) { logs++ }
	if c.allowed(context.Background(), nil, testUser, target, "ssh_user_key", modeFromEnv()) {
		t.Fatal("missing managed policy admitted a human")
	}
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "shadow")
	if !c.allowed(context.Background(), nil, testUser, target, "ssh_user_key", modeFromEnv()) {
		t.Fatal("shadow changed admission")
	}
	c.allowed(context.Background(), nil, testUser, target, "ssh_user_key", Enforce) // join detached shadow work
	if logs != 1 {
		t.Fatalf("missing-pool warnings=%d, want one", logs)
	}
	for _, role := range []string{"owner", "admin"} {
		db, m := mockStore(t)
		m.ExpectBegin()
		m.ExpectQuery("FROM everstack.organization_members").WithArgs(testOrg, testUser).WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow(role))
		m.ExpectCommit()
		if !c.allowed(context.Background(), db, testUser, target, "ssh_user_key", Enforce) {
			t.Fatalf("configured platform pool refused %s", role)
		}
	}
}
