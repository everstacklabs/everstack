package scopes

import (
	"os"
	"testing"

	"github.com/everstacklabs/everstack/internal/database/migrations"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Tests 6 and 12: replay the real migration over a seeded database. The
// backfill opens only live rows, sets restricted from markers that already
// exist, and opens exactly the rows the Go liveness fragment calls live.
func TestBackfillMatchesLiveness(t *testing.T) {
	f := newFixture(t, "backfill")
	down, err := os.ReadFile("internal/database/migrations/sql/postgres/hosting_placement_intervals_20261218190000/down.sql")
	require.NoError(t, err)
	f.exec(string(down))
	f.exec(`DELETE FROM everstack.schema_migrations WHERE dialect='postgres' AND version=20261218190000`)

	for _, tenant := range []string{tenantA, tenantB} {
		prefix := map[string]string{tenantA: "a", tenantB: "b"}[tenant]
		f.stack(tenant, prefix)
		for _, m := range []string{"live", "rep", "priv", "stale", "soft", "term", "dead", "deadrep"} {
			f.machine(prefix+"-"+m, tenant)
		}
		for _, c := range []string{"priv", "stale", "soft", "term", "dead"} {
			f.component(tenant, prefix+"p", prefix+c, "sandbox", c)
		}
		f.place(tenant, prefix+"p", prefix+"prod", prefix+"web", "app", prefix+"-live")
		f.placeService(tenant, prefix+"p", prefix+"prod", prefix+"db", "postgres", prefix+"-svc")
		f.placeProduct(tenant, prefix+"p", prefix+"stage", prefix+"fn", "function", uuid.NewString(), "fn")
		// A private machine whose marker predates the migration.
		f.place(tenant, prefix+"p", prefix+"prod", prefix+"priv", "sandbox", prefix+"-priv")
		f.marker(prefix+"-priv", tenant)
		// A live app whose replica is the private machine.
		f.app(prefix+"-live", tenant, prefix+"-label")
		f.release(prefix+"-r1", prefix+"-label")
		f.promote(prefix+"-label", prefix+"-r1", prefix+"-live", prefix+"-rep", prefix+"-priv")
		// A stale incarnation, a soft-destroyed and a terminated machine.
		f.place(tenant, prefix+"p", prefix+"prod", prefix+"stale", "sandbox", prefix+"-stale")
		f.exec(`UPDATE sandbox_instances SET workspace_incarnation='inc-2' WHERE id=$1`, prefix+"-stale")
		f.place(tenant, prefix+"p", prefix+"prod", prefix+"soft", "sandbox", prefix+"-soft")
		f.exec(`UPDATE sandbox_instances SET destroyed_at=now() WHERE id=$1`, prefix+"-soft")
		f.place(tenant, prefix+"p", prefix+"prod", prefix+"term", "sandbox", prefix+"-term")
		f.exec(`UPDATE sandbox_instances SET lifecycle_state='terminated' WHERE id=$1`, prefix+"-term")
		// A dead release: targets remain but the release is not active.
		f.place(tenant, prefix+"p", prefix+"prod", prefix+"dead", "sandbox", prefix+"-dead")
		f.app(prefix+"-dead", tenant, prefix+"-deadlabel")
		f.release(prefix+"-d1", prefix+"-deadlabel")
		f.promote(prefix+"-deadlabel", prefix+"-d1", prefix+"-dead", prefix+"-deadrep")
		f.exec(`UPDATE sandbox_app_releases SET state='failed' WHERE id=$1`, prefix+"-d1")
	}

	require.NoError(t, migrations.Ensure(t.Context(), f.db, "postgres"))
	f.consistent(tenantA, tenantB)
	for prefix, tenant := range map[string]string{"a": tenantA, "b": tenantB} {
		for _, gone := range []string{"stale", "soft", "term", "deadrep"} {
			var n int
			require.NoError(t, f.db.Get(&n, `SELECT (SELECT count(*) FROM hosting_placement_intervals WHERE sandbox_id=$1)
 + (SELECT count(*) FROM hosting_app_target_intervals WHERE sandbox_id=$1)`, prefix+"-"+gone))
			require.Zero(t, n, gone)
		}
		var restricted []bool
		require.NoError(t, f.db.Select(&restricted, `SELECT restricted FROM hosting_placement_intervals WHERE sandbox_id=$1
 UNION ALL SELECT restricted FROM hosting_app_target_intervals WHERE sandbox_id=$1`, prefix+"-priv"))
		require.Equal(t, []bool{true, true}, restricted)
		var public int
		require.NoError(t, f.db.Get(&public, `SELECT count(*) FROM hosting_placement_intervals WHERE sandbox_id IN ($1,$2) AND NOT restricted`,
			prefix+"-live", prefix+"-dead"))
		require.Equal(t, 2, public)
		var backfilled int
		require.NoError(t, f.db.Get(&backfilled, `SELECT count(*) FROM hosting_placement_intervals
 WHERE tenant_id=$1 AND (uncertain OR valid_from<>verified_through OR valid_until IS NOT NULL)`, tenant))
		require.Zero(t, backfilled, "backfill opens from now, certain")
	}
}
