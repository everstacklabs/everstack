package projects

import (
	"context"
	"database/sql"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/retention"
)

// Environment uses one snapshot for the map, placement intervals and
// aggregates. Internal map-only reads never acquire access to the panels.
func (s *Store) Environment(ctx context.Context, tenant, project, environment string) (Environment, error) {
	return s.environment(ctx, tenant, project, environment, productView{})
}

// EnvironmentWithBuckets is an opt-in read for the dashboard. The ordinary
// Environment method retains its closed set of kinds for existing clients.
func (s *Store) EnvironmentWithBuckets(ctx context.Context, tenant, project, environment, cell string) (Environment, error) {
	if err := s.checkBucketView(ctx, tenant, cell); err != nil {
		return Environment{}, err
	}
	return s.environment(ctx, tenant, project, environment, productView{cell: cell})
}

func (s *Store) environment(ctx context.Context, tenant, project, environment string, view productView) (Environment, error) {
	if s.For(tenant) == nil {
		return Environment{}, ErrNotFound
	}
	if !validID(tenant) || !validSlug.MatchString(project) || environment != "production" {
		return Environment{}, ErrNotFound
	}
	d, ok := entryaccess.RequestDecision(ctx)
	if ok && contextkeys.IsDashboardUser(ctx) {
		d, ok = d.AwaitVerified(ctx, tenant)
	} else {
		ok = false
	}
	if !ok || !d.Perms.Has("sandboxes.read") {
		if view.on() {
			return Environment{}, ErrForbidden
		}
		return s.environmentMap(ctx, s.DB, tenant, project, environment, productView{})
	}
	keep := !retention.Enabled(contextkeys.WithTenantID(ctx, tenant))
	tx, err := s.DB.BeginTxx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return Environment{}, err
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	env, err := s.environmentMap(ctx, tx, tenant, project, environment, view)
	if err != nil {
		return Environment{}, err
	}

	if view.cell != "" {
		if err := loadBucketUsage(ctx, tx, tenant, view.cell, &env); err != nil {
			return Environment{}, err
		}
	}
	if view.on() {
		if err := loadProducts(ctx, tx, tenant, view, &env); err != nil {
			return Environment{}, err
		}
	}

	// A missing or slow observation store must not take the map down.
	panels, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var activity []activityRow
	if keep {
		activity = recentActivity(panels, tx, tenant, &env, d.Perms.Has("sandboxes.write"), view)
		if s.PushEnabled != nil && s.PushEnabled(tenant) {
			activity = withPushActivity(panels, tx, tenant, &env, activity)
		}
		if d.Perms.Has("issues.read") && s.IssueTracer != nil {
			env.Issues = openIssues(panels, tx, tenant, &env, now)
		}
	}
	env.Traffic = environmentTraffic(panels, tx, tenant, &env, now.Truncate(time.Minute))
	// The platform and gateway pools may be the same in a self-hosted setup.
	// Release the snapshot before looking up the current organization members.
	_ = tx.Rollback()
	names, stop := context.WithTimeout(ctx, 500*time.Millisecond)
	defer stop()
	env.Activity = s.nameActors(names, d.OrgID, activity)
	return env, nil
}
