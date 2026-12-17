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
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

// Push rules reference the placement ID introduced by the overview.
func dropPushSchema(t *testing.T, db *sqlx.DB) {
	t.Helper()
	schema, err := os.ReadFile("internal/database/migrations/sql/postgres/hosting_push_deploys_20261216145731/down.sql")
	require.NoError(t, err)
	pgscratch.MustExec(t, db, string(schema))
}

// Placement history triggers read the placement ID introduced by the
// overview. Drop them, and the series beside them, before downgrading it.
func dropScopesSchema(t *testing.T, db *sqlx.DB) {
	t.Helper()
	for _, migration := range []string{"hosting_resource_series_20261218190100", "hosting_placement_intervals_20261218190000"} {
		down, err := os.ReadFile("internal/database/migrations/sql/postgres/" + migration + "/down.sql")
		require.NoError(t, err)
		pgscratch.MustExec(t, db, string(down))
	}
}

// Bucket placements also reference the Production environment. Drop their
// dependents first when exercising an explicit project schema downgrade.
func dropBucketSchema(t *testing.T, db *sqlx.DB) {
	t.Helper()
	for _, migration := range []string{"hosting_bucket_fences_20261218064501", "hosting_placement_buckets_20261217153700"} {
		down, err := os.ReadFile("internal/database/migrations/sql/postgres/" + migration + "/down.sql")
		require.NoError(t, err)
		pgscratch.MustExec(t, db, string(down))
	}
}

func TestProjectsDownMigration(t *testing.T) {
	db := migratedpg.New(t, "hosting_down")
	dropScopesSchema(t, db)
	dropBucketSchema(t, db)
	dropPushSchema(t, db)
	overview, err := os.ReadFile("internal/database/migrations/sql/postgres/hosting_overview_20261216081337/down.sql")
	require.NoError(t, err)
	pgscratch.MustExec(t, db, string(overview))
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
	dropScopesSchema(t, db)
	dropBucketSchema(t, db)
	dropPushSchema(t, db)
	db.SetMaxOpenConns(2)
	db.SetMaxIdleConns(1)
	overview, err := os.ReadFile("internal/database/migrations/sql/postgres/hosting_overview_20261216081337/down.sql")
	require.NoError(t, err)
	pgscratch.MustExec(t, db, string(overview))
	down, err := os.ReadFile("internal/database/migrations/sql/postgres/hosting_projects_20261216010000/down.sql")
	require.NoError(t, err)
	pgscratch.MustExec(t, db, string(down),
		"DELETE FROM everstack.schema_migrations WHERE dialect='postgres' AND version IN (20261216010000,20261216081337)",
		`INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,lifecycle_state)
 VALUES('web','web','one','firecracker','image','running')`)
	lock, err := db.Beginx()
	require.NoError(t, err)
	defer lock.Rollback()
	// Keep an ordinary release writer open across both migration attempts.
	_, err = lock.Exec(`LOCK TABLE sandbox_app_releases IN ROW EXCLUSIVE MODE;
	SAVEPOINT machine_change; UPDATE sandbox_instances SET image='updated' WHERE id='web'`)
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
		require.Zero(t, n, "the migration must not build an index on the live release history")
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
	_, err = lock.Exec("ROLLBACK TO SAVEPOINT machine_change")
	require.NoError(t, err)
	require.NoError(t, migrations.MigrateUp(ctx, db, "postgres"))
	check(4, 1)
}

func TestHostingOverviewMigrationPreservesPlacement(t *testing.T) {
	s, p, in := groupingFixture(t)
	dropScopesSchema(t, s.DB)
	dropPushSchema(t, s.DB)
	_, err := s.Place(t.Context(), "one", p.ID, p.ProductionID, in)
	require.NoError(t, err)
	s.DB.SetMaxOpenConns(1)
	pgscratch.MustExec(t, s.DB, "SET lock_timeout='19s'")
	var old string
	require.NoError(t, s.DB.Get(&old, "SELECT placement_id FROM hosting_placements WHERE tenant_id='one'"))
	for _, direction := range []string{"down", "up"} {
		schema, err := os.ReadFile("internal/database/migrations/sql/postgres/hosting_overview_20261216081337/" + direction + ".sql")
		require.NoError(t, err)
		if direction == "down" {
			_, err = s.DB.Exec(string(schema))
			require.ErrorContains(t, err, "refusing to drop nonempty")
			pgscratch.MustExec(t, s.DB, "DELETE FROM hosting_activity WHERE tenant_id='one'")
		}
		pgscratch.MustExec(t, s.DB, string(schema))
		var current, timeout string
		require.NoError(t, s.DB.QueryRow("SELECT sandbox_id,current_setting('lock_timeout') FROM hosting_placements WHERE tenant_id='one'").Scan(&current, &timeout))
		require.Equal(t, "main", current)
		require.Equal(t, "19s", timeout)
	}
	var fresh string
	require.NoError(t, s.DB.Get(&fresh, "SELECT placement_id FROM hosting_placements WHERE tenant_id='one' AND placed_at<=now()"))
	require.NotEmpty(t, fresh)
	require.NotEqual(t, old, fresh)
}
func TestHostingPushMigrationRoundTrip(t *testing.T) {
	db := migratedpg.New(t, "hosting_push")
	db.SetMaxOpenConns(1)
	const history = "internal/database/migrations/sql/postgres/hosting_push_retention_20261216173454/"
	indexes, err := os.ReadFile(history + "up.sql")
	require.NoError(t, err)
	dropIndexes, err := os.ReadFile(history + "down.sql")
	require.NoError(t, err)
	checkIndexes := func(want int) {
		t.Helper()
		var n int
		require.NoError(t, db.Get(&n, `SELECT count(*) FROM unnest(ARRAY['hosting_push_finished_by_age',
 'hosting_push_events_by_age','hosting_push_events_by_run']) i WHERE to_regclass(i) IS NOT NULL`))
		require.Equal(t, want, n)
	}
	const root = "internal/database/migrations/sql/postgres/hosting_push_deploys_20261216145731/"
	up, err := os.ReadFile(root + "up.sql")
	require.NoError(t, err)
	down, err := os.ReadFile(root + "down.sql")
	require.NoError(t, err)
	pgscratch.MustExec(t, db, "SET lock_timeout='19s'")
	checkIndexes(3)
	pgscratch.MustExec(t, db, string(dropIndexes))
	checkIndexes(0)
	dropPushSchema(t, db)
	pgscratch.MustExec(t, db, string(up), string(indexes))
	checkIndexes(3)
	const insert = `INSERT INTO hosting_push_sources(tenant_id,organization_id,github_tenant_key,app_id,installation_id,repository_id,full_name,branch)
 VALUES ($1,'org','org',10,$2,30,'example/web','main')`
	_, err = db.Exec(insert, "one", 20)
	require.NoError(t, err)
	_, err = db.Exec(insert, "two", 21)
	var pg *pgconn.PgError
	require.ErrorAs(t, err, &pg)
	require.Equal(t, "23505", pg.Code)
	_, err = db.Exec(string(down))
	require.ErrorContains(t, err, "refusing to drop nonempty")
	var count int
	require.NoError(t, db.Get(&count, "SELECT count(*) FROM hosting_push_sources WHERE tenant_id='one'"))
	require.Equal(t, 1, count)
	pgscratch.MustExec(t, db, "DELETE FROM hosting_push_sources WHERE tenant_id='one'", string(dropIndexes), string(down), string(up), string(indexes))
	checkIndexes(3)
	require.NoError(t, db.Get(&count, `SELECT count(*) FROM unnest(ARRAY['hosting_push_sources','hosting_push_rules',
 'hosting_push_runs','hosting_push_events']) t WHERE to_regclass(t) IS NOT NULL`))
	require.Equal(t, 4, count)
	var timeout string
	require.NoError(t, db.Get(&timeout, "SHOW lock_timeout"))
	require.Equal(t, "19s", timeout)
}
