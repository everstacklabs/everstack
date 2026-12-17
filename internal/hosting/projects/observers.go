package projects

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/registry"
	"github.com/jmoiron/sqlx"
)

type MembershipKind string

const (
	MembershipPlaced             MembershipKind = "placed"
	MembershipRemoved            MembershipKind = "removed"
	MembershipMoved              MembershipKind = "moved"
	MembershipPromoted           MembershipKind = "promoted"
	MembershipUnpublished        MembershipKind = "unpublished"
	MembershipEnvironmentRetired MembershipKind = "environment_retired"
	MembershipProjectDeleted     MembershipKind = "project_deleted"
)

type MachineRef struct {
	ID, Incarnation string
	Position        int
}

type MembershipChange struct {
	Kind                                                                           MembershipKind
	Tenant, Project, Environment, Component, PlacementID, ResourceKind, ResourceID string
	Machines                                                                       []MachineRef
}

type MembershipHook interface {
	ChangeTx(ctx context.Context, tx *sqlx.Tx, at time.Time, c MembershipChange) error
}

// TenantHook is optional for membership hooks and release observers. A
// hook that records only some Hosting tenants is skipped for every other
// tenant before any savepoint, timestamp or placement lookup runs.
type TenantHook interface {
	ObservesTenant(tenant string) bool
}

// Observes reports whether hook records the tenant. A hook without the
// optional filter observes every Hosting tenant.
func Observes(hook any, tenant string) bool {
	h, ok := hook.(TenantHook)
	return !ok || h.ObservesTenant(tenant)
}

// Each observer owns only its savepoint. Roll back partial writes even if the
// callback returns a Go error without putting Postgres in the failed state.
func membershipSavepoint(ctx context.Context, tx *sqlx.Tx, run func() error) bool {
	if _, err := tx.ExecContext(ctx, "SAVEPOINT evs_membership_hook"); err != nil {
		return false
	}
	if err := run(); err == nil {
		if _, err = tx.ExecContext(ctx, "RELEASE SAVEPOINT evs_membership_hook"); err == nil {
			return true
		}
	}
	// This also handles callbacks that accidentally swallowed a SQL error.
	if _, err := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT evs_membership_hook"); err == nil {
		_, _ = tx.ExecContext(ctx, "RELEASE SAVEPOINT evs_membership_hook")
	}
	return false
}

// observed reports whether any hook records the tenant. Without one the
// writer runs exactly as it does with no hooks installed.
func (s *Store) observed(tenant string) bool {
	return s.EnabledFor(tenant) && slices.ContainsFunc(s.Membership, func(hook MembershipHook) bool { return Observes(hook, tenant) })
}

// MembershipTx reports the post-change members. Empty Machines closes the
// binding. Project deletion is one project-wide event. An observer must
// verify its own coverage because metering failures do not veto the writer.
func (s *Store) MembershipTx(ctx context.Context, tx *sqlx.Tx, c MembershipChange) {
	if !s.observed(c.Tenant) {
		return
	}
	var at time.Time
	for _, hook := range s.Membership {
		if !Observes(hook, c.Tenant) {
			continue
		}
		membershipSavepoint(ctx, tx, func() error {
			if at.IsZero() {
				if err := tx.GetContext(ctx, &at, "SELECT transaction_timestamp()"); err != nil {
					return err
				}
			}
			event := c
			event.Machines = slices.Clone(c.Machines)
			return registry.Observe(ctx, func(clean context.Context) error {
				return hook.ChangeTx(clean, tx, at, event)
			})
		})
	}
}

// AppMembershipTx runs after promotion or unpublish, with the app locked.
// Unpublishing leaves the placed origin but no active replica targets.
func (s *Store) AppMembershipTx(ctx context.Context, tx *sqlx.Tx, tenant, label string, kind MembershipKind) {
	if label == "" || (kind != MembershipPromoted && kind != MembershipUnpublished) {
		return
	}
	s.placementMembershipTx(ctx, tx, MembershipChange{Tenant: tenant, Kind: kind}, label)
}

// Resolve only the current incarnation and committed active pool. A pending
// candidate, a reused ID or an unplaced app cannot supply members.
func (s *Store) placementMembershipTx(ctx context.Context, tx *sqlx.Tx, c MembershipChange, label string) {
	if !s.observed(c.Tenant) {
		return
	}
	ok := membershipSavepoint(ctx, tx, func() error {
		var origin, incarnation, release string
		err := tx.QueryRowxContext(ctx, `SELECT h.project_id,h.environment_id,h.component_id,h.placement_id::text,
 CASE WHEN a.label IS NULL THEN h.kind ELSE `+machineKind+` END,COALESCE(h.sandbox_id,h.service_id),
 COALESCE(s.id,''),COALESCE(s.workspace_incarnation,''),COALESCE(a.active_release,'')
 FROM hosting_placements h
 LEFT JOIN sandbox_instances s ON s.id=h.sandbox_id AND s.workspace_incarnation=h.incarnation
  AND COALESCE(NULLIF(s.instance_id,''),s.tenant_id)=$1
 LEFT JOIN sandbox_apps a ON `+originApp+`
 WHERE h.tenant_id=$1 AND (($2<>'' AND a.label=$2) OR
 ($2='' AND h.project_id=$3 AND h.environment_id=$4 AND h.component_id=$5))`,
			c.Tenant, label, c.Project, c.Environment, c.Component).Scan(&c.Project, &c.Environment, &c.Component, &c.PlacementID,
			&c.ResourceKind, &c.ResourceID, &origin, &incarnation, &release)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil || origin == "" || c.Kind == MembershipRemoved {
			return err
		}
		if release != "" {
			if err := tx.SelectContext(ctx, &c.Machines, `SELECT t.sandbox_id AS id,t.incarnation,t.position
 FROM sandbox_app_targets t JOIN sandbox_instances s ON s.id=t.sandbox_id AND s.workspace_incarnation=t.incarnation
 WHERE t.release_id=$2 AND t.position>0 AND t.sandbox_id<>$3 AND COALESCE(NULLIF(s.instance_id,''),s.tenant_id)=$1
 ORDER BY t.position`, c.Tenant, release, origin); err != nil {
				return err
			}
		}
		c.Machines = append([]MachineRef{{ID: origin, Incarnation: incarnation}}, c.Machines...)
		return nil
	})
	if ok && c.PlacementID != "" {
		s.MembershipTx(ctx, tx, c)
	}
}
