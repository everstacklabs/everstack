package trigger

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/everstacklabs/everstack/internal/database/migrations"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
)

func migratedTriggerDB(t *testing.T) *sqlx.DB {
	t.Helper()
	dsn := os.Getenv("EVS_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("EVS_TEST_PG_DSN not set")
	}
	db, err := sqlx.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	// Migrations load from paths relative to the repository root.
	t.Chdir("../../..")
	if err := migrations.Ensure(context.Background(), db, "postgres"); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func insertCronTrigger(t *testing.T, db *sqlx.DB, tenantID, name, circuitSQL string) string {
	t.Helper()
	var id string
	err := db.GetContext(context.Background(), &id, `
		INSERT INTO agent_triggers (tenant_id, agent_id, name, trigger_type, enabled, cron_expression, circuit_state, circuit_opened_at)
		VALUES ($1, gen_random_uuid(), $2, 'cron', TRUE, '* * * * *', `+circuitSQL+`)
		RETURNING id::text`, tenantID, name)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// An open circuit past its reset period must be scheduled again so the
// executor can probe it; one still inside the period must not.
func TestPostgresStoreListEnabledCronTriggersIncludesExpiredOpenCircuits(t *testing.T) {
	db := migratedTriggerDB(t)
	tenant := "6f9d0d8e-3a51-4d0e-9a0e-1d3f2b7c9a11"
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM agent_triggers WHERE tenant_id = $1`, tenant)
	})
	closed := insertCronTrigger(t, db, tenant, "closed", `'closed', NULL`)
	expired := insertCronTrigger(t, db, tenant, "expired", `'open', NOW() - INTERVAL '10 minutes'`)
	fresh := insertCronTrigger(t, db, tenant, "fresh", `'open', NOW() - INTERVAL '1 minute'`)

	store := NewPostgresStore(db)
	got, err := store.ListEnabledCronTriggers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, tr := range got {
		seen[tr.ID] = true
	}
	if !seen[closed] || !seen[expired] {
		t.Fatalf("closed=%v expired=%v, want both listed", seen[closed], seen[expired])
	}
	if seen[fresh] {
		t.Fatal("open circuit inside its reset period was listed")
	}
}

// A cron fire stores no payload and a successful run no error; listing a
// trigger's history must still work.
func TestPostgresStoreListExecutionsHandlesNullColumns(t *testing.T) {
	db := migratedTriggerDB(t)
	tenant := "6f9d0d8e-3a51-4d0e-9a0e-1d3f2b7c9a12"
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM agent_triggers WHERE tenant_id = $1`, tenant)
	})
	trig := insertCronTrigger(t, db, tenant, "history", `'closed', NULL`)
	if _, err := db.Exec(`INSERT INTO agent_trigger_executions (tenant_id, trigger_id, status) VALUES ($1, $2, 'running')`, tenant, trig); err != nil {
		t.Fatal(err)
	}
	execs, total, err := NewPostgresStore(db).ListExecutions(context.Background(), trig, tenant, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(execs) != 1 || execs[0].Status != "running" {
		t.Fatalf("total=%d execs=%+v", total, execs)
	}
}

// Only one caller may move an expired open circuit to half-open, so a burst
// of events produces one probe.
func TestPostgresStoreHalfOpenCircuitHasOneWinner(t *testing.T) {
	db := migratedTriggerDB(t)
	tenant := "6f9d0d8e-3a51-4d0e-9a0e-1d3f2b7c9a13"
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM agent_triggers WHERE tenant_id = $1`, tenant)
	})
	id := insertCronTrigger(t, db, tenant, "burst", `'open', NOW() - INTERVAL '10 minutes'`)
	store := NewPostgresStore(db)
	if err := store.HalfOpenCircuit(context.Background(), id); err != nil {
		t.Fatalf("first transition: %v", err)
	}
	if err := store.HalfOpenCircuit(context.Background(), id); !errors.Is(err, ErrCircuitNotOpen) {
		t.Fatalf("second transition err = %v, want ErrCircuitNotOpen", err)
	}
	fresh := insertCronTrigger(t, db, tenant, "fresh", `'open', NOW() - INTERVAL '1 minute'`)
	if err := store.HalfOpenCircuit(context.Background(), fresh); !errors.Is(err, ErrCircuitNotOpen) {
		t.Fatalf("circuit inside its reset period moved to half-open: %v", err)
	}
}
