package usage

import (
	"os"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/backups/registry"
	"github.com/stretchr/testify/require"
)

func TestPGMigrationAndRestoreBoundary(t *testing.T) {
	f := newFixture(t)
	const dir = "internal/database/migrations/sql/postgres/hosting_usage_20261217160000/"
	f.machine(t, "one", "machine", time.Now().Add(-time.Minute))
	f.place(t, "one", "machine", "kept")
	f.sweep(t, "one", time.Now())
	tables := []string{"bindings", "allocations", "builds", "readings", "entries", "periods"}
	for _, suffix := range tables {
		name := "hosting_usage_" + suffix
		meta, ok := registry.Tables[name]
		require.True(t, ok)
		require.False(t, meta.Captured())
	}
	for _, direction := range []string{"down", "up"} {
		raw, err := os.ReadFile(dir + direction + ".sql")
		require.NoError(t, err)
		tx, err := f.db.BeginTxx(t.Context(), nil)
		require.NoError(t, err)
		defer tx.Rollback()
		_, err = tx.Exec(string(raw))
		require.NoError(t, err)
		require.NoError(t, tx.Commit())
		want := 0
		if direction == "up" {
			want = len(tables)
		}
		require.EqualValues(t, want, f.count(t, `SELECT count(*) FROM pg_class
			WHERE relkind='r' AND relname LIKE 'hosting_usage_%' AND pg_table_is_visible(oid)`))
		require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM hosting_price_revisions`))
		require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM hosting_placements WHERE tenant_id='one'`))
		require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM sandbox_instances WHERE billing_started_at IS NOT NULL`))
	}
	f.sweep(t, "one", time.Now())
	require.Zero(t, f.total(t, "one", "compute"))
}
