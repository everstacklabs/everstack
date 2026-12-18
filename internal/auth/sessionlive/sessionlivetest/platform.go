package sessionlivetest

import (
	"os"
	"path/filepath"
	"testing"
)

// NewPlatform exercises linked sessions, membership and revocation using
// a disposable CE database and only the columns the gateway tests use.
func NewPlatform(t *testing.T) *Env {
	t.Helper()
	e := NewCE(t)
	ddl, err := os.ReadFile(filepath.Join(repoRoot(t), "internal/auth/entryaccess/testdata/linked_session.sql"))
	if err != nil {
		t.Fatal(err)
	}
	e.Exec(t, string(ddl))
	e.baUser = "fixture-" + e.UserID.String()
	e.Exec(t, `UPDATE everstack.users SET external_id = $2 WHERE id = $1`, e.UserID, "ext-"+e.UserID.String())
	e.Exec(t, `INSERT INTO identity."user" (id, name, email, "emailVerified") VALUES ($1, 'Test', $2, true)`, e.baUser, e.baUser+"@example.test")
	return e
}
