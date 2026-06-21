package authz

import (
	"context"
	"fmt"

	"github.com/jmoiron/sqlx"
)

// BackfillStats reports what a backfill wrote.
type BackfillStats struct {
	OrgMemberships       int
	WorkspaceParents     int
	WorkspaceMemberships int
	InstanceParents      int
}

// BackfillFromCloudSchema seeds the tuple store from the existing cloud
// control-plane membership tables so the ReBAC engine reflects current access
// without a flag day. It is idempotent (Write uses ON CONFLICT DO NOTHING), so
// it is safe to run repeatedly during rollout.
//
// Mapping:
//
//	everstack.organization_members(organization_id, user_id, role) -> organization:<org>#<role>@user:<uid>
//	everstack.workspaces(id, organization_id)                      -> workspace:<ws>#parent@organization:<org>
//	everstack.workspace_members(workspace_id, user_id, role)       -> workspace:<ws>#<role>@user:<uid>
//	everstack.managed_instances(id, workspace_id)                  -> instance:<inst>#parent@workspace:<ws>
func BackfillFromCloudSchema(ctx context.Context, db *sqlx.DB, store TupleStore) (BackfillStats, error) {
	var stats BackfillStats

	// Org memberships.
	orgRows, err := db.QueryxContext(ctx,
		`SELECT organization_id::text, user_id::text, role FROM everstack.organization_members`)
	if err != nil {
		return stats, fmt.Errorf("authz backfill: org members: %w", err)
	}
	var tuples []Tuple
	for orgRows.Next() {
		var orgID, userID, role string
		if err := orgRows.Scan(&orgID, &userID, &role); err != nil {
			orgRows.Close()
			return stats, err
		}
		r := Role(role)
		if !r.Valid() {
			r = RoleMember // tolerate legacy/blank roles as the safe default
		}
		tuples = append(tuples, OrgMembership(orgID, userID, r))
	}
	orgRows.Close()
	stats.OrgMemberships = len(tuples)

	// Workspace -> org parent links.
	wsRows, err := db.QueryxContext(ctx,
		`SELECT id::text, organization_id::text FROM everstack.workspaces`)
	if err != nil {
		return stats, fmt.Errorf("authz backfill: workspaces: %w", err)
	}
	for wsRows.Next() {
		var wsID, orgID string
		if err := wsRows.Scan(&wsID, &orgID); err != nil {
			wsRows.Close()
			return stats, err
		}
		tuples = append(tuples, WorkspaceParent(wsID, orgID))
		stats.WorkspaceParents++
	}
	wsRows.Close()

	// Explicit workspace memberships.
	wmRows, err := db.QueryxContext(ctx,
		`SELECT workspace_id::text, user_id::text, role FROM everstack.workspace_members`)
	if err != nil {
		return stats, fmt.Errorf("authz backfill: workspace members: %w", err)
	}
	for wmRows.Next() {
		var wsID, userID, role string
		if err := wmRows.Scan(&wsID, &userID, &role); err != nil {
			wmRows.Close()
			return stats, err
		}
		r := Role(role)
		if !r.Valid() {
			r = RoleMember
		}
		tuples = append(tuples, WorkspaceMembership(wsID, userID, r))
		stats.WorkspaceMemberships++
	}
	wmRows.Close()

	if err != nil {
		return stats, fmt.Errorf("authz backfill: managed instances: %w", err)
	}
	for instRows.Next() {
		var instID, wsID string
		if err := instRows.Scan(&instID, &wsID); err != nil {
			instRows.Close()
			return stats, err
		}
		tuples = append(tuples, InstanceParent(instID, wsID))
		stats.InstanceParents++
	}
	instRows.Close()

	if err := store.Write(ctx, tuples...); err != nil {
		return stats, fmt.Errorf("authz backfill: write tuples: %w", err)
	}
	return stats, nil
}
