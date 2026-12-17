package buckets

import (
	"context"
	"io"
	"testing"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/storage"
	"github.com/everstacklabs/everstack/pkg/tenant"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func discard(File) (io.Writer, error) { return io.Discard, nil }

func TestFreshMembershipFromPostgres(t *testing.T) {
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	f := newFixture(t)
	_, p := f.setup(t, "one")
	f.membership = entryaccess.DecideMembership
	org, tier := uuid.NewString(), "pro"
	p.Actor, p.Membership = uuid.NewString(), uuid.NewString()
	f.db.MustExec(`CREATE TABLE everstack.organizations(id uuid PRIMARY KEY, access_enforcement text);
 CREATE TABLE everstack.organization_members(id uuid PRIMARY KEY, organization_id uuid, user_id uuid, role text)`)
	f.db.MustExec(`INSERT INTO everstack.organizations VALUES ($1, 'enforce')`, org)
	f.db.MustExec(`INSERT INTO everstack.organization_members VALUES ($1, $2, $3, 'owner')`, p.Membership, org, p.Actor)
	ctx := login(t.Context(), p, "owner", tier)
	d, ok := entryaccess.RequestDecision(ctx)
	require.True(t, ok)
	d.OrgID = org
	ctx = tenant.WithConfig(ctx, &tenant.Config{InstanceID: p.Tenant, OrganizationID: org, Status: "active", PlanTier: &tier})
	ctx = entryaccess.WithDecision(ctx, d)

	file := f.put(t, ctx, p, "private", "data")
	// The same actor rejoins as an owner before the GET returns. Never
	// disclose the bytes to a request admitted by the previous membership.
	f.blob.afterGet = func(_ *storage.ObjectReader) {
		f.db.MustExec(`UPDATE everstack.organization_members SET id=$2 WHERE id=$1`, p.Membership, uuid.NewString())
	}
	started := false
	err := f.Download(ctx, p, file.ID, func(File) (io.Writer, error) {
		started = true
		return io.Discard, nil
	})
	require.ErrorIs(t, err, ErrForbidden)
	require.False(t, started)
	f.db.MustExec(`DELETE FROM everstack.organization_members WHERE organization_id=$1 AND user_id=$2`, org, p.Actor)
	_, err = f.Delete(ctx, p, file.ID, file.ID)
	require.ErrorIs(t, err, ErrForbidden)
	f.equalUsage(t, p, [4]int64{4, 1, 0, 0})
	require.Len(t, f.blob.data, 1)
}

func TestIsolation(t *testing.T) {
	f := newFixture(t)
	ctx, p := f.setup(t, "one")
	_, otherProject := f.setup(t, "one")
	sibling := f.createBucket(t, p, "sibling")
	_, otherInstance := f.setup(t, "two") // both verified decisions have the same org
	a := f.put(t, ctx, p, "private", "only in A")
	for _, q := range []Scope{sibling, otherProject, otherInstance} {
		otherCtx := login(t.Context(), q, "owner", "pro")
		other := f.put(t, otherCtx, q, "private", "in B")
		// An unknown or foreign file under a perfectly valid bucket.
		before := len(f.blob.calls)
		for _, id := range []string{a.ID, uuid.NewString()} {
			page, err := f.List(otherCtx, q, ListOptions{After: id})
			require.ErrorIs(t, err, ErrNotFound)
			require.Empty(t, page)
			require.ErrorIs(t, f.Download(otherCtx, q, id, discard), ErrNotFound)
			_, err = f.Delete(otherCtx, q, id, id)
			require.ErrorIs(t, err, ErrNotFound)
		}
		page, err := f.List(otherCtx, q, ListOptions{Key: "private"})
		require.NoError(t, err)
		require.Equal(t, []File{other}, page.Files)
		require.Len(t, f.blob.calls, before)
	}
	var foreign []Scope
	for _, id := range []string{otherProject.Bucket, otherInstance.Bucket, uuid.NewString()} {
		q := p
		q.Bucket = id
		foreign = append(foreign, q)
	}
	for _, q := range []Scope{otherInstance, otherProject} {
		bad := p
		bad.Project = q.Project
		foreign = append(foreign, bad)
		bad = p
		bad.Environment = q.Environment
		foreign = append(foreign, bad)
	}
	foreign = append(foreign, otherInstance)
	before := len(f.blob.calls)
	for _, q := range foreign {
		b, err := f.Get(ctx, q)
		require.ErrorIs(t, err, ErrNotFound)
		require.Empty(t, b)
		page, err := f.List(ctx, q, ListOptions{})
		require.ErrorIs(t, err, ErrNotFound)
		require.Empty(t, page)
		out, err := f.Put(ctx, q, input("private", "B"))
		require.ErrorIs(t, err, ErrNotFound)
		require.Empty(t, out)
		require.ErrorIs(t, f.Download(ctx, q, a.ID, discard), ErrNotFound)
		_, err = f.Delete(ctx, q, a.ID, a.ID)
		require.ErrorIs(t, err, ErrNotFound)
		tx := f.db.MustBegin()
		_, _, err = f.RemoveTx(ctx, tx, q, Removal{Revision: 99, Confirm: "Photos"})
		require.ErrorIs(t, err, ErrNotFound)
		require.NoError(t, tx.Rollback())
	}
	in := Create{RequestID: uuid.NewString(), Revision: 99, Name: "Photos", Slug: "photos"}
	for _, env := range []string{otherInstance.Environment, otherProject.Environment, uuid.NewString()} {
		q := p
		q.Bucket = ""
		q.Environment = env
		tx := f.db.MustBegin()
		_, err := f.CreateTx(ctx, tx, q, in, allowClaim)
		require.ErrorIs(t, err, ErrNotFound)
		require.NoError(t, tx.Rollback())
	}
	require.Len(t, f.blob.calls, before)
	f.checkUsage(t, p, [4]int64{9, 1, 0, 0}, [4]int64{17, 3, 0, 0}, [4]int64{17, 3, 0, 0})
	f.equalUsage(t, otherInstance, [4]int64{4, 1, 0, 0})
}

func TestAuthorityAndPermissions(t *testing.T) {
	f := newFixture(t)
	ctx, p := f.setup(t, "one")
	file := f.put(t, ctx, p, "secret", "only here")
	member := login(t.Context(), p, "member", "pro")
	_, err := f.Get(member, p)
	require.NoError(t, err)
	require.NoError(t, f.Download(member, p, file.ID, discard))
	_, err = f.List(member, p, ListOptions{})
	require.NoError(t, err)
	before := len(f.blob.calls)
	for _, bad := range []context.Context{member, contextkeys.WithAuthenticatedAPIKey(ctx, p.Tenant, "key"),
		contextkeys.WithAPIKeyID(ctx, "id"), contextkeys.WithCloudUserID(ctx, "other"),
		contextkeys.WithAgentHop(ctx, 1), sandbox.WithAgentSandbox(ctx), retention.WithPolicy(ctx, true)} {
		_, err = f.Put(bad, p, input("more", "data"))
		require.ErrorIs(t, err, ErrForbidden)
		_, err = f.Delete(bad, p, file.ID, file.ID)
		require.ErrorIs(t, err, ErrForbidden)
		tx := f.db.MustBegin()
		q := p
		q.Bucket = ""
		_, err = f.CreateTx(bad, tx, q, Create{}, allowClaim)
		require.ErrorIs(t, err, ErrForbidden)
		_, _, err = f.RemoveTx(bad, tx, p, Removal{Revision: 2, Confirm: "Photos"})
		require.ErrorIs(t, err, ErrForbidden)
		require.NoError(t, tx.Rollback())
		if bad != member {
			_, err = f.Get(bad, p)
			require.ErrorIs(t, err, ErrForbidden)
		}
	}
	for _, permission := range []string{"storage.read", "storage.delete", "storage.write", "sandboxes.delete", "sandboxes.write"} {
		bad := login(t.Context(), p, "admin", "pro")
		d, _ := entryaccess.RequestDecision(bad)
		delete(d.Perms, permission)
		bad = entryaccess.WithDecision(bad, d)
		switch permission {
		case "storage.read":
			_, err = f.Get(bad, p)
		case "storage.delete":
			_, err = f.Delete(bad, p, file.ID, file.ID)
		case "sandboxes.delete":
			tx := f.db.MustBegin()
			_, _, err = f.RemoveTx(bad, tx, p, Removal{Revision: 2, Confirm: "Photos"})
			require.NoError(t, tx.Rollback())
		default:
			_, err = f.Put(bad, p, input("more", "data"))
		}
		require.ErrorIs(t, err, ErrForbidden)
	}
	q := p
	q.Actor = "mallory"
	_, err = f.Get(ctx, q)
	require.ErrorIs(t, err, ErrForbidden)
	q = p
	q.Membership = "member-replacement"
	_, err = f.Get(ctx, q)
	require.ErrorIs(t, err, ErrForbidden)
	d, _ := entryaccess.RequestDecision(ctx)
	d.Unavailable = true
	_, err = f.Get(entryaccess.WithDecision(ctx, d), p)
	require.ErrorIs(t, err, ErrUnavailable)
	original := f.membership
	f.membership = func(context.Context, *sqlx.DB, string, entryaccess.Target) entryaccess.Decision {
		return entryaccess.Decision{Unavailable: true}
	}
	_, err = f.Put(ctx, p, input("more", "data"))
	require.ErrorIs(t, err, ErrUnavailable)
	f.membership = original
	f.disabled.Store(true)
	_, err = f.List(ctx, p, ListOptions{})
	require.ErrorIs(t, err, ErrNotFound)
	_, err = f.Put(ctx, p, input("more", "data"))
	require.ErrorIs(t, err, ErrNotFound)
	require.Len(t, f.blob.calls, before)
	f.equalUsage(t, p, [4]int64{9, 1, 0, 0})
}

func TestRecheckAfterProviderIO(t *testing.T) {
	f := newFixture(t)
	ctx, p := f.setup(t, "one")
	file := f.put(t, ctx, p, "old", "a")
	started := false
	f.blob.afterGet = func(_ *storage.ObjectReader) { f.disabled.Store(true) }
	err := f.Download(ctx, p, file.ID, func(File) (io.Writer, error) {
		started = true
		return io.Discard, nil
	})
	require.ErrorIs(t, err, ErrNotFound)
	require.False(t, started)
	f.disabled.Store(false)
	f.blob.afterGet = nil
	f.blob.afterPut = func(string) error {
		old := f.membership
		f.membership = func(ctx context.Context, db *sqlx.DB, actor string, target entryaccess.Target) entryaccess.Decision {
			d := old(ctx, db, actor, target)
			d.MembershipID = "replacement"
			return d
		}
		return nil
	}
	_, err = f.Put(ctx, p, input("new", "b"))
	require.ErrorIs(t, err, ErrForbidden)
	f.equalUsage(t, p, [4]int64{1, 1, 1, 1})
	f.disabled.Store(true)
	result, err := f.Reconcile(t.Context(), p.Tenant, 10)
	require.NoError(t, err)
	require.Equal(t, 1, result.Completed)
	f.equalUsage(t, p, [4]int64{1, 1, 0, 0})
	require.Len(t, f.blob.data, 1)
	require.Len(t, f.readings, 1)
}

func TestUnknownPlanAndCell(t *testing.T) {
	f := newFixture(t)
	ctx, p := f.setup(t, "one")
	tier := "pro"
	// Keep the verified request target intact while changing only the
	// separate quota mapping. An unverified host fails earlier in Access.
	ctx = entryaccess.WithTarget(ctx, entryaccess.Target{OrganizationID: "org", InstanceID: p.Tenant})
	for _, tc := range []*tenant.Config{
		nil, {InstanceID: "two", OrganizationID: "org", Status: "active", PlanTier: &tier},
		{InstanceID: p.Tenant, OrganizationID: "org", Status: "active"},
		{InstanceID: p.Tenant, OrganizationID: "elsewhere", Status: "active", PlanTier: &tier},
		{InstanceID: p.Tenant, OrganizationID: "org", Status: "paused", PlanTier: &tier},
	} {
		_, err := f.Put(tenant.WithConfig(ctx, tc), p, input("new", "x"))
		require.ErrorIs(t, err, ErrUnavailable)
	}
	_, err := f.Put(login(t.Context(), p, "owner", "unknown"), p, input("new", "x"))
	require.ErrorIs(t, err, ErrUnavailable)
	f.db.MustExec(`UPDATE hosting_buckets SET cell_id='missing' WHERE tenant_id=$1 AND id=$2`, p.Tenant, p.Bucket)
	_, err = f.Get(ctx, p)
	require.ErrorIs(t, err, ErrUnavailable)
	_, err = f.Put(ctx, p, input("new", "x"))
	require.ErrorIs(t, err, ErrUnavailable)
	require.Empty(t, f.blob.calls)
}

func TestProductionPlacementIdentity(t *testing.T) {
	f := newFixture(t)
	ctx, p := f.setup(t, "one")
	standing := p
	standing.Bucket, standing.Environment = "", uuid.NewString()
	f.db.MustExec(`INSERT INTO hosting_environments (tenant_id,project_id,id,name,slug,kind)
 VALUES ($1,$2,$3,'Test','test','standing')`, p.Tenant, p.Project, standing.Environment)
	tx := f.db.MustBegin()
	_, err := f.CreateTx(ctx, tx, standing, Create{RequestID: uuid.NewString(), Revision: 1, Slug: "photos", Name: "Photos"}, allowClaim)
	require.ErrorIs(t, err, ErrNotFound)
	require.NoError(t, tx.Rollback())

	// A matching resource ID alone does not prove the placement points at
	// this bucket incarnation. Neither the user nor a worker may follow it.
	in := input("private", "x")
	r, err := f.reserve(ctx, p, in)
	require.NoError(t, err)
	f.due(p, r.File.ID)
	f.db.MustExec(`UPDATE hosting_product_placements SET resource_created_at=resource_created_at+interval '1 second'
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND kind='bucket' AND resource_id=$4`,
		p.Tenant, p.Project, p.Environment, p.Bucket)
	_, err = f.Get(ctx, p)
	require.ErrorIs(t, err, ErrNotFound)
	_, err = f.Put(ctx, p, input("new", "x"))
	require.ErrorIs(t, err, ErrNotFound)
	report, err := f.Reconcile(t.Context(), p.Tenant, 10)
	require.ErrorIs(t, err, ErrUnavailable)
	require.Empty(t, report)
	f.equalUsage(t, p, [4]int64{0, 0, 1, 1})
	require.Empty(t, f.blob.calls)
}
