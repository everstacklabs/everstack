package interop

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

func TestMCPWriteToolsInitialSetting(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		store := &Store{db: sqlx.NewDb(db, "sqlmock")}
		// Assert both the tenant predicate and the durable default computation;
		// conflict handling must preserve an explicit tenant choice.
		mock.ExpectQuery(`INSERT INTO mcp_tool_settings .*api_keys WHERE COALESCE\(NULLIF\(instance_id,''\), org_id\)=\$1.*created_at < .*deployed_at.*agent_connected.*backfilled.*api_key_activity_daily WHERE tenant_id=\$1 AND surface='mcp'.*deployed_at AT TIME ZONE 'UTC'.*ON CONFLICT .*enabled=mcp_tool_settings.enabled`).WithArgs("tenant-A").WillReturnRows(sqlmock.NewRows([]string{"enabled"}).AddRow(enabled))
		got, err := store.MCPWriteToolsEnabled(context.Background(), "tenant-A")
		if err != nil || got != enabled {
			t.Fatalf("enabled=%v err=%v", got, err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
		db.Close()
	}
}
func TestMCPWriteToolsLookupFailsClosed(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := &Store{db: sqlx.NewDb(db, "sqlmock")}
	mock.ExpectQuery(`INSERT INTO mcp_tool_settings`).WithArgs("tenant-A").WillReturnError(errors.New("offline"))
	if enabled, err := store.MCPWriteToolsEnabled(context.Background(), "tenant-A"); enabled || err == nil {
		t.Fatalf("lookup failed open: %v %v", enabled, err)
	}
	if _, err := store.MCPWriteToolsEnabled(context.Background(), ""); !errors.Is(err, ErrNoTenant) {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestMCPWriteToolsMissingRolloutFailsClosed(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := &Store{db: sqlx.NewDb(db, "sqlmock")}
	mock.ExpectQuery(`INSERT INTO mcp_tool_settings`).WithArgs("tenant-A").WillReturnRows(sqlmock.NewRows([]string{"enabled"}))
	if enabled, err := store.MCPWriteToolsEnabled(context.Background(), "tenant-A"); enabled || err == nil {
		t.Fatalf("missing rollout failed open: %v %v", enabled, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestMCPWriteSnapshotIncludesAllKeyTenants(t *testing.T) {
	raw, err := os.ReadFile("../database/migrations/sql/postgres/mcp_onboarding_writes_20261207120000/up.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := string(raw)
	for _, want := range []string{"COALESCE(NULLIF(instance_id,''), org_id) AS tenant_id FROM api_keys", "UNION SELECT DISTINCT tenant_id FROM api_key_activity_daily WHERE surface = 'mcp'", "UNION SELECT tenant_id FROM onboarding_milestones", "ON CONFLICT DO NOTHING"} {
		if !strings.Contains(sql, want) {
			t.Fatalf("snapshot missing %q", want)
		}
	}
	if strings.Contains(sql, "revoked =") || strings.Contains(sql, "revoked=") {
		t.Fatal("snapshot must include revoked keys")
	}
}

func TestPostgresMCPWriteDefaultsAndSnapshot(t *testing.T) {
	store := testRunStore(t)
	db := store.db
	for _, statement := range []string{
		`CREATE TABLE api_keys (instance_id text, org_id text, created_at timestamptz NOT NULL, revoked boolean)`,
		`CREATE TABLE api_key_activity_daily (tenant_id text, surface text, day date)`,
		`CREATE TABLE onboarding_milestones (tenant_id text, milestone text, detail jsonb)`,
		`CREATE TABLE agent_definitions (tenant_id uuid, created_at timestamptz NOT NULL)`,
		`CREATE TABLE sandbox_instances (tenant_id varchar(255), created_at timestamptz NOT NULL)`,
		`INSERT INTO agent_definitions VALUES ('11111111-1111-1111-1111-111111111111','2026-12-06')`,
		`INSERT INTO sandbox_instances VALUES ('console-sandbox','2026-12-06')`,
		`INSERT INTO api_keys VALUES ('old-instance','unused-org','2026-12-06',false), ('','old-org','2026-12-06',false), ('old-revoked',null,'2026-12-06',true)`,
		`INSERT INTO api_key_activity_daily VALUES ('history','mcp','2026-12-06')`,
		`INSERT INTO onboarding_milestones VALUES ('backfilled','agent_connected','{"backfilled":true}')`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile("../database/migrations/sql/postgres/mcp_onboarding_writes_20261207120000/up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(string(raw)); err != nil {
		t.Fatal(err)
	}
	for _, tenant := range []string{"old-instance", "old-org", "old-revoked", "history", "backfilled", "11111111-1111-1111-1111-111111111111", "console-sandbox"} {
		var enabled bool
		if err := db.Get(&enabled, `SELECT enabled FROM mcp_tool_settings WHERE tenant_id=$1 AND tool_name='mcp_write_tools_enabled'`, tenant); err != nil || enabled {
			t.Fatalf("snapshot %s: %v %v", tenant, enabled, err)
		}
	}
	// Exercise the lazy path independently of the snapshot, in a non-UTC session.
	for _, statement := range []string{
		`DELETE FROM mcp_tool_settings`,
		`UPDATE mcp_write_tools_rollout SET deployed_at='2026-12-07 00:30:00+00'`,
		`SET TIME ZONE 'America/Los_Angeles'`,
		`INSERT INTO api_keys VALUES ('new-instance',null,'2026-12-07 00:30:00+00',false)`,
		`INSERT INTO api_key_activity_daily VALUES ('utc-history','mcp','2026-12-06'), ('same-day','mcp','2026-12-07')`,
		`INSERT INTO agent_definitions VALUES ('22222222-2222-2222-2222-222222222222','2026-12-07 01:00:00+00')`,
		`INSERT INTO sandbox_instances VALUES ('new-sandbox','2026-12-07 01:00:00+00')`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	// Keep all operations on the same session for the time zone check.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`SET TIME ZONE 'America/Los_Angeles'`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tenant  string
		enabled bool
	}{
		{"old-instance", false}, {"old-org", false}, {"old-revoked", false}, {"history", false}, {"backfilled", false}, {"utc-history", false}, {"new-instance", true}, {"same-day", true}, {"unused-org", true},
		{"11111111-1111-1111-1111-111111111111", false}, {"console-sandbox", false},
		{"22222222-2222-2222-2222-222222222222", true}, {"new-sandbox", true},
	} {
		if got, err := store.readWriteToolsEnabled(context.Background(), tc.tenant, nil); err != nil || got != tc.enabled {
			t.Fatalf("dashboard default %s: %v %v", tc.tenant, got, err)
		}
		if settings, err := store.ToolSettings(context.Background(), tc.tenant); err != nil || len(settings) != 0 {
			t.Fatalf("dashboard persisted an override for %s: %v %v", tc.tenant, settings, err)
		}
		if got, err := store.MCPWriteToolsEnabled(context.Background(), tc.tenant); err != nil || got != tc.enabled {
			t.Fatalf("lazy %s: %v %v", tc.tenant, got, err)
		}
	}
	if _, err := db.Exec(`UPDATE mcp_tool_settings SET enabled=true WHERE tenant_id='old-instance'`); err != nil {
		t.Fatal(err)
	}
	if got, err := store.MCPWriteToolsEnabled(context.Background(), "old-instance"); err != nil || !got {
		t.Fatal("explicit opt-in lost")
	}
	if _, err := db.Exec(`DELETE FROM mcp_write_tools_rollout`); err != nil {
		t.Fatal(err)
	}
	if got, err := store.MCPWriteToolsEnabled(context.Background(), "no-rollout"); err == nil || got {
		t.Fatal("missing rollout failed open")
	}
}
