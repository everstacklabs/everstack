package receipts

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/services/encryption"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestInvalidReceipt(t *testing.T) {
	s := &Store{Cipher: keyring(t, "a", "a")}
	k := Key{"tenant", uuid.NewString()}
	c := Claim{Operation: "hosting.plan.apply", Actor: "owner", Membership: "member", Input: struct{}{}}
	for _, key := range []Key{{"", k.RequestID}, {"a\x00b", k.RequestID}, {k.Tenant, "invalid"}, {k.Tenant, uuid.Nil.String()}} {
		_, err := s.input(key, c)
		require.ErrorIs(t, err, ErrInvalid)
	}
	for _, change := range []func(*Claim){
		func(q *Claim) { q.Actor = "" },
		func(q *Claim) { q.Membership = " " },
		func(q *Claim) { q.Operation = "arbitrary text" },
		func(q *Claim) { q.Environment = "prod" },
		func(q *Claim) { q.Project, q.Component = "p", "app" },
		func(q *Claim) { q.TTL = -time.Second },
		func(q *Claim) { q.TTL = maxTTL + time.Hour },
		func(q *Claim) { q.Input = nil },
		func(q *Claim) { q.Input = json.RawMessage(`{bad}`) },
		func(q *Claim) { q.Input = strings.Repeat("x", 1<<20) },
	} {
		bad := c
		change(&bad)
		_, err := s.input(k, bad)
		require.ErrorIs(t, err, ErrInvalid)
	}
	legacy, err := encryption.NewCredentialCipher("old", nil, strings.Repeat("l", 40), true)
	require.NoError(t, err)
	s.Cipher = legacy
	_, err = s.input(k, c)
	require.ErrorIs(t, err, ErrUnavailable)
}

func TestReceiptMigration(t *testing.T) {
	s, k, c := fixture(t)
	ctx := t.Context()
	// Sixteen pairs of 9-byte names and 239-byte IDs occupy exactly 4096
	// bytes in jsonb::text, including its separators.
	result := map[string]string{}
	for i := range 16 {
		result[fmt.Sprintf("item%02d_id", i)] = strings.Repeat("x", 239)
	}
	tx := s.DB.MustBegin()
	defer tx.Rollback()
	require.NoError(t, s.LockTx(ctx, tx, k))
	require.NoError(t, s.RecordTx(ctx, tx, k, c, result))
	require.NoError(t, tx.Commit())
	var size int
	require.NoError(t, s.DB.Get(&size, `SELECT octet_length(result::text) FROM hosting_operation_receipts
 WHERE tenant_id=$1 AND request_id=$2`, k.Tenant, k.RequestID))
	require.Equal(t, 4096, size)
	_, hit, err := s.Peek(ctx, k, c)
	require.NoError(t, err)
	require.True(t, hit)
	result["item00_id"] += "x"
	oversize, err := json.Marshal(result)
	require.NoError(t, err)
	for _, raw := range []string{string(oversize), `{}`, `[]`, `{"token":"secret"}`, `{"id":"bad value"}`,
		`{"id":true}`, `{"id":null}`, `{"id":["one"]}`, `{"id":{"nested":"one"}}`} {
		_, err := resultIDs([]byte(raw))
		require.ErrorIs(t, err, ErrInvalid)
		_, err = s.DB.Exec(`UPDATE hosting_operation_receipts SET result=$3 WHERE tenant_id=$1 AND request_id=$2`,
			k.Tenant, k.RequestID, raw)
		require.ErrorContains(t, err, "23514")
	}
	const root = "internal/database/migrations/sql/postgres/hosting_operation_receipts_20261217024827/"
	down, err := os.ReadFile(root + "down.sql")
	require.NoError(t, err)
	up, err := os.ReadFile(root + "up.sql")
	require.NoError(t, err)
	_, err = s.DB.Exec(string(down))
	require.ErrorContains(t, err, "refusing to drop nonempty")
	_, err = s.DB.Exec("DELETE FROM hosting_operation_receipts WHERE tenant_id=$1 AND request_id=$2", k.Tenant, k.RequestID)
	require.NoError(t, err)
	// Apply on a populated push table. Old grants keep a NULL (v1) version.
	pgscratch.MustExec(t, s.DB, string(down), `
 INSERT INTO hosting_projects(id,tenant_id,slug,name,created_by) VALUES('p','one','shop','Shop','owner');
 INSERT INTO hosting_environments(id,tenant_id,project_id,slug,name,kind) VALUES('e','one','p','prod','Prod','production');
 INSERT INTO hosting_components(id,tenant_id,project_id,kind,slug,name) VALUES('c','one','p','app','web','Web');
 INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,lifecycle_state)
 VALUES('m','m','one','firecracker','test','running');
 INSERT INTO hosting_placements(tenant_id,project_id,environment_id,component_id,kind,sandbox_id,incarnation)
 VALUES('one','p','e','c','app','m','inc');
 INSERT INTO hosting_push_rules(tenant_id,placement_id,project_id,environment_id,app_label,sandbox_id,incarnation,
 revision,enabled_by,membership_id,approved_role,confirmed_at,approved_release_id,settings_digest,variable_version,port_a,port_b)
 SELECT 'one',placement_id,'p','e','web','m','inc',1,'owner',gen_random_uuid(),'owner',now(),'release',repeat('a',64),'v',3000,3001
 FROM hosting_placements WHERE tenant_id='one'`, string(up))
	var legacy bool
	require.NoError(t, s.DB.Get(&legacy, "SELECT settings_digest_version IS NULL FROM hosting_push_rules WHERE tenant_id='one'"))
	require.True(t, legacy)
	_, err = s.DB.Exec("UPDATE hosting_push_rules SET settings_digest_version=4 WHERE tenant_id='one'")
	require.ErrorContains(t, err, "23514")
	pgscratch.MustExec(t, s.DB, "UPDATE hosting_push_rules SET settings_digest_version=2 WHERE tenant_id='one'")
	_, err = s.DB.Exec(string(down))
	require.ErrorContains(t, err, "refusing to drop populated")
	pgscratch.MustExec(t, s.DB, "UPDATE hosting_push_rules SET settings_digest_version=NULL WHERE tenant_id='one'", string(down), string(up))
}
