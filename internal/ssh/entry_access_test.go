package ssh

import (
	"context"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/jmoiron/sqlx"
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
				raw, keys, err := sqlmock.New()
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
				now := time.Now()
				// Token organization is deliberately different. Only the persisted instance
				// may select the organization for the policy query.
				keys.ExpectQuery("FROM sandbox_ssh_tokens").WillReturnRows(sqlmock.NewRows([]string{"id", "organization_id", "tenant_id", "instance_id", "sandbox_id", "created_by", "expires_at", "created_at"}).AddRow("token", "untrusted-token-org", "tenant", "instance", "sandbox", creator, now.Add(24*time.Hour), now))
				human := creator == "22222222-2222-2222-2222-222222222222"
				if human {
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
