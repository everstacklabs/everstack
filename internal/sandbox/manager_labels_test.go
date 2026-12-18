package sandbox

import (
	"context"
	"database/sql/driver"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
	"golang.org/x/sync/semaphore"
)

func TestSyncCreatePersistsLabels(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	backend := &agentNameCaptureBackend{}
	m := &SandboxManager{
		backend:      backend,
		globalConfig: GlobalSandboxConfig{DefaultImage: DefaultDevImage, MaxSandboxes: 10},
		instances:    map[string]*Instance{}, instancesBySandbox: map[string]*Instance{},
		createSem: semaphore.NewWeighted(1), db: sqlx.NewDb(db, "sqlmock"),
	}
	// Unlimited concurrency skips the unrelated database slot lookup.
	m.SetTenantTierResolver(func(string) string { return "enterprise" })
	args := make([]driver.Value, 27)
	for i := range args {
		args[i] = sqlmock.AnyArg()
	}
	args[25] = []byte(`{"everstack.created_by":"mcp"}`)
	// Both the pending reservation and final running row must persist the label.
	for i := 0; i < 2; i++ {
		if i == 1 {
			mock.ExpectQuery("SELECT config FROM runtime_config").WillReturnRows(sqlmock.NewRows([]string{"config"}))
		}
		mock.ExpectExec(`INSERT INTO sandbox_instances .*billing_started_at, labels, billing_terms\).*COALESCE\(\$26::jsonb, '\{\}'::jsonb\).*labels\s*= COALESCE\(\$26::jsonb, sandbox_instances.labels\)`).WithArgs(args...).WillReturnResult(sqlmock.NewResult(0, 1))
	}
	cfg := DefaultSandboxConfig()
	cfg.Name = "labeled-sandbox"
	cfg.Labels = map[string]string{"everstack.created_by": "mcp"}
	inst, err := m.GetOrCreate(context.Background(), "manual_12345678-1234-1234-1234-123456789abc", "tenant-a", cfg)
	if err != nil {
		t.Fatal(err)
	}
	if inst.Labels["everstack.created_by"] != "mcp" {
		t.Fatal("sync create dropped labels")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
