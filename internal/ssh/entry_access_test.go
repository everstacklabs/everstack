package ssh

import (
	"context"
	"database/sql"
	"errors"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess/entryaccesstest"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/jmoiron/sqlx"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSSHUserEntryRevokesStaleSandboxGrant(t *testing.T) {
	for _, member := range []bool{false, true} {
		t.Run(map[bool]string{false: "foreign_org_user", true: "excluded_member"}[member], func(t *testing.T) {
			t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
			p, keyMock := newResolutionProxy(t, []resolutionKey{{1, "22222222-2222-2222-2222-222222222222", "instance"}}, map[string]*sandbox.Instance{"sbx": runningSSHInstance("sbx", "instance", "sandbox", "code")})
			keyMock.ExpectQuery(`SELECT COUNT\(\*\) FROM sandbox_ssh_access`).WithArgs("sbx", "22222222-2222-2222-2222-222222222222", "instance").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
			raw, m, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			p.config.AuthorizationDB = sqlx.NewDb(raw, "sqlmock")
			keyMock.ExpectQuery("SELECT external_id FROM everstack.users").WithArgs("22222222-2222-2222-2222-222222222222").WillReturnError(sql.ErrNoRows)
			m.ExpectBegin()
			m.ExpectQuery("SELECT tc.organization_id::text").WithArgs("instance", "").WillReturnRows(sqlmock.NewRows([]string{"11111111-1111-1111-1111-111111111111"}).AddRow("11111111-1111-1111-1111-111111111111"))
			// The instance lookup and policy read share one snapshot.
			rows := sqlmock.NewRows([]string{"role"})
			if member {
				rows.AddRow("member")
			}
			m.ExpectQuery("FROM everstack.organization_members").WithArgs("11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222").WillReturnRows(rows)
			if member {
				m.ExpectQuery("SELECT to_regclass").WillReturnRows(sqlmock.NewRows([]string{"present"}).AddRow(true))
				m.ExpectQuery("JOIN everstack.workspaces").WithArgs("11111111-1111-1111-1111-111111111111", "instance").WillReturnRows(sqlmock.NewRows([]string{"workspace"}).AddRow("workspace"))
				m.ExpectQuery("SELECT jsonb_build_object").WithArgs("11111111-1111-1111-1111-111111111111").WillReturnRows(sqlmock.NewRows([]string{"policy"}).AddRow(`{"Bindings":[{"BuiltinRole":"org_role"}],"Exclusions":[{"UserID":"22222222-2222-2222-2222-222222222222"}]}`))
				m.ExpectCommit()
			} else {
				m.ExpectRollback()
			}
			if perms, err := p.publicKeyCallback(fakeConnMeta{user: "sbx"}, testPublicKey(t)); err == nil || perms != nil {
				t.Fatalf("perms=%+v err=%v", perms, err)
			}
			if err := m.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
			if err := keyMock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTemporarySSHTokenRechecksHumanCreator(t *testing.T) {
	for _, mode := range []string{"enforce", "shadow"} {
		for _, creator := range []string{"22222222-2222-2222-2222-222222222222", "apikey:key", "user_historical"} {
			t.Run(mode+"/"+creator, func(t *testing.T) {
				t.Setenv("EVS_ACCESS_ENTRY_MODE", mode)
				raw, keys, err := sqlmock.New(sqlmock.QueryMatcherOption(credentialBeforeTouchMatcher("sandbox_ssh_tokens")))
				if err != nil {
					t.Fatal(err)
				}
				defer raw.Close()
				platform, policy, err := sqlmock.New()
				if err != nil {
					t.Fatal(err)
				}
				defer platform.Close()
				mgr := &sandbox.SandboxManager{}
				inst := runningSSHInstance("sandbox", "instance", "sandbox", "code")
				inst.InstanceID = "instance"
				mgr.SeedInstancesForTest(map[string]*sandbox.Instance{"sandbox": inst})
				p := NewProxy(ProxyConfig{KeyStore: NewKeyStore(sqlx.NewDb(raw, "sqlmock")), SandboxManager: mgr, AuthorizationDB: sqlx.NewDb(platform, "sqlmock")})
				entryaccesstest.StartGateway(p.config.AuthorizationDB, policy)
				now := time.Now()
				// Token organization is deliberately different. Only the persisted instance
				// may select the organization for the policy query.
				keys.ExpectQuery("FROM sandbox_ssh_tokens").WillReturnRows(sqlmock.NewRows([]string{"id", "organization_id", "tenant_id", "instance_id", "sandbox_id", "created_by", "expires_at", "created_at"}).AddRow("token", "untrusted-token-org", "tenant", "instance", "sandbox", creator, now.Add(24*time.Hour), now))
				human := creator == "22222222-2222-2222-2222-222222222222"
				if human {
					if mode == "shadow" {
						keys.MatchExpectationsInOrder(false)
					}
					keys.ExpectQuery("SELECT external_id FROM everstack.users").WithArgs(creator).WillReturnError(sql.ErrNoRows)
					policy.ExpectBegin()
					policy.ExpectQuery("SELECT tc.organization_id::text").WithArgs("instance", "").WillReturnRows(sqlmock.NewRows([]string{"org"}).AddRow("11111111-1111-1111-1111-111111111111"))
					policy.ExpectQuery("FROM everstack.organization_members").WithArgs("11111111-1111-1111-1111-111111111111", creator).WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow("member"))
					policy.ExpectQuery("SELECT to_regclass").WillReturnRows(sqlmock.NewRows([]string{"present"}).AddRow(true))
					policy.ExpectQuery("JOIN everstack.workspaces").WithArgs("11111111-1111-1111-1111-111111111111", "instance").WillReturnRows(sqlmock.NewRows([]string{"ws"}).AddRow("workspace"))
					policy.ExpectQuery("SELECT jsonb_build_object").WithArgs("11111111-1111-1111-1111-111111111111").WillReturnRows(sqlmock.NewRows([]string{"policy"}).AddRow(`{"Bindings":[{"BuiltinRole":"org_role"}],"Exclusions":[{"UserID":"` + creator + `"}]}`))
					policy.ExpectCommit()
				}
				deny := human && mode == "enforce"
				if !deny {
					keys.ExpectExec("UPDATE sandbox_ssh_tokens").WithArgs("token", "203.0.113.7").WillReturnResult(sqlmock.NewResult(0, 1))
				}
				perms, err := p.tokenPermissions(context.Background(), fakeConnMeta{user: "sandbox"}, "ssht_token", "")
				if (err != nil) != deny || (perms == nil) != deny {
					t.Fatalf("perms=%v err=%v", perms, err)
				}
				waitForSSHExpectations(t, keys)
				waitForSSHExpectations(t, policy)
			})
		}
	}
}

func TestStoredSSHPrincipalsUseLocalIdentityLink(t *testing.T) {
	for _, path := range []string{"key", "token"} {
		t.Run(path, func(t *testing.T) {
			t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
			const localUser = "22222222-2222-2222-2222-222222222222"
			const platformUser = "33333333-3333-3333-3333-333333333333"
			const org = "11111111-1111-1111-1111-111111111111"
			inst := runningSSHInstance("sandbox", "instance", "sandbox", "code")
			inst.InstanceID = "instance"
			var p *Proxy
			var keys sqlmock.Sqlmock
			if path == "key" {
				p, keys = newResolutionProxy(t, []resolutionKey{{1, localUser, "instance"}}, map[string]*sandbox.Instance{"sandbox": inst})
				keys.ExpectQuery(`SELECT COUNT\(\*\) FROM sandbox_ssh_access`).WithArgs("sandbox", localUser, "instance").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
			} else {
				raw, m, err := sqlmock.New()
				if err != nil {
					t.Fatal(err)
				}
				defer raw.Close()
				keys = m
				mgr := &sandbox.SandboxManager{}
				mgr.SeedInstancesForTest(map[string]*sandbox.Instance{"sandbox": inst})
				p = NewProxy(ProxyConfig{KeyStore: NewKeyStore(sqlx.NewDb(raw, "sqlmock")), SandboxManager: mgr})
				keys.ExpectQuery("FROM sandbox_ssh_tokens").WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "instance_id", "sandbox_id", "created_by", "expires_at", "created_at"}).AddRow("token", "instance", "instance", "sandbox", localUser, time.Now().Add(time.Hour), time.Now()))
			}
			raw, policy, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			p.config.AuthorizationDB = sqlx.NewDb(raw, "sqlmock")
			keys.ExpectQuery("SELECT external_id FROM everstack.users").WithArgs(localUser).WillReturnRows(sqlmock.NewRows([]string{"external_id"}).AddRow("cloud-subject"))
			policy.ExpectQuery("SELECT id::text FROM everstack.users").WithArgs("cloud-subject").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(platformUser))
			policy.ExpectBegin()
			policy.ExpectQuery("SELECT tc.organization_id::text").WithArgs("instance", "").WillReturnRows(sqlmock.NewRows([]string{"org"}).AddRow(org))
			policy.ExpectQuery("FROM everstack.organization_members").WithArgs(org, platformUser).WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow("owner"))
			policy.ExpectCommit()
			if path == "key" {
				keys.ExpectExec("UPDATE user_ssh_keys SET last_used_at").WithArgs(int64(1)).WillReturnResult(sqlmock.NewResult(0, 1))
				if perms, err := p.publicKeyCallback(fakeConnMeta{user: "sandbox"}, testPublicKey(t)); err != nil || perms == nil {
					t.Fatalf("local key owner refused: %v", err)
				}
			} else {
				keys.ExpectExec("UPDATE sandbox_ssh_tokens").WithArgs("token", "203.0.113.7").WillReturnResult(sqlmock.NewResult(0, 1))
				if perms, err := p.tokenPermissions(context.Background(), fakeConnMeta{user: "sandbox"}, "ssht_token", ""); err != nil || perms == nil {
					t.Fatalf("local token creator refused: %v", err)
				}
			}
			waitForSSHExpectations(t, keys)
			waitForSSHExpectations(t, policy)
		})
	}
}

// Preserve the original credential-before-last-used ordering assertion while
// allowing the new detached identity lookup to race with that background write.
func credentialBeforeTouchMatcher(table string) sqlmock.QueryMatcher {
	var credentialSeen atomic.Bool
	return sqlmock.QueryMatcherFunc(func(expected, actual string) error {
		if err := sqlmock.QueryMatcherRegexp.Match(expected, actual); err != nil {
			return err
		}
		if strings.Contains(actual, "FROM "+table) {
			credentialSeen.Store(true)
		}
		if strings.HasPrefix(expected, "UPDATE ") && !credentialSeen.Load() {
			return errors.New("last-used write preceded credential lookup")
		}
		return nil
	})
}

func TestProtectedShellWaitsForColdShadowDecision(t *testing.T) {
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "shadow")
	const user = "22222222-2222-2222-2222-222222222222"
	const org = "11111111-1111-1111-1111-111111111111"
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	db := sqlx.NewDb(raw, "sqlmock")
	entryaccesstest.StartGateway(db, mock)
	mgr := &sandbox.SandboxManager{}
	mgr.SetReleaseAccess(func(context.Context, string) bool { return false })
	p := NewProxy(ProxyConfig{KeyStore: NewKeyStore(db), AuthorizationDB: db, SandboxManager: mgr})
	orgLookup := func() {
		mock.ExpectQuery("SELECT tc.organization_id::text").WithArgs("instance", "").
			WillReturnRows(sqlmock.NewRows([]string{"org"}).AddRow(org))
	}
	orgLookup()
	mock.ExpectQuery("access_enforcement").WithArgs(org).WillReturnRows(sqlmock.NewRows([]string{"mode"}).AddRow("shadow"))
	mock.ExpectBegin()
	orgLookup()
	mock.ExpectQuery("FROM everstack.organization_members").WithArgs(org, user).WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow("owner"))
	mock.ExpectCommit()
	if !p.authorizedShell(t.Context(), user, "instance", "sb", "ssh_user_key") {
		t.Fatal("authorized SSH owner could not open a protected VM on first use")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSSHMachineCredentialsDoNotInheritPrivateReleaseAccess(t *testing.T) {
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	db := sqlx.NewDb(raw, "sqlmock")
	manager := &sandbox.SandboxManager{}
	manager.SetDBForTest(db)
	manager.SetReleaseAccess(func(context.Context, string) bool { return false })
	p := NewProxy(ProxyConfig{KeyStore: NewKeyStore(db), SandboxManager: manager})
	for _, method := range []string{"ssh_user_key", "ssh_temporary_token"} {
		for _, private := range []bool{false, true} {
			mock.ExpectQuery("SELECT EXISTS.*sandbox_app_private_machines").WithArgs("sb").
				WillReturnRows(sqlmock.NewRows([]string{"private"}).AddRow(private))
			if p.authorizedShell(t.Context(), "apikey:key", "instance", "sb", method) == private {
				t.Fatalf("%s ignored private machine state %v", method, private)
			}
		}
		mock.ExpectQuery("SELECT EXISTS.*sandbox_app_private_machines").WithArgs("sb").WillReturnError(errors.New("unavailable"))
		if p.authorizedShell(t.Context(), "apikey:key", "instance", "sb", method) {
			t.Fatalf("%s ignored marker lookup error", method)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
