package encryption

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
)

func TestCredentialBackfillPostgres(t *testing.T) {
	dsn := os.Getenv("EVS_CREDENTIAL_TEST_DSN")
	if dsn == "" {
		t.Skip("EVS_CREDENTIAL_TEST_DSN is not set")
	}

	admin, err := sqlx.Connect("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := "credential_test_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if _, err = admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = admin.Exec("DROP SCHEMA " + schema + " CASCADE") }()
	separator := "?"
	if strings.Contains(dsn, "?") {
		separator = "&"
	}
	db, err := sqlx.Connect("pgx", dsn+separator+"search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE github_apps(id bigint PRIMARY KEY,tenant_id text NOT NULL,app_id bigint NOT NULL,private_key_encrypted text NOT NULL,webhook_secret_encrypted text NOT NULL);
CREATE TABLE openai_agent_connections(id uuid PRIMARY KEY,organization_id text NOT NULL,instance_id text NOT NULL,credential_ref text NOT NULL,executor_credential_ref text);`)
	if err != nil {
		t.Fatal(err)
	}
	legacy, _ := NewService(legacyTestSecret)
	old, _ := legacy.Encrypt("old-value")

	if _, err = db.Exec(`INSERT INTO github_apps VALUES (1,'a',101,$1,$1)`, old); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO openai_agent_connections VALUES ('00000000-0000-0000-0000-000000000001','org','instance',$1,$1)`, old); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	c := testKeyring(t, "v1", map[string]string{"v1": strings.Repeat("e", 44)}, true)
	before, err := InventoryCredentials(ctx, db)
	if err != nil || before.Legacy != 4 {
		t.Fatalf("inventory: %+v %v", before, err)
	}
	if changed, err := BackfillCredentials(ctx, db, c, 1); err != nil || changed != 4 {
		t.Fatalf("backfill: %d %v", changed, err)
	}
	if changed, err := BackfillCredentials(ctx, db, c, 1); err != nil || changed != 0 {
		t.Fatalf("idempotent retry: %d %v", changed, err)
	}
	after, err := InventoryCredentials(ctx, db)
	if err != nil || after.Legacy != 0 || after.Enveloped != 4 {
		t.Fatalf("after: %+v %v", after, err)
	}
	var value string
	if err = db.Get(&value, `SELECT credential_ref FROM openai_agent_connections`); err != nil {
		t.Fatal(err)
	}
	if plain, err := c.DecryptFor(Reference("org", "instance"), Reference("openai_agent_connections", "00000000-0000-0000-0000-000000000001", "credential_ref"), value); err != nil || plain != "old-value" {
		t.Fatalf("agent scope: %q %v", plain, err)
	}
	// An update holding the row lock wins; backfill must read its committed value.
	tx, err := db.Beginx()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	newValue, _ := legacy.Encrypt("concurrent-update")
	if _, err = tx.Exec(`UPDATE github_apps SET private_key_encrypted=$1 WHERE id=1`, newValue); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { _, err := BackfillCredentials(ctx, db, c, 1); finished <- err }()
	select {
	case err := <-finished:
		t.Fatalf("backfill did not wait for writer: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("backfill stalled")
	}
	if err = db.Get(&value, `SELECT private_key_encrypted FROM github_apps WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if plain, err := c.DecryptFor("a", Reference("github_apps", "101", "private_key_encrypted"), value); err != nil || plain != "concurrent-update" {
		t.Fatalf("concurrent update lost: %q %v", plain, err)
	}
	// If a later field is unreadable, the batch rolls back earlier field writes.
	if _, err = db.Exec(`UPDATE github_apps SET private_key_encrypted=$1,webhook_secret_encrypted='corrupt' WHERE id=1`, old); err != nil {
		t.Fatal(err)
	}
	if _, err = BackfillCredentials(ctx, db, c, 1); err == nil {
		t.Fatal("corrupt row accepted")
	}
	if err = db.Get(&value, `SELECT private_key_encrypted FROM github_apps WHERE id=1`); err != nil || value != old {
		t.Fatal("partial batch committed")
	}
}
