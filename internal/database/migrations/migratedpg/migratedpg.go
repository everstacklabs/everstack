// Package migratedpg gives real-Postgres tests a throwaway database with the
// gateway's actual migrations applied, so tests run against the schema that
// ships instead of hand-written CREATE TABLE statements that can drift.
//
// Like pgscratch, tests skip unless EVS_TEST_PG_DSN is set; the scratch
// database is dropped when the test ends.
package migratedpg

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/everstacklabs/everstack/internal/database/migrations"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/jmoiron/sqlx"
)

// New creates a scratch database and applies every common and postgres
// gateway migration to it. It changes the test's working directory to the
// repository root because the migration loader reads paths relative to it.
func New(t *testing.T, label string) *sqlx.DB {
	t.Helper()
	db := pgscratch.New(t, label)
	t.Chdir(repoRoot(t))
	if err := migrations.Ensure(context.Background(), db, "postgres"); err != nil {
		t.Fatalf("migratedpg: apply migrations: %v", err)
	}
	return db
}

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for dir := wd; ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		if filepath.Dir(dir) == dir {
			t.Fatalf("migratedpg: go.mod not found above %s", wd)
		}
	}
}
