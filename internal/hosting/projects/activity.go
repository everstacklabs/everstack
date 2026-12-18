package projects

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

type Activity struct {
	ID            string    `json:"id"`
	OccurredAt    time.Time `json:"occurred_at" db:"occurred_at"`
	ActorName     string    `json:"actor_name"`
	Action        string    `json:"action"`
	ComponentID   string    `json:"component_id" db:"component_id"`
	ComponentName string    `json:"component_name" db:"component_name"`
	ResourceKind  string    `json:"resource_kind" db:"resource_kind"`
	SandboxID     string    `json:"sandbox_id,omitempty" db:"sandbox_id"`
	ServiceID     string    `json:"service_id,omitempty" db:"service_id"`
	ReleaseID     string    `json:"release_id,omitempty" db:"release_id"`
	VariableName  string    `json:"variable_name,omitempty" db:"variable_name"`
	Branch        string    `json:"branch,omitempty"`
	SHA           string    `json:"sha,omitempty"`
	Reason        string    `json:"reason,omitempty"`
	Attempt       int       `json:"attempt,omitempty"`
}

func activityActor(ctx context.Context, tenant string) string {
	if d, ok := entryaccess.RequestDecision(ctx); ok && contextkeys.IsDashboardUser(ctx) {
		if d, ok = d.AwaitVerified(ctx, tenant); ok {
			if d.PlatformUserID != "" {
				return d.PlatformUserID
			}
			return d.UserID
		}
	}
	return ""
}

const insertActivity = `INSERT INTO hosting_activity
 (tenant_id,project_id,environment_id,placement_id,component_id,component_name,sandbox_id,incarnation,resource_kind,
 action,actor_id,service_id,release_id,variable_name)
 SELECT h.tenant_id,h.project_id,h.environment_id,h.placement_id,h.component_id,c.name,h.sandbox_id,h.incarnation,
 CASE WHEN h.service_id IS NOT NULL THEN h.kind ELSE ` + machineKind + ` END, `

const placementScope = ` FROM hosting_placements h
 JOIN hosting_environments e ON e.tenant_id=h.tenant_id AND e.project_id=h.project_id
  AND e.id=h.environment_id AND e.kind='production'
 JOIN hosting_components c ON c.tenant_id=h.tenant_id AND c.project_id=h.project_id AND c.id=h.component_id
 LEFT JOIN sandbox_instances s ON s.id=h.sandbox_id AND s.workspace_incarnation=h.incarnation AND ` + ownedMachine + `
 LEFT JOIN sandbox_apps a ON ` + originApp

func placementActivity(ctx context.Context, tx *sqlx.Tx, tenant, project, env, component, action string) error {
	if retention.Enabled(contextkeys.WithTenantID(ctx, tenant)) {
		return nil
	}
	return writeActivity(ctx, tx, insertActivity+`$5,$6,h.service_id,NULL,NULL`+placementScope+`
 WHERE h.tenant_id=$1 AND h.project_id=$2 AND h.environment_id=$3 AND h.component_id=$4
 AND (s.id IS NOT NULL OR h.service_id IS NOT NULL)`, tenant, project, env, component, action, activityActor(ctx, tenant))
}

// A local login may use a different ID from its platform membership.
func releaseActor(ctx context.Context, tenant string) string {
	actor := activityActor(ctx, tenant)
	if actor == contextkeys.GetAuthenticatedUserID(ctx) || retention.Enabled(contextkeys.WithTenantID(ctx, tenant)) {
		return ""
	}
	return actor
}

// Promotion on a controller has no user session. Carry a verified platform
// identity across the queue only when the release creator is a local alias.
func (s *Store) ReleaseServed(ctx context.Context, tx *sqlx.Tx, tenant, label, release, actor string) error {
	if s.For(tenant) == nil || retention.Enabled(contextkeys.WithTenantID(ctx, tenant)) {
		return nil
	}
	return writeActivity(ctx, tx, insertActivity+`'release_served',COALESCE(NULLIF($4,''),r.created_by,''),NULL,r.id,NULL`+placementScope+`
 JOIN sandbox_app_releases r ON r.app_label=a.label AND r.id=$3 AND r.state='live'
 WHERE h.tenant_id=$1 AND a.label=$2 AND COALESCE(a.active_release,a.port_release)=r.id`, tenant, label, release, actor)
}

// VariableChange only accepts names and link identities. A value, even a
// non-secret one, must never enter the activity log.
type VariableChange struct {
	Name    string `json:"name"`
	Added   string `json:"added"`
	Removed string `json:"removed"`
}

func (s *Store) VariablesChanged(ctx context.Context, tx *sqlx.Tx, tenant, label string, changes []VariableChange) error {
	if s.For(tenant) == nil || len(changes) == 0 || retention.Enabled(contextkeys.WithTenantID(ctx, tenant)) {
		return nil
	}
	data, err := json.Marshal(changes)
	if err != nil {
		return err
	}
	return writeActivity(ctx, tx, insertActivity+`x.action,$3,x.service_id,NULL,x.name`+placementScope+`
 CROSS JOIN jsonb_to_recordset($4::jsonb) AS v(name text, added text, removed text)
 CROSS JOIN LATERAL (
   SELECT 'database_unlinked' AS action,v.removed AS service_id,NULL::text AS name WHERE v.removed<>''
   UNION ALL SELECT 'database_linked',v.added,NULL WHERE v.added<>''
   UNION ALL SELECT 'variable_changed',NULL,v.name WHERE v.removed='' AND v.added=''
 ) x
 WHERE h.tenant_id=$1 AND a.label=$2`, tenant, label, activityActor(ctx, tenant), string(data))
}

type activityRow struct {
	Activity
	Actor string `db:"actor_id"`
}

func recentActivity(ctx context.Context, q sqlx.QueryerContext, tenant string, env *Environment, variables bool, view productView) []activityRow {
	var rows []activityRow
	kinds := `x.resource_kind IN ('app','worker','sandbox','postgres','redis')`
	args := []any{tenant, env.Project.ID, env.ID, variables}
	kinds += view.activity(&args)
	err := sqlx.SelectContext(ctx, q, &rows, `SELECT x.id::text,x.occurred_at,x.actor_id,x.action,x.component_id,
 x.component_name,x.resource_kind,COALESCE(s.id,'') AS sandbox_id,COALESCE(d.id,'') AS service_id,
 COALESCE(r.id,'') AS release_id,COALESCE(x.variable_name,'') AS variable_name
 FROM hosting_activity x
 LEFT JOIN hosting_placements h ON h.tenant_id=$1 AND h.project_id=$2 AND h.environment_id=$3
   AND h.placement_id=x.placement_id AND h.component_id=x.component_id
 LEFT JOIN sandbox_instances s ON s.id=h.sandbox_id AND s.workspace_incarnation=h.incarnation AND `+ownedMachine+`
 LEFT JOIN sandbox_apps a ON `+originApp+`
 LEFT JOIN sandbox_app_releases r ON r.app_label=a.label AND r.id=x.release_id
 LEFT JOIN sandbox_app_services d ON d.tenant_id=$1 AND d.id=x.service_id
   AND (h.service_id=d.id OR a.label IS NOT NULL)
 WHERE x.tenant_id=$1 AND x.project_id=$2 AND x.environment_id=$3
   AND ($4 OR x.action<>'variable_changed')
   AND (`+kinds+`)
   AND NOT EXISTS (SELECT 1 FROM sandbox_instances current_machine
    WHERE current_machine.id=x.sandbox_id AND COALESCE(NULLIF(current_machine.instance_id,''),current_machine.tenant_id)=$1
    AND current_machine.workspace_incarnation IS DISTINCT FROM x.incarnation)
   AND (h.placement_id IS NULL OR (x.occurred_at>=h.placed_at AND (h.service_id IS NOT NULL OR s.id IS NOT NULL)))
 ORDER BY x.occurred_at DESC,x.id DESC LIMIT 5`, args...)
	if err != nil {
		return nil
	}
	return rows
}

func (s *Store) nameActors(ctx context.Context, org string, rows []activityRow) []Activity {
	return s.nameActorsN(ctx, org, rows, 100)
}

// nameActorsN names at most limit distinct actors.
func (s *Store) nameActorsN(ctx context.Context, org string, rows []activityRow, limit int) []Activity {
	if len(rows) == 0 {
		return nil
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		if r.Actor != "" {
			ids = append(ids, r.Actor)
		}
	}
	names := s.actorNamesN(ctx, org, ids, limit)
	events := make([]Activity, 0, len(rows))
	for _, r := range rows {
		r.ComponentName = loghistory.RedactJobText(r.ComponentName)
		r.ActorName = names[r.Actor]
		if strings.HasPrefix(r.Action, "push_") {
			switch r.Actor {
			case "github_push":
				r.ActorName = "GitHub"
			case "policy", "manual":
				r.ActorName = "Hosting"
			}
		}
		if r.ActorName == "" {
			r.ActorName = "Unknown"
		}
		events = append(events, r.Activity)
	}
	return events
}

func (s *Store) actorNamesN(ctx context.Context, org string, ids []string, limit int) map[string]string {
	if s.Accounts == nil || org == "" || len(ids) == 0 {
		return nil
	}
	var rows []struct{ ID, Name string }
	err := s.Accounts.SelectContext(ctx, &rows, `SELECT u.id::text,COALESCE(u.name,'') AS name
 FROM everstack.organization_members m JOIN everstack.users u ON u.id=m.user_id
 WHERE m.organization_id=$1 AND u.id::text=ANY($2::text[]) LIMIT $3`, org, pq.Array(ids), max(limit, 1))
	if err != nil {
		return nil
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		name := strings.TrimSpace(r.Name)
		if validName(name) && !strings.ContainsAny(name, "@:/=") && loghistory.RedactJobText(name) == name {
			out[r.ID] = name
		}
	}
	return out
}
