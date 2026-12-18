package v1

import (
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess/entryaccesstest"
	sshpkg "github.com/everstacklabs/everstack/internal/ssh"
	"github.com/jmoiron/sqlx"
	"golang.org/x/crypto/ssh"
)

func TestSSHSignatureEntryEnforceAndShadow(t *testing.T) {
	for _, mode := range []string{"enforce", "shadow"} {
		for _, principal := range []string{"22222222-2222-2222-2222-222222222222", "apikey:key", "user_historical"} {
			t.Run(mode+"/"+principal, func(t *testing.T) {
				t.Setenv("EVS_ACCESS_ENTRY_MODE", mode)
				keyDB, keys, err := sqlmock.New(sqlmock.QueryMatcherOption(credentialBeforeTouchMatcher("user_ssh_keys")))
				if err != nil {
					t.Fatal(err)
				}
				defer keyDB.Close()
				policyDB, policy, err := sqlmock.New()
				if err != nil {
					t.Fatal(err)
				}
				defer policyDB.Close()
				policyPool := sqlx.NewDb(policyDB, "sqlmock")
				entryaccesstest.StartGateway(policyPool, policy)
				_, private, err := ed25519.GenerateKey(rand.Reader)
				if err != nil {
					t.Fatal(err)
				}
				signer, err := ssh.NewSignerFromKey(private)
				if err != nil {
					t.Fatal(err)
				}
				ts := strconv.FormatInt(time.Now().Unix(), 10)
				sig, err := signer.Sign(rand.Reader, []byte(ts+":sandbox"))
				if err != nil {
					t.Fatal(err)
				}
				q := url.Values{"ts": {ts}, "fp": {ssh.FingerprintSHA256(signer.PublicKey())}, "sig": {base64.StdEncoding.EncodeToString(ssh.Marshal(sig))}}
				keys.ExpectQuery("FROM user_ssh_keys").WithArgs("instance", ssh.FingerprintSHA256(signer.PublicKey())).WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "tenant_id", "public_key"}).AddRow(1, principal, "instance", string(ssh.MarshalAuthorizedKey(signer.PublicKey()))))
				human := principal == "22222222-2222-2222-2222-222222222222"
				if human {
					if mode == "shadow" {
						keys.MatchExpectationsInOrder(false)
					}
					keys.ExpectQuery("SELECT external_id FROM everstack.users").WithArgs(principal).WillReturnError(sql.ErrNoRows)
					policy.ExpectBegin()
					policy.ExpectQuery("SELECT tc.organization_id::text").WithArgs("instance", "").WillReturnRows(sqlmock.NewRows([]string{"org"}).AddRow("11111111-1111-1111-1111-111111111111"))
					policy.ExpectQuery("FROM everstack.organization_members").WithArgs("11111111-1111-1111-1111-111111111111", principal).WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow("member"))
					policy.ExpectQuery("SELECT to_regclass").WillReturnRows(sqlmock.NewRows([]string{"present"}).AddRow(true))
					policy.ExpectQuery("JOIN everstack.workspaces").WithArgs("11111111-1111-1111-1111-111111111111", "instance").WillReturnRows(sqlmock.NewRows([]string{"ws"}).AddRow("workspace"))
					policy.ExpectQuery("SELECT jsonb_build_object").WithArgs("11111111-1111-1111-1111-111111111111").WillReturnRows(sqlmock.NewRows([]string{"policy"}).AddRow(`{"Bindings":[{"BuiltinRole":"org_role"}],"Exclusions":[{"UserID":"` + principal + `"}]}`))
					policy.ExpectCommit()
				}
				deny := human && mode == "enforce"
				if !deny {
					keys.ExpectExec("UPDATE user_ssh_keys SET last_used_at").WithArgs(int64(1)).WillReturnResult(sqlmock.NewResult(0, 1))
				}
				s := &Server{sshKeyStore: sshpkg.NewKeyStore(sqlx.NewDb(keyDB, "sqlmock"))}
				s.SetEntryAuthorizationDB(policyPool)
				req := httptest.NewRequest("GET", "https://ignored-host/shell?"+q.Encode(), nil)
				err = s.authenticateShellRequest(req, "sandbox", "instance")
				if (err != nil) != deny {
					t.Fatalf("err=%v deny=%v", err, deny)
				}
				if deny && err.Error() != "SSH signature verification failed" {
					t.Fatalf("different invalid-signature response: %v", err)
				}
				deadline := time.Now().Add(time.Second)
				for {
					pe, ke := policy.ExpectationsWereMet(), keys.ExpectationsWereMet()
					if pe == nil && ke == nil {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("policy=%v keys=%v", pe, ke)
					}
					time.Sleep(time.Millisecond)
				}
			})
		}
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
