package projects

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

type Placement struct {
	Revision              int64  `json:"revision"`
	ComponentID           string `json:"component_id,omitempty"`
	Slug                  string `json:"slug,omitempty"`
	Name                  string `json:"name,omitempty"`
	SandboxID             string `json:"sandbox_id,omitempty"`
	ServiceID             string `json:"service_id,omitempty"`
	AutomationFingerprint string `json:"automation_fingerprint,omitempty"`
}

type Placed struct {
	// Internal identity for follow-up writes. Empty before the overview migration.
	PlacementID string `json:"-"`
	ComponentID string `json:"component_id"`
	Kind        string `json:"kind"`
	Revision    int64  `json:"revision"`
}

const ownedMachine = `COALESCE(NULLIF(s.instance_id,''),s.tenant_id)=$1
 AND s.workspace_incarnation<>'' AND s.destroyed_at IS NULL
 AND s.desired_state<>'terminated' AND s.lifecycle_state NOT IN ('terminated','terminating')`

const originApp = `a.tenant_id=$1 AND a.sandbox_id=s.id AND a.incarnation=s.workspace_incarnation`

const machineKind = `CASE WHEN a.label LIKE 'worker-%' THEN 'worker'
 WHEN a.label IS NOT NULL THEN 'app' ELSE 'sandbox' END`

// A replica is part of the origin's component, including while it is on
// standby. During a build the pool exists only in the pending release spec.
const replica = `EXISTS (
 SELECT 1 FROM sandbox_app_targets t
 JOIN sandbox_apps x ON x.tenant_id=$1 AND x.active_release=t.release_id
 JOIN sandbox_instances o ON o.id=x.sandbox_id AND o.workspace_incarnation=x.incarnation
 WHERE t.sandbox_id=s.id AND t.incarnation=s.workspace_incarnation AND t.position>0
 AND COALESCE(NULLIF(o.instance_id,''),o.tenant_id)=$1
) OR EXISTS (
 SELECT 1 FROM sandbox_apps x
 JOIN sandbox_instances o ON o.id=x.sandbox_id AND o.workspace_incarnation=x.incarnation
 JOIN sandbox_app_releases r ON r.app_label=x.label AND r.id=x.pending_release
 WHERE x.tenant_id=$1 AND COALESCE(NULLIF(o.instance_id,''),o.tenant_id)=$1 AND x.sandbox_id<>s.id
 AND r.spec->'Machines' @> jsonb_build_array(jsonb_build_object('ID',s.id,'Incarnation',s.workspace_incarnation))
)`

func lockResource(ctx context.Context, tx *sqlx.Tx, tenant string, in Placement) (kind, incarnation string, port int, err error) {
	if in.ServiceID != "" {
		err = tx.GetContext(ctx, &kind, `SELECT kind FROM sandbox_app_services
 WHERE tenant_id=$1 AND id=$2 AND purge_after IS NULL FOR SHARE`, tenant, in.ServiceID)
		return
	}
	err = tx.GetContext(ctx, &incarnation, `SELECT s.workspace_incarnation FROM sandbox_instances s
 WHERE s.id=$2 AND `+ownedMachine+` FOR UPDATE NOWAIT`, tenant, in.SandboxID)
	if err != nil {
		return
	}
	// A deploy can have committed while the lock was being acquired. Use a
	// fresh statement snapshot before accepting the placement.
	var busy bool
	err = tx.QueryRowContext(ctx, `SELECT `+machineKind+`, CASE WHEN a.label NOT LIKE 'worker-%' THEN a.port ELSE 0 END, (a.pending_release IS NOT NULL OR `+replica+`)
 FROM sandbox_instances s LEFT JOIN sandbox_apps a ON `+originApp+`
 WHERE s.id=$2 AND s.workspace_incarnation=$3 AND `+ownedMachine, tenant, in.SandboxID, incarnation).Scan(&kind, &port, &busy)
	if err == nil && busy {
		err = ErrBusy
	}
	return
}

func (in Placement) valid() bool {
	if in.AutomationFingerprint != "" && len(in.AutomationFingerprint) != 64 {
		return false
	}
	if (in.SandboxID == "") == (in.ServiceID == "") || !validID(in.SandboxID+in.ServiceID) {
		return false
	}
	if in.ComponentID == "" {
		return validSlug.MatchString(in.Slug) && validName(in.Name)
	}
	return validID(in.ComponentID) && (in.Slug == "" || validSlug.MatchString(in.Slug)) &&
		(in.Name == "" || validName(in.Name))
}

func machineComponent(kind string) bool {
	return kind == "app" || kind == "worker" || kind == "sandbox"
}

// The FK uses the component's saved kind. Its current machine may have
// acquired or lost an app since the component was captured.
func placementComponent(ctx context.Context, tx *sqlx.Tx, tenant, project string, in Placement, kind string) (string, string, error) {
	if in.ComponentID != "" {
		var saved, slug, name string
		err := tx.QueryRowContext(ctx, `SELECT kind,slug,name FROM hosting_components
 WHERE tenant_id=$1 AND project_id=$2 AND id=$3 FOR UPDATE`, tenant, project, in.ComponentID).Scan(&saved, &slug, &name)
		if err != nil {
			return "", "", err
		}
		if saved != kind && !(machineComponent(saved) && machineComponent(kind)) {
			return "", "", ErrInvalid
		}
		if (in.Slug != "" && in.Slug != slug) || (in.Name != "" && in.Name != name) {
			return "", "", ErrConflict
		}
		return in.ComponentID, saved, nil
	}
	id := uuid.NewString()
	if err := ClaimComponentTx(ctx, tx, ComponentScope{Tenant: tenant, Project: project}, in.Slug, id); err != nil {
		return "", "", err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO hosting_components(tenant_id,project_id,id,kind,slug,name)
 VALUES($1,$2,$3,$4,$5,$6)`, tenant, project, id, kind, in.Slug, in.Name)
	return id, kind, err
}

func (s *Store) Place(ctx context.Context, tenant, project, environment string, in Placement) (Placed, error) {
	if s.For(tenant) == nil {
		return Placed{}, ErrNotFound
	}
	if !validID(environment) || !in.valid() {
		return Placed{}, ErrInvalid
	}
	var out Placed
	_, err := s.edit(ctx, tenant, project, in.Revision, func(tx *sqlx.Tx, p *Project) error {
		var err error
		out, err = s.PlaceTx(ctx, tx, tenant, p, environment, in)
		return err
	})
	if err != nil {
		return Placed{}, err
	}
	return out, nil
}

// PlaceTx records a placement and its activity using the project returned by
// CreateTx or EditTx in tx. The project already carries the resulting revision.
// Reserve capacity first, then place machines before services. Roll back on error.
func (s *Store) PlaceTx(ctx context.Context, tx *sqlx.Tx, tenant string, p *Project, environment string, in Placement) (Placed, error) {
	if s.For(tenant) == nil || !p.writable(tx, tenant, environment) {
		return Placed{}, ErrNotFound
	}
	if !validID(environment) || !in.valid() {
		return Placed{}, ErrInvalid
	}
	project := p.ID
	kind, inc, port, err := lockResource(ctx, tx, tenant, in)
	if err != nil {
		return Placed{}, storeError(err)
	}
	var pool []string
	if in.SandboxID != "" {
		pool, err = placementPool(ctx, tx, tenant, in.SandboxID, inc)
		if err != nil {
			return Placed{}, storeError(err)
		}
		if err := s.checkControlPort(ctx, tx, tenant, pool, port); err != nil {
			return Placed{}, storeError(err)
		}
		if err := checkProductionVolumes(ctx, tx, tenant, pool); err != nil {
			return Placed{}, storeError(err)
		}
	}
	if err := confirmAutomations(ctx, tx, tenant, project, inc, pool, in); err != nil {
		return Placed{}, storeError(err)
	}
	id, saved, err := placementComponent(ctx, tx, tenant, project, in, kind)
	if err != nil {
		return Placed{}, storeError(err)
	}
	out := Placed{ComponentID: id, Kind: kind, Revision: p.Revision}
	// The environment/component primary key rejects an occupied slot.
	// Read the optional column from the returned record so placement still
	// works on a gateway that has yet to apply the overview migration.
	err = tx.GetContext(ctx, &out.PlacementID, `INSERT INTO hosting_placements(tenant_id,project_id,environment_id,component_id,kind,sandbox_id,incarnation,service_id)
 VALUES($1,$2,$3,$4,$5,NULLIF($6,''),NULLIF($7,''),NULLIF($8,''))
 RETURNING COALESCE(to_jsonb(hosting_placements)->>'placement_id','')`, tenant, project, environment, id, saved, in.SandboxID, inc, in.ServiceID)
	if err != nil {
		return Placed{}, storeError(err)
	}
	if err := placementActivity(ctx, tx, tenant, project, environment, id, "resource_added"); err != nil {
		return Placed{}, storeError(err)
	}
	s.placementMembershipTx(ctx, tx, MembershipChange{Kind: MembershipPlaced, Tenant: tenant, Project: project, Environment: environment, Component: id}, "")
	return out, nil
}

type Removal struct {
	Revision              int64  `json:"revision"`
	AutomationFingerprint string `json:"automation_fingerprint,omitempty"`
}

func (in Removal) confirm(ctx context.Context, tx *sqlx.Tx, tenant, project, component string) error {
	if in.AutomationFingerprint != "" && len(in.AutomationFingerprint) != 64 {
		return ErrInvalid
	}
	q := reviewQuery{
		sql:     productionDatabasesSQL,
		args:    []any{tenant, project, component},
		scope:   []string{"remove", tenant, project, component},
		message: "Review and confirm the production databases that will remain linked after removal.",
	}
	return q.confirm(ctx, tx, in.AutomationFingerprint)
}

// Remove drops the grouping, including an orphaned or replaced component.
// Never follow the old sandbox ID to the replacement machine.
func (s *Store) Remove(ctx context.Context, tenant, project, environment, component string, in Removal) (Project, error) {
	if s.For(tenant) == nil {
		return Project{}, ErrNotFound
	}
	if !validID(environment) || !validID(component) {
		return Project{}, ErrInvalid
	}
	return s.edit(ctx, tenant, project, in.Revision, func(tx *sqlx.Tx, p *Project) error {
		return s.RemoveTx(ctx, tx, tenant, p, environment, component, in)
	})
}

// RemoveTx requires the project returned by EditTx in tx. Only remove the
// grouping, after locking the component and confirming any linked databases.
func (s *Store) RemoveTx(ctx context.Context, tx *sqlx.Tx, tenant string, p *Project, environment, component string, in Removal) error {
	if s.For(tenant) == nil || !p.writable(tx, tenant, environment) {
		return ErrNotFound
	}
	if !validID(environment) || !validID(component) {
		return ErrInvalid
	}
	project := p.ID
	var removed string
	if err := tx.GetContext(ctx, &removed, `SELECT c.id FROM hosting_components c
 WHERE c.tenant_id=$1 AND c.project_id=$2 AND c.id=$3
 AND NOT EXISTS (SELECT 1 FROM hosting_placements h WHERE h.tenant_id=$1 AND h.project_id=$2
 AND h.component_id=c.id AND h.environment_id<>$4) FOR UPDATE`, tenant, project, component, environment); err != nil {
		if errors.Is(err, sql.ErrNoRows) && s.Guards.ProtectsBuckets() {
			return s.checkBucketDetach(ctx, tx, RemovalCheck{Tenant: tenant, Project: project, Environment: environment, Component: component}, in)
		}
		return storeError(err)
	}
	if err := s.checkRemoval(ctx, tx, in, RemovalCheck{Tenant: tenant, Project: project, Environment: environment, Component: removed}); err != nil {
		return storeError(err)
	}
	if err := placementActivity(ctx, tx, tenant, project, environment, removed, "resource_removed"); err != nil {
		return storeError(err)
	}
	s.placementMembershipTx(ctx, tx, MembershipChange{Kind: MembershipRemoved, Tenant: tenant, Project: project, Environment: environment, Component: removed}, "")
	_, err := tx.ExecContext(ctx, `DELETE FROM hosting_components WHERE tenant_id=$1 AND project_id=$2 AND id=$3`, tenant, project, removed)
	return storeError(err)
}
