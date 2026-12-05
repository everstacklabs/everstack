package keyidentity

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	identity "github.com/everstacklabs/everstack/internal/lib/keyidentity"
	sshstore "github.com/everstacklabs/everstack/internal/ssh"
	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
)

func identityDB(t *testing.T) (*sqlx.DB, string) {
	t.Helper()
	dsn := os.Getenv("EVS_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("EVS_TEST_PG_DSN is not set")
	}
	admin, err := sqlx.Connect("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "key_identity_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema+",public")
	u.RawQuery = q.Encode()
	db, err := sqlx.Connect("pgx", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(); admin.Exec("DROP SCHEMA " + schema + " CASCADE"); admin.Close() })
	_, err = db.Exec(`CREATE TABLE api_keys (id uuid PRIMARY KEY, hash text NOT NULL, org_id text, instance_id text);
CREATE TABLE user_ssh_keys (id bigserial PRIMARY KEY,user_id text,tenant_id text,name text,public_key text,fingerprint text,key_type text,last_used_at timestamptz,created_at timestamptz DEFAULT now());
CREATE TABLE sandbox_ssh_access (id bigserial PRIMARY KEY,sandbox_id text,user_id text,tenant_id text,granted_by text,created_at timestamptz DEFAULT now(),UNIQUE(sandbox_id,user_id));
CREATE TABLE sandbox_ssh_tokens (tenant_id text,created_by text);
CREATE TABLE agent_deployments (tenant_id uuid,deployed_by text);
CREATE TABLE openai_agent_sessions (instance_id text,created_by text);
CREATE TABLE openai_agent_tool_approvals (instance_id text,requested_by text,resolved_by text);`)
	if err != nil {
		t.Fatal(err)
	}
	_, here, _, _ := runtime.Caller(0)
	path := filepath.Join(filepath.Dir(here), "../../database/migrations/sql/postgres/api_key_identity_aliases_20261129123000/up.sql")
	sql, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return db, string(sql)
}

func TestIdentityMigrationPreservesTenantScopedAccessAcrossHashRotation(t *testing.T) {
	db, migration := identityDB(t)
	ctx := context.Background()
	tenant := uuid.NewString()
	other := uuid.NewString()
	keyID := uuid.NewString()
	otherID := uuid.NewString()
	hash := strings.Repeat("a", 43)
	old := "user_" + hash[:12]
	stable := "apikey:" + keyID
	if _, err := db.Exec(`INSERT INTO api_keys VALUES ($1,$2,'organization',$3),($4,$2,'other-organization',$5)`, keyID, hash, tenant, otherID, other); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(migration); err != nil {
		t.Fatal(err)
	}
	var organizationAlias string
	if err := db.Get(&organizationAlias, `SELECT canonical_api_key_principal('organization',$1)`, old); err != nil || organizationAlias != old {
		t.Fatal("instance key alias escaped to organization scope", err)
	}
	if _, err := db.Exec(`INSERT INTO user_ssh_keys (user_id,tenant_id,name,public_key,fingerprint,key_type) VALUES ($1,$2,'key','public','fingerprint','ssh-ed25519');
`, old, tenant); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sandbox_ssh_access(sandbox_id,user_id,tenant_id,granted_by) VALUES ('sandbox',$1,$2,$1),('sandbox',$3,$2,$3)`, old, tenant, stable); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO user_ssh_keys (user_id,tenant_id,name,public_key,fingerprint,key_type) VALUES ($1,$2,'foreign','public','foreign-fingerprint','ssh-ed25519')`, old, other); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sandbox_ssh_access(sandbox_id,user_id,tenant_id,granted_by) VALUES ('foreign-sandbox',$1,$2,$1)`, old, other); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sandbox_ssh_tokens VALUES($1,$2)`, tenant, old); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO agent_deployments VALUES($1,$2)`, tenant, old); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO openai_agent_sessions VALUES($1,$2)`, tenant, "apikey:"+hash); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO openai_agent_tool_approvals VALUES($1,$2,$2)`, tenant, "apikey:"+hash); err != nil {
		t.Fatal(err)
	}
	store := sshstore.NewKeyStore(db)
	check := func() {
		t.Helper()
		for _, principal := range []string{old, stable} {
			keys, err := store.ListKeys(ctx, principal, tenant)
			if err != nil || len(keys) != 1 {
				t.Fatal("SSH keys orphaned", err, len(keys))
			}
			allowed, err := store.CheckAccess(ctx, "sandbox", principal, tenant)
			if err != nil || !allowed {
				t.Fatal("SSH grant orphaned", err)
			}
			allowed, err = store.CheckAccess(ctx, "sandbox", principal, other)
			if err != nil || allowed {
				t.Fatal("cross-tenant grant accepted", err)
			}
		}
	}
	check()
	counts, err := InventoryPrincipals(ctx, db)
	if err != nil || counts.MappedLegacy != 11 || counts.UnmappedLegacy != 0 {
		t.Fatal("wrong inventory", counts, err)
	}
	t.Setenv(identity.WriteStableEnv, "false")
	if _, err := BackfillPrincipals(ctx, db, 1); err == nil {
		t.Fatal("reader rollout allowed identity migration")
	}
	t.Setenv(identity.WriteStableEnv, "true")
	changed, err := BackfillPrincipals(ctx, db, 1)
	// Removing one duplicate grant moves both legacy columns in one row action.
	if err != nil || changed != 10 {
		t.Fatal("backfill failed", changed, err)
	}
	check()
	var foreignOwner string
	if err := db.Get(&foreignOwner, `SELECT user_id FROM user_ssh_keys WHERE tenant_id=$1`, other); err != nil || foreignOwner != "apikey:"+otherID {
		t.Fatal("foreign SSH owner changed", foreignOwner, err)
	}
	if changed, err := BackfillPrincipals(ctx, db, 1); err != nil || changed != 0 {
		t.Fatal("backfill not idempotent", changed, err)
	}
	if _, err := db.Exec(`UPDATE api_keys SET hash=$1 WHERE id=$2`, strings.Repeat("b", 43), keyID); err != nil {
		t.Fatal(err)
	}
	check()
	// A cached client can still submit a legacy recipient ID after cutover.
	if err := store.GrantAccess(ctx, "new-sandbox", old, tenant, stable); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := db.Get(&stored, `SELECT user_id FROM sandbox_ssh_access WHERE sandbox_id='new-sandbox'`); err != nil || stored != stable {
		t.Fatal("new grant stored legacy recipient", stored, err)
	}
	if err := store.RevokeAccess(ctx, "sandbox", old, tenant); err != nil {
		t.Fatal(err)
	}
	if allowed, err := store.CheckAccess(ctx, "sandbox", stable, tenant); err != nil || allowed {
		t.Fatal("revocation missed canonical grant", err)
	}
	counts, err = InventoryPrincipals(ctx, db)
	if err != nil || counts.MappedLegacy != 0 || counts.UnmappedLegacy != 0 {
		t.Fatal("legacy principals remain", counts, err)
	}
	if err := store.RevokeAccess(ctx, "foreign-sandbox", stable, other); err == nil {
		t.Fatal("one key revoked another key's grant")
	}
	var sshID int64
	if err := db.Get(&sshID, `SELECT id FROM user_ssh_keys WHERE tenant_id=$1`, tenant); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteKey(ctx, sshID, tenant, old); err != nil {
		t.Fatal("legacy caller cannot delete its migrated SSH key", err)
	}
	if _, err := db.Exec(`INSERT INTO openai_agent_sessions VALUES ($1,$2)`, tenant, "apikey:"+strings.Repeat("z", 43)); err != nil {
		t.Fatal(err)
	}
	counts, err = InventoryPrincipals(ctx, db)
	if err != nil || counts.UnmappedLegacy != 1 {
		t.Fatal("unknown legacy principal was hidden", counts, err)
	}
}

func TestIdentityAliasesCaptureNewKeysAndRejectAmbiguousPrefixes(t *testing.T) {
	db, migration := identityDB(t)
	if _, err := db.Exec(migration); err != nil {
		t.Fatal(err)
	}
	id, tenant := uuid.NewString(), uuid.NewString()
	hash := strings.Repeat("p", 43)
	if _, err := db.Exec(`INSERT INTO api_keys VALUES($1,$2,$3,NULL)`, id, "bot:"+hash, tenant); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.Get(&got, `SELECT canonical_api_key_principal($1,$2)`, tenant, "user_"+hash[:12]); err != nil || got != "apikey:"+id {
		t.Fatal("new bot key alias missing", got, err)
	}
	if _, err := db.Exec(`INSERT INTO api_keys VALUES($1,$2,$3,NULL)`, uuid.NewString(), hash[:12]+strings.Repeat("q", 31), tenant); err == nil {
		t.Fatal("ambiguous legacy prefix accepted")
	}
	if err := db.Get(&got, `SELECT canonical_api_key_principal($1,$2)`, tenant, "user_"+hash[:12]); err != nil || got != "apikey:"+id {
		t.Fatal("collision changed existing binding", got, err)
	}
}

func TestIdentityMigrationCapturesKeyCommittedBeforeTriggerInstallation(t *testing.T) {
	db, migration := identityDB(t)
	// Execute the actual migration in one transaction, pausing immediately before
	// CREATE TRIGGER. Another connection can still commit a new key at this point.
	marker := "CREATE TRIGGER api_key_identity_insert"
	prefix, suffix, found := strings.Cut(migration, marker)
	if !found {
		t.Fatal("identity trigger missing from migration")
	}
	tx, err := db.Beginx()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(prefix); err != nil {
		t.Fatal(err)
	}
	id, tenant, hash := uuid.NewString(), uuid.NewString(), strings.Repeat("m", 43)
	if _, err := db.Exec(`INSERT INTO api_keys VALUES($1,$2,$3,NULL)`, id, hash, tenant); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(marker + suffix); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var principal string
	if err := db.Get(&principal, `SELECT canonical_api_key_principal($1,$2)`, tenant, "user_"+hash[:12]); err != nil || principal != "apikey:"+id {
		t.Fatal("key committed during migration lost its alias", err)
	}
}
