package database_test

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/agents/deployment"
	"github.com/everstacklabs/everstack/internal/database"
	apikey "github.com/everstacklabs/everstack/internal/lib/apikey"
	apikeyq "github.com/everstacklabs/everstack/internal/query/handlers/api_key"
	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
)

func hashRotationDB(t *testing.T) *sqlx.DB {
	t.Helper()
	dsn := os.Getenv("EVS_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("EVS_TEST_PG_DSN is not set")
	}
	admin, err := sqlx.Connect("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "hash_rotation_" + strings.ReplaceAll(uuid.NewString(), "-", "")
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
	_, err = db.Exec(`CREATE TABLE api_keys (id uuid PRIMARY KEY,name text DEFAULT '',hash text UNIQUE NOT NULL,type text DEFAULT '',sensitive_id text DEFAULT '',user_id text,org_id text,instance_id text,last_used_at timestamptz,created_at timestamptz,updated_at timestamptz,revoked boolean,revoked_at timestamptz,surfaces text[],rate_limit_rpm integer);
        CREATE TABLE agent_deployment_keys (id uuid PRIMARY KEY DEFAULT gen_random_uuid(),tenant_id text,deployment_id text,key_hash text UNIQUE,key_prefix text DEFAULT '',name text DEFAULT '',expires_at timestamptz,is_active boolean DEFAULT true,last_used_at timestamptz,created_at timestamptz DEFAULT now());`)
	if err != nil {
		t.Fatal(err)
	}
	migration, err := os.ReadFile("migrations/sql/postgres/api_key_hash_versions_20261129143000/up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(migration)); err != nil {
		t.Fatal(err)
	}
	policyMigration, err := os.ReadFile("migrations/sql/postgres/api_key_policy_revision_20261130153000/up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(string(policyMigration)); err != nil {
		t.Fatal(err)
	}
	expiryMigration, err := os.ReadFile("migrations/sql/postgres/api_key_expiry_20261202120000/up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(string(expiryMigration)); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestAPIKeyHashUpgradeSurvivesReplayAndMixedReaders(t *testing.T) {
	db := hashRotationDB(t)
	ctx := context.Background()
	bus := database.NewInMemoryEventBus()
	pm := database.NewProjectionManager(db, bus)
	if err := pm.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	project := func(ctx context.Context, event database.Event) error {
		event.Type = "api.key.created"
		event.Stream = "api-keys"
		return bus.Publish(ctx, event)
	}
	handler := apikeyq.NewApiKeyByHashQueryHandler(db)
	oldHash, _ := apikey.HashWithSecret("ordinary-test-key", "legacy-test-secret")
	newHash, _ := apikey.HashWithSecret("ordinary-test-key", strings.Repeat("n", 40))
	old := apikey.HashCandidate{Hash: oldHash, Version: 0}
	next := apikey.HashCandidate{Hash: newHash, Version: 1}
	create := func(hash string, surfaces []string, version int64) (string, database.Event) {
		t.Helper()
		id := uuid.NewString()
		data, err := json.Marshal(map[string]interface{}{"id": id, "name": "test", "hash": apikey.StoredHash(hash, surfaces), "hash_version": version, "type": "api", "sensitive_id": "masked", "user_id": "creator", "org_id": "org", "instance_id": "instance", "surfaces": surfaces, "created_at": time.Now().Format(time.RFC3339), "updated_at": time.Now().Format(time.RFC3339)})
		if err != nil {
			t.Fatal(err)
		}
		event := database.Event{Payload: data}
		if err := project(ctx, event); err != nil {
			t.Fatal(err)
		}
		return id, event
	}
	lookup := func(candidates []apikey.HashCandidate, surface apikey.Surface) (interface{}, error) {
		q := apikeyq.NewGetApiKeyByHashQuery(candidates[0].Hash, "", "")
		q.SetCandidates(candidates)
		q.Surface = surface
		return handler.Handle(ctx, q)
	}
	assertStored := func(id, hash string, version int64) {
		t.Helper()
		var got string
		var v int64
		if err := db.QueryRow(`SELECT hash,hash_version FROM api_keys WHERE id=$1`, id).Scan(&got, &v); err != nil || got != hash || v != version {
			t.Fatal("unexpected stored hash/version", err)
		}
	}
	id, event := create(oldHash, nil, 0)
	if value, err := lookup([]apikey.HashCandidate{old, next}, ""); err != nil || value == nil {
		t.Fatal("preloaded reader rejected legacy key", err)
	}
	assertStored(id, oldHash, 0)
	if value, err := lookup([]apikey.HashCandidate{next, old}, ""); err != nil || value == nil {
		t.Fatal("upgrade failed", err)
	}
	assertStored(id, newHash, 1)
	// Both active versions accept the same key without downgrading it.
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			c := []apikey.HashCandidate{old, next}
			if i%2 == 0 {
				c = []apikey.HashCandidate{next, old}
			}
			if value, err := lookup(c, ""); err != nil || value == nil {
				t.Error("mixed reader rejected upgraded key", err)
			}
		}(i)
	}
	wg.Wait()
	assertStored(id, newHash, 1)
	if err := project(ctx, event); err != nil {
		t.Fatal(err)
	}
	assertStored(id, newHash, 1)
	// A projection rebuild must retain and consult the authoritative ledger.
	if _, err := db.Exec(`DELETE FROM api_keys WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if err := project(ctx, event); err != nil {
		t.Fatal(err)
	}
	assertStored(id, newHash, 1)
	if value, err := lookup([]apikey.HashCandidate{next}, ""); err != nil || value == nil {
		t.Fatal("upgraded key failed after retirement", err)
	}
	if _, err := db.Exec(`UPDATE api_keys SET revoked=true WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if err := project(ctx, event); err != nil {
		t.Fatal(err)
	}
	if value, err := lookup([]apikey.HashCandidate{next, old}, ""); err != nil || value != nil {
		t.Fatal("replay resurrected revoked key", err)
	}
	// A bot hash keeps its namespace and restrictions across an upgrade.
	botID, _ := create(oldHash, []string{"mcp"}, 0)
	if value, err := lookup([]apikey.HashCandidate{next, old}, apikey.SurfaceInference); err != nil || value != nil {
		t.Fatal("bot exceeded its surface", err)
	}
	assertStored(botID, apikey.StoredHashPrefix+oldHash, 0)
	if value, err := lookup([]apikey.HashCandidate{next, old}, apikey.SurfaceMCP); err != nil || value == nil {
		t.Fatal("bot upgrade failed", err)
	}
	assertStored(botID, apikey.StoredHashPrefix+newHash, 1)
	if _, err := db.Exec(`DELETE FROM api_keys WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE api_keys SET hash=$2 WHERE id=$1`, botID, newHash); err != nil {
		t.Fatal(err)
	}
	if value, err := lookup([]apikey.HashCandidate{next}, apikey.SurfaceMCP); err != nil || value != nil {
		t.Fatal("malformed bot namespace accepted", err)
	}
	if _, err := db.Exec(`DELETE FROM api_keys WHERE id=$1`, botID); err != nil {
		t.Fatal(err)
	}
	_, _ = create(oldHash, nil, 0)
	if value, err := lookup([]apikey.HashCandidate{next}, ""); err != nil || value != nil {
		t.Fatal("retired legacy key accepted", err)
	}
}

func TestAPIKeyUpgradeRechecksRevocationAndRollsBackOnLedgerFailure(t *testing.T) {
	db := hashRotationDB(t)
	ctx := context.Background()
	id := uuid.NewString()
	if _, err := db.Exec(`INSERT INTO api_keys(id,hash,created_at,updated_at,revoked) VALUES ($1,'old',now(),now(),false)`, id); err != nil {
		t.Fatal(err)
	}
	q := apikeyq.NewGetApiKeyByHashQuery("new", "", "")
	q.SetCandidates([]apikey.HashCandidate{{Hash: "new", Version: 1}, {Hash: "old", Version: 0}})
	h := apikeyq.NewApiKeyByHashQueryHandler(db)
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`SELECT id FROM api_keys WHERE id=$1 FOR UPDATE`, id); err != nil {
		t.Fatal(err)
	}
	type result struct {
		value interface{}
		err   error
	}
	done := make(chan result, 1)
	go func() { value, err := h.Handle(ctx, q); done <- result{value, err} }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var waiting bool
		if err := db.Get(&waiting, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE wait_event_type='Lock' AND query LIKE 'SELECT id, name, hash, hash_version%FOR UPDATE')`); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("upgrade did not acquire row lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := tx.Exec(`UPDATE api_keys SET revoked=true WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	got := <-done
	if got.err != nil || got.value != nil {
		t.Fatal("upgrade ignored concurrent revocation", got.err)
	}
	if _, err := db.Exec(`UPDATE api_keys SET revoked=false WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`ALTER TABLE api_key_hash_upgrades ADD CONSTRAINT injected_failure CHECK (false)`); err != nil {
		t.Fatal(err)
	}
	if value, err := h.Handle(ctx, q); err == nil || value != nil {
		t.Fatal("failed upgrade authenticated")
	}
	var hash string
	if err := db.Get(&hash, `SELECT hash FROM api_keys WHERE id=$1`, id); err != nil || hash != "old" {
		t.Fatal("failed ledger write changed active hash", err)
	}
}

func TestDeploymentKeyHashRotationPreservesScopeExpiryAndRevocation(t *testing.T) {
	db := hashRotationDB(t)
	ctx := context.Background()
	store := deployment.NewPostgresStore(db)
	id := uuid.NewString()
	if _, err := db.Exec(`INSERT INTO agent_deployment_keys(id,tenant_id,deployment_id,key_hash) VALUES ($1,'tenant','deployment','old')`, id); err != nil {
		t.Fatal(err)
	}
	// The pre-rotation binary uses this exact strict SELECT * model. Applying
	// the migration must leave its authentication and listing reads usable.
	var legacy struct {
		ID           string     `db:"id"`
		TenantID     string     `db:"tenant_id"`
		DeploymentID string     `db:"deployment_id"`
		KeyHash      string     `db:"key_hash"`
		KeyPrefix    string     `db:"key_prefix"`
		Name         string     `db:"name"`
		ExpiresAt    *time.Time `db:"expires_at"`
		IsActive     bool       `db:"is_active"`
		LastUsedAt   *time.Time `db:"last_used_at"`
		CreatedAt    time.Time  `db:"created_at"`
	}
	if err := db.Get(&legacy, `SELECT * FROM agent_deployment_keys WHERE key_hash='old' AND is_active=TRUE`); err != nil || legacy.ID != id {
		t.Fatal("migration broke the old deployment-key reader", err)
	}
	next := apikey.HashCandidate{Hash: "new", Version: 1}
	old := apikey.HashCandidate{Hash: "old", Version: 0}
	// Force several first-use requests to wait on the same key. Each must
	// read the companion version after taking the lock, in a fresh snapshot.
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`SELECT id FROM agent_deployment_keys WHERE id=$1 FOR UPDATE`, id); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 6)
	for range 6 {
		go func() { _, err := store.GetKeyByHash(ctx, "new", next, old); done <- err }()
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var waiting int
		if err := db.Get(&waiting, `SELECT count(*) FROM pg_stat_activity WHERE wait_event_type='Lock' AND query LIKE 'SELECT id FROM agent_deployment_keys%FOR UPDATE'`); err != nil {
			t.Fatal(err)
		}
		if waiting == 6 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("concurrent deployment upgrades did not wait for the key lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for range 6 {
		if err := <-done; err != nil {
			t.Fatal("concurrent deployment upgrade rejected a valid key", err)
		}
	}
	key, err := store.GetKeyByHash(ctx, "new", next, old)
	if err != nil || key.ID != id || key.TenantID != "tenant" || key.DeploymentID != "deployment" {
		t.Fatal("deployment upgrade changed authority", err)
	}
	if key, err = store.GetKeyByHash(ctx, "old", old, next); err != nil || key.HashVersion != 1 {
		t.Fatal("preloaded deployment reader downgraded key", err)
	}
	if _, err := db.Exec(`UPDATE agent_deployment_keys SET expires_at=now()-interval '1 second' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetKeyByHash(ctx, "new", next, old); err == nil {
		t.Fatal("expired deployment key accepted")
	}
	if _, err := db.Exec(`UPDATE agent_deployment_keys SET expires_at=null,is_active=false WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetKeyByHash(ctx, "new", next, old); err == nil {
		t.Fatal("revoked deployment key accepted")
	}
}
