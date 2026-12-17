package projects_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/moderation"
	"github.com/everstacklabs/everstack/internal/hosting/producttest"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/receipts"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func siteFixture(t *testing.T) *producttest.Fixture {
	t.Helper()
	f := producttest.New(t)
	require.NoError(t, f.Products.RegisterSites(f.DB, f.Instances, nil))
	return f
}

func TestProductAtomicPlacementMoveDetach(t *testing.T) {
	f := siteFixture(t)
	a, b := f.Project(t, f.Instance, "alpha"), f.Project(t, f.Instance, "bravo")
	id := f.Site(t, f.Instance, "original")
	in := producttest.Placement(id)
	ctx := f.Owner
	check := func(rev1, rev2, placements, events, receipts int) {
		t.Helper()
		var x, y, z, activity, requests int
		require.NoError(t, f.DB.QueryRow(`SELECT
 (SELECT revision FROM hosting_projects WHERE id=$1),(SELECT revision FROM hosting_projects WHERE id=$2),
 (SELECT count(*) FROM hosting_product_placements),
 (SELECT count(*) FROM hosting_activity WHERE resource_kind='site' AND actor_id=$3
   AND service_id IS NULL AND sandbox_id IS NULL AND variable_name IS NULL),
 (SELECT count(*) FROM hosting_operation_receipts)`, a.Project, b.Project, f.Platform.UserID.String()).Scan(&x, &y, &z, &activity, &requests))
		require.Equal(t, []int{rev1, rev2, placements, events, receipts}, []int{x, y, z, activity, requests})
	}
	f.DB.MustExec(`ALTER TABLE hosting_operation_receipts ADD CONSTRAINT no_receipt CHECK (false)`)
	_, err := f.Products.Place(ctx, a, in)
	require.Error(t, err)
	check(1, 1, 0, 0, 0)
	f.DB.MustExec(`ALTER TABLE hosting_operation_receipts DROP CONSTRAINT no_receipt`)
	type response struct {
		r   projects.ProductResult
		err error
	}
	ch := make(chan response, 2)
	for range 2 {
		go func() { p, err := f.Products.Place(ctx, a, in); ch <- response{p, err} }()
	}
	first, second := <-ch, <-ch
	require.NoError(t, first.err)
	require.Equal(t, first, second)
	p := first.r
	require.Equal(t, int64(2), p.Revision)
	require.Equal(t, "site", p.Kind)
	require.NotEmpty(t, p.PlacementID)
	require.NotEmpty(t, p.ComponentID)
	check(2, 1, 1, 1, 1)
	reuse := in
	reuse.Name = "Another"
	_, err = f.Products.Place(ctx, a, reuse)
	require.ErrorIs(t, err, projects.ErrConflict)
	_, err = f.Products.Place(ctx, b, producttest.Placement(id))
	require.ErrorIs(t, err, projects.ErrConflict)
	move := producttest.Move(p.PlacementID, b)
	stale := move
	stale.DestinationRevision++
	_, err = f.Products.Move(ctx, a, p.ComponentID, stale)
	require.ErrorIs(t, err, projects.ErrChanged)
	f.DB.MustExec(`ALTER TABLE hosting_activity ADD CONSTRAINT no_move CHECK (component_name<>'Moved')`)
	_, err = f.Products.Move(ctx, a, p.ComponentID, move)
	require.Error(t, err)
	check(2, 1, 1, 1, 1)
	f.DB.MustExec(`ALTER TABLE hosting_activity DROP CONSTRAINT no_move`)
	f.DB.MustExec(`INSERT INTO hosting_components (tenant_id,project_id,id,kind,slug,name) VALUES ($1,$2,'machine','sandbox','moved','Machine')`, f.Instance, b.Project)
	_, err = f.Products.Move(ctx, a, p.ComponentID, move)
	require.ErrorIs(t, err, projects.ErrConflict)
	check(2, 1, 1, 1, 1)
	f.DB.MustExec(`DELETE FROM hosting_components WHERE id='machine'`)
	for range 2 {
		go func() { r, err := f.Products.Move(ctx, a, p.ComponentID, move); ch <- response{r, err} }()
	}
	first, second = <-ch, <-ch
	require.NoError(t, first.err)
	require.Equal(t, first, second)
	m := first.r
	require.Equal(t, "site", m.Kind)
	require.NotEqual(t, p.PlacementID, m.PlacementID)
	require.NotEqual(t, p.ComponentID, m.ComponentID)
	require.Equal(t, int64(3), m.SourceRevision)
	require.Equal(t, int64(2), m.Revision)
	check(3, 2, 1, 3, 2)
	_, err = f.Products.Place(ctx, a, in)
	require.ErrorIs(t, err, projects.ErrNotFound, "a prior receipt cannot resolve a moved site")
	_, err = f.Products.Detach(ctx, b, m.ComponentID, projects.ProductRemoval{Revision: 1, PlacementID: p.PlacementID})
	require.ErrorIs(t, err, projects.ErrNotFound)
	removed, err := f.Products.Detach(ctx, b, m.ComponentID, projects.ProductRemoval{Revision: 2, PlacementID: m.PlacementID})
	require.NoError(t, err)
	require.Equal(t, int64(3), removed.Revision)
	require.Equal(t, b.Environment, removed.ProductionID)
	check(3, 3, 0, 4, 2)
	_, err = f.Products.Move(ctx, a, p.ComponentID, move)
	require.ErrorIs(t, err, projects.ErrNotFound)
	var slug string
	require.NoError(t, f.DB.Get(&slug, `SELECT slug FROM sites WHERE id=$1`, id))
	require.Equal(t, "original", slug)
}

func TestProductScopeBeforeConflictsAndDisabledRemoval(t *testing.T) {
	f := siteFixture(t)
	ctx := f.Owner
	a, b := f.Project(t, f.Instance, "shop"), f.Project(t, f.Instance, "bravo")
	foreign := f.Project(t, f.Sibling, "shop")
	id := f.Site(t, f.Instance, "original")
	p, err := f.Products.Place(ctx, a, producttest.Placement(id))
	require.NoError(t, err)
	other := f.Site(t, f.Sibling, "sibling")
	org := f.Site(t, f.Org, "organization")
	for _, target := range []string{other, org, uuid.NewString()} {
		_, err = f.Products.Place(ctx, a, producttest.Placement(target))
		require.ErrorIs(t, err, projects.ErrNotFound)
	}
	for _, dest := range []projects.ComponentScope{
		foreign, {Tenant: f.Instance, Project: b.Project, Environment: foreign.Environment}, {Tenant: f.Instance, Project: foreign.Project, Environment: b.Environment},
	} {
		in := producttest.Move(p.PlacementID, dest)
		in.Revision = 99
		_, err = f.Products.Move(ctx, a, p.ComponentID, in)
		require.ErrorIs(t, err, projects.ErrNotFound)
	}
	for _, denied := range []context.Context{
		producttest.Restrict(t, ctx, "member"), producttest.Restrict(t, ctx, "admin", "sites.write"),
		producttest.Restrict(t, ctx, "owner", "sites.read"), producttest.Restrict(t, ctx, "owner", "sandboxes.write"),
		contextkeys.WithAgentHop(ctx, 1), projects.DenyProductionWrite(ctx), retention.WithPolicy(ctx, true),
	} {
		_, err = f.Products.Move(denied, a, p.ComponentID, producttest.Move(p.PlacementID, b))
		require.ErrorIs(t, err, projects.ErrForbidden)
		_, err = f.Products.Detach(denied, a, p.ComponentID, projects.ProductRemoval{PlacementID: p.PlacementID, Revision: 2})
		require.ErrorIs(t, err, projects.ErrForbidden)
		require.ErrorIs(t, f.Delete(denied, f.Instance, a.Project, projects.Removal{Revision: 2}), projects.ErrForbidden)
	}
	// Dispatch follows the stored placement in its exact scope.
	for scope, want := range map[projects.ComponentScope]bool{a: true, b: false, foreign: false,
		{Tenant: f.Sibling, Project: a.Project, Environment: a.Environment}: false} {
		owned, err := f.Products.Owns(ctx, scope, p.ComponentID)
		require.NoError(t, err)
		require.Equal(t, want, owned, scope)
	}
	disabled := &projects.Store{DB: f.DB, Instances: f.Instances, Accounts: f.Accounts}
	projects.RegisterBucketGuard(&disabled.Guards)
	projects.RegisterProductGuard(disabled)
	// The legacy component removal never reaches a placed Website, with or
	// without the placement switch.
	for _, store := range []*projects.Store{f.Store, disabled} {
		_, err = store.Remove(ctx, f.Instance, a.Project, a.Environment, p.ComponentID, projects.Removal{Revision: 2})
		require.ErrorIs(t, err, projects.ErrNotFound)
	}
	var placed int
	require.NoError(t, f.DB.Get(&placed, `SELECT count(*) FROM hosting_product_placements WHERE component_id=$1`, p.ComponentID))
	require.Equal(t, 1, placed)
	_, err = disabled.Products.Place(ctx, b, producttest.Placement(other))
	require.ErrorIs(t, err, projects.ErrNotFound)
	_, err = disabled.Products.Detach(ctx, a, p.ComponentID, projects.ProductRemoval{PlacementID: p.PlacementID, Revision: 2})
	require.ErrorIs(t, err, projects.ErrNotFound)
	var conflict *projects.Conflict
	require.ErrorAs(t, disabled.Delete(ctx, f.Instance, a.Project, projects.Removal{Revision: 2}), &conflict)
	require.Equal(t, "product_present", conflict.Code)
	require.NoError(t, f.Delete(ctx, f.Instance, a.Project, projects.Removal{Revision: 2}))
	var count int
	require.NoError(t, f.DB.Get(&count, `SELECT count(*) FROM sites WHERE id=$1 AND status='active'`, id))
	require.Equal(t, 1, count)
}

func TestProductPlacementOrderingAndMissingTarget(t *testing.T) {
	f := siteFixture(t)
	ctx := f.Owner
	a, b := f.Project(t, f.Instance, "alpha"), f.Project(t, f.Instance, "bravo")
	id := f.Site(t, f.Instance, "original")
	in := producttest.Placement(id)
	// A native writer can own the slug lock while waiting to check the
	// shared grouping lock. A competing placement must never wait on it.
	err := moderation.NewPostgresStore(f.DB).WithProjectionLock(ctx, "original", func(locked context.Context) error {
		_, err := f.Products.Place(locked, a, in)
		return err
	})
	require.ErrorIs(t, err, projects.ErrBusy)
	p, err := f.Products.Place(ctx, a, in)
	require.NoError(t, err)
	f.DB.MustExec(`UPDATE sites SET created_at=created_at+interval '1 hour' WHERE id=$1`, id)
	_, err = f.Products.Move(ctx, a, p.ComponentID, producttest.Move(p.PlacementID, b))
	require.ErrorIs(t, err, projects.ErrNotFound)
	_, err = f.Products.Detach(ctx, a, p.ComponentID, projects.ProductRemoval{Revision: 2, PlacementID: p.PlacementID})
	require.NoError(t, err)
	in.Revision = 3
	in.RequestID = uuid.NewString()
	p, err = f.Products.Place(ctx, a, in)
	require.NoError(t, err)
	f.DB.MustExec(`DELETE FROM sites WHERE id=$1`, id)
	_, err = f.Products.Detach(ctx, a, p.ComponentID, projects.ProductRemoval{Revision: 4, PlacementID: p.PlacementID})
	require.NoError(t, err)
}

func TestProductFreshAuthorityAfterWait(t *testing.T) {
	f := siteFixture(t)
	a := f.Project(t, f.Instance, "alpha")
	id := f.Site(t, f.Instance, "original")
	ctx := f.Owner
	in := producttest.Placement(id)
	tx, err := projects.BeginReservationTx(ctx, f.DB)
	require.NoError(t, err)
	defer tx.Rollback()
	require.NoError(t, f.Config.Receipts.LockTx(ctx, tx, receipts.Key{Tenant: f.Instance, RequestID: in.RequestID}))
	done := make(chan error, 1)
	go func() { _, err := f.Products.Place(ctx, a, in); done <- err }()
	require.Eventually(t, func() bool {
		var waiting bool
		return f.DB.Get(&waiting, `SELECT EXISTS(SELECT FROM pg_locks WHERE database=(SELECT oid FROM pg_database WHERE datname=current_database())
 AND locktype='advisory' AND NOT granted)`) == nil && waiting
	}, 3*time.Second, 10*time.Millisecond)
	f.Platform.RevokeIdentitySession(t, f.Upstream)
	require.NoError(t, tx.Commit())
	require.ErrorIs(t, <-done, projects.ErrForbidden)
	var n int
	require.NoError(t, f.DB.Get(&n, `SELECT count(*) FROM hosting_operation_receipts`))
	require.Zero(t, n)
	require.NoError(t, f.DB.Get(&n, `SELECT count(*) FROM hosting_product_placements`))
	require.Zero(t, n)
	_, err = f.Products.Authorize(ctx, f.Instance)
	require.True(t, errors.Is(err, projects.ErrForbidden))
}
