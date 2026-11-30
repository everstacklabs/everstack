package issues

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// platformSchema creates a throwaway schema shaped like the platform
// tables the resolver reads (users, organization_members and, with
// managed, tenant_config).
func platformSchema(t *testing.T, managed bool) (*sqlx.DB, string) {
	t.Helper()
	dsn := os.Getenv("EVS_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set EVS_TEST_POSTGRES_DSN for PostgreSQL integration tests")
	}
	db, err := sqlx.Connect("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "platform_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	ddl := `CREATE SCHEMA ` + schema + `;
		CREATE TABLE ` + schema + `.users (id uuid PRIMARY KEY, email text NOT NULL DEFAULT '', name text);
		CREATE TABLE ` + schema + `.organization_members (id uuid PRIMARY KEY, organization_id uuid NOT NULL, user_id uuid NOT NULL, role text NOT NULL DEFAULT 'member');`
	if managed {
		ddl += `CREATE TABLE ` + schema + `.tenant_config (instance_id uuid PRIMARY KEY, organization_id uuid NOT NULL, status text NOT NULL DEFAULT 'active');`
	}
	if _, err := db.Exec(ddl); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(`DROP SCHEMA ` + schema + ` CASCADE`); db.Close() })
	return db, schema
}

func TestDisplayResolver_Postgres(t *testing.T) {
	ctx := context.Background()
	db, schema := platformSchema(t, true)
	orgA, orgB, orgC, instance := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	alice, bob, nameOnly, carol, tricky := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, u := range [][3]string{
		{alice, "alice@example.com", "Alice"},
		{bob, "bob@example.com", "Bob"},
		{nameOnly, "", "No Email"},
		{carol, "carol@example.com", ""},
		{tricky, "ma​llory@example.com‮", ""},
	} {
		mustExec(`INSERT INTO `+schema+`.users (id, email, name) VALUES ($1, $2, NULLIF($3, ''))`, u[0], u[1], u[2])
	}
	member := func(org, user string) {
		mustExec(`INSERT INTO `+schema+`.organization_members (id, organization_id, user_id) VALUES ($1, $2, $3)`, uuid.NewString(), org, user)
	}
	member(orgA, alice)
	member(orgA, nameOnly)
	member(orgA, tricky)
	member(orgB, bob)
	member(orgC, carol)
	mustExec(`INSERT INTO `+schema+`.tenant_config (instance_id, organization_id) VALUES ($1, $2)`, instance, orgC)

	r := newPGDisplayResolver(db, schema)
	clock := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return clock }

	// Self-hosted: the tenant is the organization. Bob is in another
	// organization: his id resolves to nothing here, as do ids that are not
	// users at all.
	got, err := r.Displays(ctx, orgA, []string{alice, bob, nameOnly, tricky, "system", "u-not-a-uuid", "", alice})
	if err != nil {
		t.Fatal(err)
	}
	if got[alice] != "alice@example.com" || got[nameOnly] != "No Email" || got[tricky] != "mallory@example.com" {
		t.Fatalf("org A displays %v", got)
	}
	if _, ok := got[bob]; ok || len(got) != 3 {
		t.Fatalf("cross-org user resolved: %v", got)
	}
	if got, _ := r.Displays(ctx, orgB, []string{alice, bob}); len(got) != 1 || got[bob] != "bob@example.com" {
		t.Fatalf("org B displays %v", got)
	}

	// Managed: the tenant is an instance, and its members are the owning
	// organization's.
	if got, _ := r.Displays(ctx, instance, []string{carol, alice}); len(got) != 1 || got[carol] != "carol@example.com" {
		t.Fatalf("instance displays %v", got)
	}

	// Cached for a few minutes, then current: a changed email shows after
	// the TTL, and a removed member stops resolving.
	mustExec(`UPDATE `+schema+`.users SET email = 'alice@new.example.com' WHERE id = $1`, alice)
	mustExec(`DELETE FROM `+schema+`.organization_members WHERE user_id = $1`, nameOnly)
	if got, _ := r.Displays(ctx, orgA, []string{alice, nameOnly}); got[alice] != "alice@example.com" || got[nameOnly] != "No Email" {
		t.Fatalf("cached %v", got)
	}
	clock = clock.Add(displayTTL + time.Second)
	if got, _ := r.Displays(ctx, orgA, []string{alice, nameOnly}); got[alice] != "alice@new.example.com" || got[nameOnly] != "" {
		t.Fatalf("after TTL %v", got)
	}

	// An empty tenant resolves nothing.
	if got, _ := r.Displays(ctx, "", []string{alice}); len(got) != 0 {
		t.Fatalf("no tenant %v", got)
	}
}

// Self-hosted databases have no tenant_config: the resolver still works.
func TestDisplayResolver_NoTenantConfig_Postgres(t *testing.T) {
	ctx := context.Background()
	db, schema := platformSchema(t, false)
	org, user := uuid.NewString(), uuid.NewString()
	if _, err := db.Exec(`INSERT INTO `+schema+`.users (id, email) VALUES ($1, 'solo@example.com')`, user); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO `+schema+`.organization_members (id, organization_id, user_id) VALUES (gen_random_uuid(), $1, $2)`, org, user); err != nil {
		t.Fatal(err)
	}
	got, err := newPGDisplayResolver(db, schema).Displays(ctx, org, []string{user})
	if err != nil || got[user] != "solo@example.com" {
		t.Fatalf("%v %v", got, err)
	}
}
