package projects

import (
	"os"
	"testing"

	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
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
