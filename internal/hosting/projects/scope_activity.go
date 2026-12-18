package projects

import (
	"cmp"
	"context"
	"database/sql"
	"slices"
	"strconv"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/retention"
)

// ScopeActivityLimit is one page of the scoped activity feed.
const ScopeActivityLimit = 50

// ActivityScope is a scope already resolved on the server: ids only, never
// request slugs. Environment, Kind, ResourceID and ComponentID narrow it.
type ActivityScope struct {
	Project, Environment          string
	Kind, ResourceID, ComponentID string
	Before                        *ActivityCursor
}

// ActivityCursor is the (time, id) of the last row of a page.
type ActivityCursor struct {
	At time.Time
	ID string
}

type ActivityPage struct {
	Rows []Activity
	Next *ActivityCursor
}

// ScopeActivity is the merged feed (activity rows and push events) at a
// narrow scope. Rows are attributed by their own project and environment,
// as written. Visibility is the environment overview's (recentActivity):
// variable names need sandboxes.write, a row of a machine whose current
// incarnation differs is hidden, native kinds need their own read and show
// only grouping events, and buckets keep their cell rule. Under the
// zero-retention policy the feed is empty, as the overview's is.
func (s *Store) ScopeActivity(ctx context.Context, tenant string, sc ActivityScope, a ProductAccess, cell string) (ActivityPage, error) {
	page := ActivityPage{Rows: []Activity{}}
	if s.For(tenant) == nil || !validID(tenant) || sc.Project == "" {
		return page, ErrNotFound
	}
	d, ok := entryaccess.RequestDecision(ctx)
	if ok && contextkeys.IsDashboardUser(ctx) {
		d, ok = d.AwaitVerified(ctx, tenant)
	} else {
		ok = false
	}
	if !ok || !d.Perms.Has("sandboxes.read") {
		return page, ErrForbidden
	}
	if retention.Enabled(contextkeys.WithTenantID(ctx, tenant)) {
		return page, nil
	}
	view := productView{}
	if cell != "" || a.Any() {
		if v, err := s.view(ctx, tenant, cell, a); err == nil {
			view = v
		}
	}
	tx, err := s.DB.BeginTxx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()

	args := []any{tenant, sc.Project, sc.Environment, d.Perms.Has("sandboxes.write")}
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	kinds := `x.resource_kind IN ('app','worker','sandbox','postgres','redis')` + view.activity(&args)
	where := ""
	switch sc.Kind {
	case "":
	case "app", "worker", "sandbox":
		where += " AND x.sandbox_id=" + arg(sc.ResourceID)
	case "postgres", "redis":
		where += " AND x.service_id=" + arg(sc.ResourceID)
	default:
		where += " AND x.component_id=" + arg(sc.ComponentID) + " AND x.resource_kind=" + arg(sc.Kind)
	}
	if c := sc.Before; c != nil {
		where += " AND (x.occurred_at,x.id::text)<(" + arg(c.At) + "::timestamptz," + arg(c.ID) + "::text)"
	}
	var rows []activityRow
	err = tx.SelectContext(ctx, &rows, `SELECT x.id::text,x.occurred_at,x.actor_id,x.action,x.component_id,
 x.component_name,x.resource_kind,COALESCE(s.id,'') AS sandbox_id,COALESCE(d.id,'') AS service_id,
 COALESCE(r.id,'') AS release_id,COALESCE(x.variable_name,'') AS variable_name
 FROM hosting_activity x
 LEFT JOIN hosting_placements h ON h.tenant_id=$1 AND h.project_id=x.project_id AND h.environment_id=x.environment_id
   AND h.placement_id=x.placement_id AND h.component_id=x.component_id
 LEFT JOIN sandbox_instances s ON s.id=h.sandbox_id AND s.workspace_incarnation=h.incarnation AND `+ownedMachine+`
 LEFT JOIN sandbox_apps a ON `+originApp+`
 LEFT JOIN sandbox_app_releases r ON r.app_label=a.label AND r.id=x.release_id
 LEFT JOIN sandbox_app_services d ON d.tenant_id=$1 AND d.id=x.service_id
   AND (h.service_id=d.id OR a.label IS NOT NULL)
 WHERE x.tenant_id=$1 AND x.project_id=$2 AND ($3='' OR x.environment_id=$3)
   AND ($4 OR x.action<>'variable_changed')
   AND (`+kinds+`)
   AND NOT EXISTS (SELECT 1 FROM sandbox_instances current_machine
    WHERE current_machine.id=x.sandbox_id AND COALESCE(NULLIF(current_machine.instance_id,''),current_machine.tenant_id)=$1
    AND current_machine.workspace_incarnation IS DISTINCT FROM x.incarnation)
   AND (h.placement_id IS NULL OR (x.occurred_at>=h.placed_at AND (h.service_id IS NOT NULL OR s.id IS NOT NULL)))`+where+`
 ORDER BY x.occurred_at DESC,x.id::text DESC LIMIT `+strconv.Itoa(ScopeActivityLimit+1), args...)
	if err != nil {
		return page, err
	}
	pushOn := s.PushEnabled != nil && s.PushEnabled(tenant)
	if pushOn && (sc.Kind == "" || sc.Kind == "app") {
		pushes, err := scopePushActivity(ctx, tx, tenant, sc)
		if err != nil {
			return page, err
		}
		rows = mergePushActivity(pushes, rows)
	}
	_ = tx.Rollback()
	if len(rows) > ScopeActivityLimit {
		rows = rows[:ScopeActivityLimit]
		last := rows[len(rows)-1]
		page.Next = &ActivityCursor{At: last.OccurredAt, ID: last.ID}
	}
	names, stop := context.WithTimeout(ctx, 500*time.Millisecond)
	defer stop()
	if events := s.nameActors(names, d.OrgID, rows); events != nil {
		page.Rows = events
	}
	return page, nil
}

// scopePushActivity is withPushActivity at a scope: only events of a
// current placement, after it was placed, in Production.
func scopePushActivity(ctx context.Context, tx interface {
	SelectContext(context.Context, any, string, ...any) error
}, tenant string, sc ActivityScope) ([]activityRow, error) {
	args := []any{tenant, sc.Project, sc.Environment}
	where := ""
	if sc.Kind == "app" {
		args = append(args, sc.ResourceID)
		where += " AND e.sandbox_id=$" + strconv.Itoa(len(args))
	}
	if c := sc.Before; c != nil {
		args = append(args, c.At, c.ID)
		where += " AND (e.occurred_at,e.event_id::text)<($" + strconv.Itoa(len(args)-1) + "::timestamptz,$" + strconv.Itoa(len(args)) + "::text)"
	}
	var pushes []activityRow
	err := tx.SelectContext(ctx, &pushes, `SELECT e.event_id::text AS id,e.occurred_at,e.actor_id,
 'push_'||e.transition AS action,h.component_id,c.name AS component_name,'app' AS resource_kind,
 s.id AS sandbox_id,COALESCE(r.id,'') AS release_id,e.branch,left(e.sha,8) AS sha,e.reason,e.attempt
 FROM hosting_push_events e
 JOIN hosting_placements h ON h.tenant_id=$1 AND h.project_id=e.project_id AND h.environment_id=e.environment_id
 AND h.placement_id=e.placement_id AND h.sandbox_id=e.sandbox_id AND h.incarnation=e.incarnation
 JOIN hosting_environments v ON v.tenant_id=$1 AND v.project_id=h.project_id AND v.id=h.environment_id AND v.kind='production'
 JOIN hosting_components c ON c.tenant_id=$1 AND c.project_id=h.project_id AND c.id=h.component_id
 JOIN sandbox_instances s ON s.id=h.sandbox_id AND s.workspace_incarnation=h.incarnation AND `+ownedMachine+`
 JOIN sandbox_apps a ON a.label=e.app_label AND `+originApp+`
 LEFT JOIN sandbox_app_releases r ON r.app_label=a.label AND r.id=e.release_id
 WHERE e.tenant_id=$1 AND e.project_id=$2 AND ($3='' OR e.environment_id=$3) AND e.occurred_at>=h.placed_at`+where+`
 ORDER BY e.occurred_at DESC,e.event_id::text DESC LIMIT `+strconv.Itoa(ScopeActivityLimit+1), args...)
	return pushes, err
}

// mergePushActivity keeps the newest rows of both sources, dropping a
// release_served row that a push_served event already reports.
func mergePushActivity(pushes, rows []activityRow) []activityRow {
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
	return pushes[:min(len(pushes), ScopeActivityLimit+1)]
}
