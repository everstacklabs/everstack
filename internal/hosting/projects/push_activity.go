package projects

import (
	"cmp"
	"context"
	"slices"

	"github.com/jmoiron/sqlx"
)

// Events retain historical IDs for audit. Only an exact, still-owned
// Production placement can project one into a human-readable feed.
func withPushActivity(ctx context.Context, q sqlx.QueryerContext, tenant string, env *Environment, rows []activityRow) []activityRow {
	var pushes []activityRow
	err := sqlx.SelectContext(ctx, q, &pushes, `SELECT e.event_id::text AS id,e.occurred_at,e.actor_id,
 'push_'||e.transition AS action,h.component_id,c.name AS component_name,'app' AS resource_kind,
 s.id AS sandbox_id,COALESCE(r.id,'') AS release_id,e.branch,left(e.sha,8) AS sha,e.reason,e.attempt
 FROM hosting_push_events e
 JOIN hosting_placements h ON h.tenant_id=$1 AND h.project_id=$2 AND h.environment_id=$3
 AND h.placement_id=e.placement_id AND h.sandbox_id=e.sandbox_id AND h.incarnation=e.incarnation
 JOIN hosting_environments v ON v.tenant_id=$1 AND v.project_id=$2 AND v.id=h.environment_id AND v.kind='production'
 JOIN hosting_components c ON c.tenant_id=$1 AND c.project_id=$2 AND c.id=h.component_id
 JOIN sandbox_instances s ON s.id=h.sandbox_id AND s.workspace_incarnation=h.incarnation AND `+ownedMachine+`
 JOIN sandbox_apps a ON a.label=e.app_label AND `+originApp+`
 LEFT JOIN sandbox_app_releases r ON r.app_label=a.label AND r.id=e.release_id
 WHERE e.tenant_id=$1 AND e.project_id=$2 AND e.environment_id=$3 AND e.occurred_at>=h.placed_at
 ORDER BY e.occurred_at DESC,e.event_id DESC LIMIT 5`, tenant, env.Project.ID, env.ID)
	if err != nil || len(pushes) == 0 {
		return rows
	}
	// A served push already identifies its successful release. If a second
	// writer also reported it, prefer the event with the run information.
	served := map[string]bool{}
	for _, p := range pushes {
		if p.Action == "push_served" && p.ReleaseID != "" {
			served[p.ReleaseID] = true
		}
	}
	for _, r := range rows {
		if r.Action != "release_served" || !served[r.ReleaseID] {
			pushes = append(pushes, r)
		}
	}
	slices.SortFunc(pushes, func(a, b activityRow) int {
		if order := b.OccurredAt.Compare(a.OccurredAt); order != 0 {
			return order
		}
		return cmp.Compare(b.ID, a.ID)
	})
	return pushes[:min(len(pushes), 5)]
}
