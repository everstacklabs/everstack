package migratedpg

import (
	"testing"

	"github.com/everstacklabs/everstack/internal/database/migrations"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/stretchr/testify/require"
)

func TestPreviewCleanupUsesMigrationSchema(t *testing.T) {
	db := pgscratch.New(t, "preview_path")
	t.Chdir(repoRoot(t))
	pgscratch.MustExec(t, db, "CREATE SCHEMA everstack")
	require.NoError(t, migrations.EnsureOnSchema(t.Context(), db, "everstack"))

	tx := db.MustBegin()
	defer tx.Rollback()
	tx.MustExec(`SET LOCAL search_path = public`)
	tx.MustExec(`INSERT INTO everstack.sandbox_instances(id, session_id, tenant_id, instance_id, backend, image, lifecycle_state, workspace_incarnation)
        SELECT id, id, 'org', 'one', 'firecracker', 'test', 'running', 'inc' FROM unnest(ARRAY['a','b']) id`)
	tx.MustExec(`INSERT INTO everstack.sandbox_apps(sandbox_id, tenant_id, incarnation, run_id, label, port, health_path, keep_running, published, revision, active_release)
        SELECT id, 'one', workspace_incarnation, workspace_run_id, 'app-'||md5(id), 3000, '/', true, true, 1, id FROM everstack.sandbox_instances`)
	tx.MustExec(`INSERT INTO everstack.sandbox_app_releases(id, app_label, spec, state)
        SELECT sandbox_id, label, '{}', 'live' FROM everstack.sandbox_apps`)
	tx.MustExec(`INSERT INTO everstack.sandbox_app_previews(tenant_id, sandbox_id, incarnation, release_id, attempts, retry_at)
        SELECT tenant_id, sandbox_id, incarnation, sandbox_id, 1, now() FROM everstack.sandbox_apps`)

	for _, step := range []struct {
		update    string
		remaining int
	}{
		{`UPDATE everstack.sandbox_instances SET workspace_incarnation='new' WHERE id='a'`, 1},
		{`UPDATE everstack.sandbox_apps SET published=false WHERE sandbox_id='b'`, 0},
	} {
		_, err := tx.Exec(step.update)
		require.NoError(t, err)
		var n int
		require.NoError(t, tx.Get(&n, `SELECT count(*) FROM everstack.sandbox_app_previews`))
		require.Equal(t, step.remaining, n)
	}
}
