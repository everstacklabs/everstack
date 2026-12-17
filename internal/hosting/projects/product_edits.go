package projects

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/hosting/receipts"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// ProductPlacement is constructed from one typed target by the transport.
// There is no user-supplied kind, component reuse, or native create operation.
type ProductPlacement struct {
	RequestID, Kind, ResourceID, Slug, Name string
	Revision                                int64
	AutomationAcknowledged                  bool
}

type ProductMove struct {
	RequestID, PlacementID, DestinationProjectID, DestinationEnvironmentID, Slug, Name string
	Revision, DestinationRevision                                                      int64
}

type ProductRemoval struct {
	PlacementID string
	Revision    int64
}

type ProductResult struct {
	ComponentID    string `json:"component_id"`
	PlacementID    string `json:"placement_id"`
	Kind           string `json:"kind"`
	Revision       int64  `json:"revision"`
	SourceRevision int64  `json:"source_revision,omitempty"`
}

type productIDs struct {
	ComponentID string `json:"component_id"`
	PlacementID string `json:"placement_id"`
	ResourceID  string `json:"product_id"`
}

type productBinding struct {
	productIDs
	Kind, Name string
	Created    time.Time
}

type productEditor struct {
	*Products
	tx     *sqlx.Tx
	access ProductAccess
	key    receipts.Key
	claim  receipts.Claim
}

func (p *Products) Place(ctx context.Context, scope ComponentScope, in ProductPlacement) (ProductResult, error) {
	if !p.Enabled(scope.Tenant, in.Kind) {
		return ProductResult{}, ErrNotFound
	}
	if !productUUID(in.ResourceID) || !productUUID(in.RequestID) || !in.AutomationAcknowledged ||
		in.Revision < 1 || !validSlug.MatchString(in.Slug) || !validName(in.Name) {
		return ProductResult{}, ErrInvalid
	}
	var result ProductResult
	claim := receipts.Claim{Operation: "hosting.product.place", Input: in}
	err := p.edit(ctx, scope, nil, in.RequestID, claim, func(e *productEditor) error {
		if !e.access.Place(in.Kind) {
			return ErrForbidden
		}
		created, err := p.sources[in.Kind].lock(ctx, e.tx, scope.Tenant, in.ResourceID)
		if err != nil {
			return err
		}
		var hit bool
		result, hit, err = e.replay(ctx, scope, in.Revision)
		if err != nil || hit {
			return err
		}
		binding := productBinding{Kind: in.Kind, Created: created, productIDs: productIDs{ResourceID: in.ResourceID}}
		result, err = e.add(ctx, scope, in.Revision, in.Slug, in.Name, binding)
		return err
	})
	if err != nil {
		return ProductResult{}, err
	}
	return result, nil
}

func (p *Products) Move(ctx context.Context, scope ComponentScope, component string, in ProductMove) (ProductResult, error) {
	if !productUUID(component) || !productUUID(in.PlacementID) || !productUUID(in.RequestID) ||
		in.Revision < 1 || in.DestinationRevision < 1 || !validSlug.MatchString(in.Slug) || !validName(in.Name) {
		return ProductResult{}, ErrInvalid
	}
	dest := ComponentScope{Tenant: scope.Tenant, Project: in.DestinationProjectID, Environment: in.DestinationEnvironmentID}
	var result ProductResult
	claim := receipts.Claim{Operation: "hosting.product.move", Component: component, Input: in}
	err := p.edit(ctx, scope, &dest, in.RequestID, claim, func(e *productEditor) error {
		// A successful move has consumed its source. An authenticated receipt
		// must resolve to the exact new binding before a retry can succeed.
		replayed, hit, receiptErr := e.replay(ctx, dest, in.DestinationRevision)
		if hit {
			result = replayed
			return receiptErr
		}
		from, err := e.binding(ctx, scope, component, in.PlacementID, false)
		if err != nil {
			return err
		}
		if receiptErr != nil {
			return receiptErr
		}
		if scope.Project == dest.Project {
			return ErrConflict
		}
		if _, err = e.remove(ctx, scope, in.Revision, from); err != nil {
			return err
		}
		result, err = e.add(ctx, dest, in.DestinationRevision, in.Slug, in.Name, from)
		return err
	})
	if err != nil {
		return ProductResult{}, err
	}
	result.SourceRevision = in.Revision + 1
	return result, nil
}

func (p *Products) Detach(ctx context.Context, scope ComponentScope, component string, in ProductRemoval) (Project, error) {
	if !productUUID(component) || !productUUID(in.PlacementID) || in.Revision < 1 {
		return Project{}, ErrInvalid
	}
	var project Project
	err := p.edit(ctx, scope, nil, "", receipts.Claim{}, func(e *productEditor) error {
		from, err := e.binding(ctx, scope, component, in.PlacementID, true)
		if err != nil {
			return err
		}
		project, err = e.remove(ctx, scope, in.Revision, from)
		return err
	})
	if err != nil {
		return Project{}, err
	}
	project.write = nil
	return project, nil
}

// Owns reports whether component is a native product placement in this
// exact scope. Transports dispatch on it, never on a client-supplied kind or
// field. Buckets, legacy components and foreign IDs answer false.
func (p *Products) Owns(ctx context.Context, scope ComponentScope, component string) (bool, error) {
	if !p.Available(scope.Tenant) || !productUUID(scope.Project) || !productUUID(scope.Environment) || !productUUID(component) {
		return false, nil
	}
	var owned bool
	err := p.config.Projects.DB.GetContext(ctx, &owned, `SELECT EXISTS (SELECT 1 FROM hosting_product_placements
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND component_id=$4 AND kind<>'bucket')`,
		scope.Tenant, scope.Project, scope.Environment, component)
	return owned, err
}

// edit orders receipt -> grouping -> all parents by ID. Resolve both
// Production environments before comparing revisions or returning conflicts.
func (p *Products) edit(ctx context.Context, scope ComponentScope, dest *ComponentScope, request string, claim receipts.Claim, change func(*productEditor) error) error {
	if !p.Available(scope.Tenant) {
		return ErrNotFound
	}
	scopes := []ComponentScope{scope}
	if dest != nil {
		scopes = append(scopes, *dest)
	}
	ids := make([]string, 0, len(scopes))
	for _, s := range scopes {
		if !productUUID(s.Project) || !productUUID(s.Environment) {
			return ErrInvalid
		}
		ids = append(ids, s.Project)
	}
	a, err := p.Authorize(ctx, scope.Tenant)
	if err != nil {
		return err
	}
	if !a.Any() || !p.config.Projects.CanWriteEnvironment(ctx, scope.Tenant, "production") {
		return ErrForbidden
	}
	tx, err := BeginReservationTx(ctx, p.config.Projects.DB)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = database.SetTenantGUC(ctx, tx, scope.Tenant); err != nil {
		return err
	}
	claim.Project, claim.Environment = scope.Project, scope.Environment
	claim.Actor, claim.Membership = a.actor, a.membership
	e := &productEditor{Products: p, tx: tx, access: a, key: receipts.Key{Tenant: scope.Tenant, RequestID: request}, claim: claim}
	locks := NewLocks(tx, scope.Tenant)
	if request != "" {
		if err := locks.Enter(StepReceipt); err != nil {
			return err
		}
		if err := p.config.Receipts.LockTx(ctx, tx, e.key); err != nil {
			return storeError(err)
		}
	}
	if err := locks.Grouping(ctx, true); err != nil {
		return err
	}
	if err := locks.Projects(ctx, ids...); err != nil {
		return err
	}
	for _, s := range scopes {
		var env string
		if err := tx.GetContext(ctx, &env, `SELECT id FROM hosting_environments
 WHERE tenant_id=$1 AND project_id=$2 AND id=$3 AND kind='production' FOR SHARE`,
			s.Tenant, s.Project, s.Environment); err != nil {
			return storeError(err)
		}
	}
	if err := e.reauthorize(ctx); err != nil {
		return err
	}
	if err := change(e); err != nil {
		if errors.Is(err, receipts.ErrConflict) {
			return ErrConflict
		}
		return storeError(err)
	}
	if err := e.reauthorize(ctx); err != nil {
		return err
	}
	return storeError(tx.Commit())
}

func (e *productEditor) reauthorize(ctx context.Context) error {
	a, err := e.Authorize(ctx, e.access.instance)
	if err != nil {
		return err
	}
	if a.productIdentity != e.access.productIdentity || !e.config.Projects.CanWriteEnvironment(ctx, a.instance, "production") {
		return ErrForbidden
	}
	for _, source := range e.access.sources {
		if e.access.Place(source.kind) && !a.Place(source.kind) {
			return ErrForbidden
		}
	}
	return nil
}

func (e *productEditor) binding(ctx context.Context, s ComponentScope, component, placement string, allowMissing bool) (productBinding, error) {
	b := productBinding{productIDs: productIDs{ComponentID: component, PlacementID: placement}}
	err := e.tx.QueryRowContext(ctx, `SELECT kind,resource_id::text,resource_created_at,name FROM hosting_product_placements
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND component_id=$4 AND placement_id=$5
 AND kind<>'bucket' FOR UPDATE`, s.Tenant, s.Project, s.Environment, component, placement).Scan(&b.Kind, &b.ResourceID, &b.Created, &b.Name)
	if err != nil {
		return productBinding{}, storeError(err)
	}
	if !e.access.Read(b.Kind) {
		return productBinding{}, ErrNotFound
	}
	if !e.access.Place(b.Kind) {
		return productBinding{}, ErrForbidden
	}
	created, err := e.sources[b.Kind].lock(ctx, e.tx, s.Tenant, b.ResourceID)
	if err != nil && !(allowMissing && errors.Is(err, ErrNotFound)) {
		return productBinding{}, err
	}
	if !allowMissing && !b.Created.Equal(created) {
		return productBinding{}, ErrNotFound
	}
	return b, nil
}

// Only server-generated IDs go in receipts. Revisions are deterministic
// from the signed request, even if the destination has changed since then.
func (e *productEditor) replay(ctx context.Context, s ComponentScope, revision int64) (ProductResult, bool, error) {
	raw, hit, err := e.config.Receipts.CheckTx(ctx, e.tx, e.key, e.claim)
	if !hit || err != nil {
		return ProductResult{}, hit, err
	}
	var ids productIDs
	if json.Unmarshal(raw, &ids) != nil || !productUUID(ids.ComponentID) || !productUUID(ids.PlacementID) || !productUUID(ids.ResourceID) {
		return ProductResult{}, true, errAccessUnavailable
	}
	b, err := e.binding(ctx, s, ids.ComponentID, ids.PlacementID, false)
	if err != nil {
		return ProductResult{}, true, err
	}
	if b.productIDs != ids {
		return ProductResult{}, true, ErrNotFound
	}
	return ProductResult{ComponentID: b.ComponentID, PlacementID: b.PlacementID, Kind: b.Kind, Revision: revision + 1}, true, nil
}

func (e *productEditor) add(ctx context.Context, s ComponentScope, revision int64, slug, name string, b productBinding) (ProductResult, error) {
	p, err := e.config.Projects.EditTx(ctx, e.tx, s.Tenant, s.Project, revision)
	if err != nil {
		return ProductResult{}, err
	}
	b.ComponentID, b.PlacementID, b.Name = uuid.NewString(), uuid.NewString(), name
	if err := ClaimComponentTx(ctx, e.tx, s, slug, b.ComponentID); err != nil {
		return ProductResult{}, err
	}
	if _, err := e.tx.ExecContext(ctx, `INSERT INTO hosting_product_placements
 (tenant_id,project_id,environment_id,component_id,placement_id,kind,resource_id,resource_created_at,slug,name)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, s.Tenant, s.Project, s.Environment, b.ComponentID, b.PlacementID, b.Kind, b.ResourceID, b.Created, slug, name); err != nil {
		return ProductResult{}, err
	}
	if err := e.record(ctx, s, b, MembershipPlaced); err != nil {
		return ProductResult{}, err
	}
	if err := e.config.Receipts.RecordTx(ctx, e.tx, e.key, e.claim, b.productIDs); err != nil {
		return ProductResult{}, err
	}
	return ProductResult{ComponentID: b.ComponentID, PlacementID: b.PlacementID, Kind: b.Kind, Revision: p.Revision}, nil
}

func (e *productEditor) remove(ctx context.Context, s ComponentScope, revision int64, b productBinding) (Project, error) {
	p, err := e.config.Projects.EditTx(ctx, e.tx, s.Tenant, s.Project, revision)
	if err != nil {
		return Project{}, err
	}
	check := RemovalCheck{Tenant: s.Tenant, Project: s.Project, Environment: s.Environment, Component: b.ComponentID}
	if err := e.config.Projects.checkRemoval(ctx, e.tx, Removal{Revision: revision}, check); err != nil {
		return Project{}, err
	}
	if err := e.record(ctx, s, b, MembershipRemoved); err != nil {
		return Project{}, err
	}
	var removed string
	err = e.tx.GetContext(ctx, &removed, `DELETE FROM hosting_product_placements
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND component_id=$4 AND placement_id=$5 AND kind=$6
 RETURNING component_id`, s.Tenant, s.Project, s.Environment, b.ComponentID, b.PlacementID, b.Kind)
	return p, err
}

func (e *productEditor) record(ctx context.Context, s ComponentScope, b productBinding, change MembershipKind) error {
	action := "resource_added"
	if change == MembershipRemoved {
		action = "resource_removed"
	}
	_, err := e.tx.ExecContext(ctx, `INSERT INTO hosting_activity
 (tenant_id,project_id,environment_id,placement_id,component_id,component_name,resource_kind,action,actor_id)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, s.Tenant, s.Project, s.Environment, b.PlacementID, b.ComponentID,
		loghistory.RedactJobText(b.Name), b.Kind, action, e.access.actor)
	if err != nil {
		return err
	}
	e.config.Projects.MembershipTx(ctx, e.tx, MembershipChange{Kind: change, Tenant: s.Tenant, Project: s.Project,
		Environment: s.Environment, Component: b.ComponentID, PlacementID: b.PlacementID, ResourceKind: b.Kind, ResourceID: b.ResourceID})
	return nil
}
