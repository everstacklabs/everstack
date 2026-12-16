package projects

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/database/migrations"
	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
)

func TestProjectsDownMigration(t *testing.T) {
	db := migratedpg.New(t, "hosting_down")
	down, err := os.ReadFile("internal/database/migrations/sql/postgres/hosting_projects_20261216010000/down.sql")
	require.NoError(t, err)
	pgscratch.MustExec(t, db, `INSERT INTO hosting_projects(id,tenant_id,slug,name,created_by)
 VALUES('p','one','shop','Shop','user')`)
	_, err = db.Exec(string(down))
	require.ErrorContains(t, err, "refusing to drop nonempty")
	var count int
	require.NoError(t, db.Get(&count, "SELECT count(*) FROM hosting_projects WHERE tenant_id='one'"))
	require.Equal(t, 1, count)
	pgscratch.MustExec(t, db, "DELETE FROM hosting_projects WHERE tenant_id='one'", string(down))
	require.NoError(t, db.Get(&count, `SELECT count(*) FROM unnest(ARRAY['hosting_projects','hosting_environments',
 'hosting_components','hosting_placements']) t WHERE to_regclass(t) IS NOT NULL`))
	require.Zero(t, count)
}

// Keep the lock holder on one connection and the runner on the other.
// An UPDATE takes a row lock and conflicts with creation of the placement FK.
func TestHostingMigrationLockRetry(t *testing.T) {
	db := migratedpg.New(t, "hosting_retry")
	db.SetMaxOpenConns(2)
	db.SetMaxIdleConns(1)
	down, err := os.ReadFile("internal/database/migrations/sql/postgres/hosting_projects_20261216010000/down.sql")
	require.NoError(t, err)
	pgscratch.MustExec(t, db, string(down),
		"DELETE FROM everstack.schema_migrations WHERE dialect='postgres' AND version=20261216010000",
		`INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,lifecycle_state)
 VALUES('web','web','one','firecracker','image','running')`)
	lock, err := db.Beginx()
	require.NoError(t, err)
	defer lock.Rollback()
	_, err = lock.Exec("UPDATE sandbox_instances SET image='updated' WHERE id='web'")
	require.NoError(t, err)

	pgscratch.MustExec(t, db, "SET lock_timeout='23s'")
	var pid int
	require.NoError(t, db.Get(&pid, "SELECT pg_backend_pid()"))
	check := func(tables, records int) {
		t.Helper()
		var actualPID, n int
		var setting string
		require.NoError(t, db.QueryRow("SELECT pg_backend_pid(),current_setting('lock_timeout')").Scan(&actualPID, &setting))
		require.Equal(t, pid, actualPID)
		require.Equal(t, "23s", setting)
		require.NoError(t, db.Get(&n, `SELECT count(*) FROM unnest(ARRAY['hosting_projects','hosting_environments',
 'hosting_components','hosting_placements']) t WHERE to_regclass(t) IS NOT NULL`))
		require.Equal(t, tables, n)
		require.NoError(t, db.Get(&n, "SELECT count(*) WHERE to_regclass('hosting_pending_machines') IS NOT NULL"))
		require.Equal(t, records, n)
		require.NoError(t, db.Get(&n, "SELECT count(*) FROM everstack.schema_migrations WHERE dialect='postgres' AND version=20261216010000"))
		require.Equal(t, records, n)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	err = migrations.MigrateUp(ctx, db, "postgres")
	var pg *pgconn.PgError
	require.ErrorAs(t, err, &pg)
	require.Equal(t, "55P03", pg.Code)
	require.Contains(t, pg.Message, "lock timeout")
	check(0, 0)
	require.NoError(t, lock.Rollback())
	require.NoError(t, migrations.MigrateUp(ctx, db, "postgres"))
	check(4, 1)
}
