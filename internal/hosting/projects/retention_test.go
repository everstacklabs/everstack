package projects

import (
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/stretchr/testify/require"
)

func TestHostingActivityRetention(t *testing.T) {
	s, _, _ := overviewFixture(t)
	// Keep all recent events, the newest hundred for a quiet project, and
	// everything in a project with less than a hundred old events.
	pgscratch.MustExec(t, s.DB, `INSERT INTO hosting_activity (tenant_id,project_id,environment_id,placement_id,
  occurred_at,actor_id,action,component_id,component_name,resource_kind)
 SELECT h.tenant_id,h.project_id,h.environment_id,h.placement_id,
   now() - CASE WHEN h.sandbox_id='other' AND i>1 THEN interval '89 days' ELSE interval '91 days' END,
   i::text,'resource_added',h.component_id,'test','app'
 FROM hosting_placements h CROSS JOIN generate_series(1,130) i
 WHERE h.sandbox_id IN ('web','other') OR (h.sandbox_id='foreign' AND i<=10)
 ORDER BY i::integer`)
	s.expireObservations()
	var rows []struct {
		Project   string
		N, Oldest int
	}
	require.NoError(t, s.DB.Select(&rows, `SELECT project_id AS project,count(*) AS n,min(actor_id::int) AS oldest
 FROM hosting_activity GROUP BY project_id ORDER BY project_id`))
	require.Len(t, rows, 3)
	require.Equal(t, 10, rows[0].N)
	require.Equal(t, 129, rows[1].N)
	require.Equal(t, 100, rows[2].N)
	require.Equal(t, 31, rows[2].Oldest)
}
