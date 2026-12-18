package receipts

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/services/encryption"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func keyring(t *testing.T, active string, ids ...string) *encryption.CredentialCipher {
	t.Helper()
	keys := map[string]string{}
	for _, id := range ids {
		keys[id] = strings.Repeat(id, 32)
	}
	cipher, err := encryption.NewCredentialCipher(active, keys, "", false)
	require.NoError(t, err)
	return cipher
}

func fixture(t *testing.T) (*Store, Key, Claim) {
	t.Helper()
	s := &Store{DB: migratedpg.New(t, "receipts"), Cipher: keyring(t, "a", "a")}
	k := Key{Tenant: "one", RequestID: uuid.NewString()}
	c := Claim{
		Operation: "hosting.database.create", Actor: "owner", Membership: "member-a",
		Project: "project", Environment: "production", Component: "db",
		Input: struct {
			Secret   string
			Revision int64
		}{"private-edit", 9007199254740993},
	}
	return s, k, c
}

func record(t *testing.T, s *Store, k Key, c Claim, id string) {
	t.Helper()
	tx := s.DB.MustBegin()
	defer tx.Rollback()
	require.NoError(t, s.LockTx(t.Context(), tx, k))
	raw, hit, err := s.CheckTx(t.Context(), tx, k, c)
	require.NoError(t, err)
	require.False(t, hit)
	require.Nil(t, raw)
	require.NoError(t, s.RecordTx(t.Context(), tx, k, c, map[string]string{"service_id": id}))
	require.NoError(t, tx.Commit())
}

func TestReceiptIdentityAndReplay(t *testing.T) {
	s, k, c := fixture(t)
	ctx := t.Context()
	record(t, s, k, c, "db-one")
	// Same UUID, independent instance. Neither the read nor the lock crosses tenants.
	other := Key{"two", k.RequestID}
	tx := s.DB.MustBegin()
	defer tx.Rollback()
	require.NoError(t, s.LockTx(ctx, tx, k))
	raw, hit, err := s.Peek(ctx, other, c)
	require.NoError(t, err)
	require.False(t, hit)
	require.Nil(t, raw)
	record(t, s, other, c, "db-two")
	raw, hit, err = s.Peek(ctx, other, c)
	require.NoError(t, err)
	require.True(t, hit)
	require.JSONEq(t, `{"service_id":"db-two"}`, string(raw))

	k.RequestID = strings.ToUpper(k.RequestID)
	c.Input = map[string]any{"Revision": int64(9007199254740993), "Secret": "private-edit"}
	raw, hit, err = s.Peek(ctx, k, c)
	require.NoError(t, err)
	require.True(t, hit)
	require.JSONEq(t, `{"service_id":"db-one"}`, string(raw))
	locked, hit, err := s.CheckTx(ctx, tx, k, c)
	require.NoError(t, err)
	require.True(t, hit)
	require.Equal(t, raw, locked)

	for name, change := range map[string]func(*Claim){
		"actor":       func(q *Claim) { q.Actor = "someone-else" },
		"membership":  func(q *Claim) { q.Membership = "rejoined" },
		"operation":   func(q *Claim) { q.Operation = "hosting.app_start" },
		"project":     func(q *Claim) { q.Project = "other" },
		"environment": func(q *Claim) { q.Environment = "preview" },
		"component":   func(q *Claim) { q.Component = "" },
		"secret":      func(q *Claim) { q.Input = json.RawMessage(`{"Secret":"changed","Revision":9007199254740993}`) },
		"revision":    func(q *Claim) { q.Input = json.RawMessage(`{"Secret":"private-edit","Revision":9007199254740992}`) },
	} {
		t.Run(name, func(t *testing.T) {
			q := c
			change(&q)
			raw, hit, err := s.Peek(ctx, k, q)
			require.ErrorIs(t, err, ErrConflict)
			require.False(t, hit)
			require.Nil(t, raw)
			raw, hit, err = s.CheckTx(ctx, tx, k, q)
			require.ErrorIs(t, err, ErrConflict)
			require.False(t, hit)
			require.Nil(t, raw)
		})
	}
	// Even if a caller omits CheckTx, a duplicate must abort its writes.
	tx.MustExec(`INSERT INTO hosting_projects(id,tenant_id,slug,name,created_by) VALUES('p','one','shop','Shop','owner')`)
	require.ErrorIs(t, s.RecordTx(ctx, tx, k, c, map[string]string{"service_id": "wrong"}), ErrConflict)
	require.Error(t, tx.Commit())
	var count int
	require.NoError(t, s.DB.Get(&count, "SELECT count(*) FROM hosting_projects"))
	require.Zero(t, count)
}

func TestReceiptWaitingRetry(t *testing.T) {
	s, k, c := fixture(t)
	for _, commit := range []bool{true, false} {
		t.Run(fmt.Sprintf("commit=%t", commit), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			k.RequestID = uuid.NewString()
			first, retry := s.DB.MustBegin(), s.DB.MustBegin()
			defer first.Rollback()
			defer retry.Rollback()
			var holder, waiter int
			require.NoError(t, first.Get(&holder, "SELECT pg_backend_pid()"))
			require.NoError(t, retry.Get(&waiter, "SELECT pg_backend_pid()"))
			require.NoError(t, s.LockTx(ctx, first, k))
			write := func(tx *sqlx.Tx, id string) {
				tx.MustExec(`INSERT INTO hosting_projects(id,tenant_id,slug,name,created_by) VALUES($1,'one',$2,'Shop','owner')`,
					id, "shop-"+k.RequestID)
				require.NoError(t, s.RecordTx(ctx, tx, k, c, map[string]string{"project_id": id}))
			}
			id := "first-" + k.RequestID
			write(first, id)
			raw, hit, err := s.Peek(ctx, k, c)
			require.NoError(t, err)
			require.False(t, hit)
			require.Nil(t, raw)
			done := make(chan error, 1)
			go func() { done <- s.LockTx(ctx, retry, Key{k.Tenant, strings.ToUpper(k.RequestID)}) }()
			require.Eventually(t, func() bool {
				var blocked bool
				return s.DB.GetContext(ctx, &blocked, `SELECT $1=ANY(pg_blocking_pids($2))`, holder, waiter) == nil && blocked
			}, 3*time.Second, 10*time.Millisecond)
			if commit {
				require.NoError(t, first.Commit())
			} else {
				require.NoError(t, first.Rollback())
			}
			require.NoError(t, <-done)
			raw, hit, err = s.CheckTx(ctx, retry, k, c)
			require.NoError(t, err)
			require.Equal(t, commit, hit)
			if commit {
				require.JSONEq(t, `{"project_id":"`+id+`"}`, string(raw))
				changed := c
				changed.Membership = "rejoined"
				raw, hit, err = s.CheckTx(ctx, retry, k, changed)
				require.ErrorIs(t, err, ErrConflict)
				require.False(t, hit)
				require.Nil(t, raw)
			} else {
				require.Nil(t, raw)
				id = "retry-" + k.RequestID
				write(retry, id)
			}
			require.NoError(t, retry.Commit())
			var actual string
			require.NoError(t, s.DB.Get(&actual, `SELECT id FROM hosting_projects WHERE tenant_id='one' AND slug=$1`, "shop-"+k.RequestID))
			require.Equal(t, id, actual)
			raw, hit, err = s.Peek(ctx, k, c)
			require.NoError(t, err)
			require.True(t, hit)
			require.JSONEq(t, `{"project_id":"`+actual+`"}`, string(raw))
		})
	}
	tx, err := s.DB.BeginTxx(t.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	require.NoError(t, err)
	defer tx.Rollback()
	require.ErrorIs(t, s.LockTx(t.Context(), tx, k), ErrInvalid)
}

func TestReceiptRotationAndIntegrity(t *testing.T) {
	s, k, c := fixture(t)
	ctx := t.Context()
	record(t, s, k, c, "db-one")
	rotated := &Store{DB: s.DB, Cipher: keyring(t, "b", "a", "b")}
	_, hit, err := rotated.Peek(ctx, k, c)
	require.NoError(t, err)
	require.True(t, hit)
	next := Key{k.Tenant, uuid.NewString()}
	record(t, rotated, next, c, "db-one")
	retired := &Store{DB: s.DB, Cipher: keyring(t, "b", "b")}
	_, hit, err = retired.Peek(ctx, next, c)
	require.NoError(t, err)
	require.True(t, hit)
	for _, store := range []*Store{retired, {DB: s.DB}} {
		raw, hit, err := store.Peek(ctx, k, c)
		require.ErrorIs(t, err, ErrUnavailable)
		require.Nil(t, raw)
		require.False(t, hit)
	}
	var distinct int
	var hidden bool
	require.NoError(t, s.DB.QueryRow(`SELECT count(DISTINCT input_mac),bool_and(
 mac_version=1 AND octet_length(input_mac)=32 AND sealed_mac_key LIKE 'evscred:v1:%'
 AND to_jsonb(r)::text NOT LIKE '%private-edit%') FROM hosting_operation_receipts r WHERE tenant_id='one'`).Scan(&distinct, &hidden))
	require.Equal(t, 2, distinct)
	require.True(t, hidden)
	for _, update := range []string{
		`result='{"service_id":"other"}'`, `mac_version=2`, `input_mac=decode(repeat('00',32),'hex')`,
		`sealed_mac_key=(SELECT sealed_mac_key FROM hosting_operation_receipts WHERE tenant_id=$1 AND request_id<>$2)`,
	} {
		tx := s.DB.MustBegin()
		defer tx.Rollback()
		require.NoError(t, rotated.LockTx(ctx, tx, k))
		tx.MustExec(`UPDATE hosting_operation_receipts SET `+update+` WHERE tenant_id=$1 AND request_id=$2`, k.Tenant, k.RequestID)
		raw, hit, err := rotated.CheckTx(ctx, tx, k, c)
		require.ErrorIs(t, err, ErrUnavailable)
		require.False(t, hit)
		require.Nil(t, raw)
		require.NoError(t, tx.Rollback())
	}
}

func TestReceiptExpiryAndSweep(t *testing.T) {
	s, k, c := fixture(t)
	ctx := t.Context()
	record(t, s, k, c, "db-one")
	other := Key{"two", k.RequestID}
	app := c
	app.Operation = "hosting.app_start"
	record(t, s, other, app, "db-two")
	custom := Key{"one", uuid.NewString()}
	c.TTL = time.Hour
	record(t, s, custom, c, "custom")
	for key, want := range map[Key]int{k: 7 * 24, other: 30 * 24, custom: 1} {
		var hours int
		require.NoError(t, s.DB.Get(&hours, `SELECT (extract(epoch FROM expires_at-created_at)/3600)::int
 FROM hosting_operation_receipts WHERE tenant_id=$1 AND request_id=$2`, key.Tenant, key.RequestID))
		require.Equal(t, want, hours)
	}
	// The transaction predates expiry. A stale now() would replay the old row.
	tx := s.DB.MustBegin()
	defer tx.Rollback()
	require.NoError(t, s.LockTx(ctx, tx, k))
	const expire = `UPDATE hosting_operation_receipts SET created_at=statement_timestamp()-interval '1 day',
 expires_at=statement_timestamp() WHERE tenant_id='one'`
	pgscratch.MustExec(t, s.DB, expire)
	raw, hit, err := s.CheckTx(ctx, tx, k, c)
	require.NoError(t, err)
	require.False(t, hit)
	require.Nil(t, raw)
	require.NoError(t, s.RecordTx(ctx, tx, k, c, map[string]string{"service_id": "replacement"}))
	require.NoError(t, tx.Commit())
	raw, hit, err = s.Peek(ctx, k, c)
	require.NoError(t, err)
	require.True(t, hit)
	require.JSONEq(t, `{"service_id":"replacement"}`, string(raw))
	pgscratch.MustExec(t, s.DB, expire)
	sweep := func(limit, want int) {
		t.Helper()
		n, err := s.Sweep(ctx, time.Now().Add(40*24*time.Hour), limit)
		require.NoError(t, err)
		require.Equal(t, want, n)
	}
	sweep(0, 0)
	sweep(1, 1)
	blocker := s.DB.MustBegin()
	defer blocker.Rollback()
	blocker.MustExec(`SELECT request_id FROM hosting_operation_receipts WHERE tenant_id='one' FOR UPDATE`)
	sweep(10, 0)
	require.NoError(t, blocker.Rollback())
	sweep(10, 1)
	raw, hit, err = s.Peek(ctx, other, app)
	require.NoError(t, err)
	require.True(t, hit)
	require.JSONEq(t, `{"service_id":"db-two"}`, string(raw))
}
