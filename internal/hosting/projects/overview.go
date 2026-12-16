package projects

import (
	"context"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/retention"
)

// Only a verified environment reader may aggregate over its full membership.
// A missing data source must not make the environment map unavailable.
func (s *Store) overview(ctx context.Context, tenant string, env *Environment) {
	d, ok := entryaccess.RequestDecision(ctx)
	if !ok || !contextkeys.IsDashboardUser(ctx) {
		return
	}
	d, ok = d.AwaitVerified(ctx, tenant)
	if !ok || !d.Perms.Has("sandboxes.read") {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	now := time.Now().UTC()
	env.Traffic = s.traffic(ctx, tenant, env, now.Truncate(time.Minute))
	if !retention.Enabled(contextkeys.WithTenantID(ctx, tenant)) {
		if d.Perms.Has("issues.read") && s.IssueTracer != nil {
			env.Issues = s.openIssues(ctx, tenant, env, now)
		}
		env.Activity = s.recentActivity(ctx, tenant, d.OrgID, env, d.Perms.Has("sandboxes.write"))
	}
}
