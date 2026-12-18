package buckets

import (
	"context"
	"errors"
	"testing"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func TestDrainRequiresPermanentDeletion(t *testing.T) {
	f := newFixture(t)
	ctx, p := f.setup(t, "one")
	otherCtx, q := f.setup(t, "two")
	first := f.put(t, ctx, p, "a", "123")
	second := f.put(t, ctx, p, "b", "")
	other := f.put(t, otherCtx, q, "c", "other")
	drain := func(c context.Context, instance string) (bool, error) {
		var done bool
		err := database.RunWithTenant(c, f.db, instance, func(tx *sqlx.Tx) error {
			if err := projects.LockGroupingTx(c, tx, instance); err != nil {
				return err
			}
			var err error
			done, err = f.DrainTx(c, tx, instance)
			return err
		})
		return done, err
	}
	f.disabled.Store(true)
	bg := t.Context()
	_, err := drain(bg, p.Tenant)
	require.ErrorIs(t, err, ErrForbidden)
	f.deleting = func(context.Context, *sqlx.Tx, string) (bool, error) { return false, errors.New("status unavailable") }
	_, err = drain(bg, p.Tenant)
	require.ErrorIs(t, err, ErrUnavailable)
	status := "paused"
	f.deleting = func(_ context.Context, _ *sqlx.Tx, instance string) (bool, error) {
		return instance == p.Tenant && status == "deleting", nil
	}
	_, err = drain(bg, p.Tenant)
	require.ErrorIs(t, err, ErrForbidden)
	report, err := f.Reconcile(bg, p.Tenant, 10)
	require.NoError(t, err)
	require.Empty(t, report)
	status = "deleting"
	_, err = drain(ctx, p.Tenant)
	require.ErrorIs(t, err, ErrForbidden)
	_, err = drain(bg, q.Tenant)
	require.ErrorIs(t, err, ErrForbidden)
	done, err := drain(bg, p.Tenant)
	require.NoError(t, err)
	require.False(t, done)
	require.Len(t, f.blob.data, 3)
	f.blob.offline = true
	_, err = f.Reconcile(bg, p.Tenant, 10)
	require.ErrorIs(t, err, ErrUnavailable)
	f.equalUsage(t, p, [4]int64{3, 2, 0, 0})
	done, err = drain(bg, p.Tenant)
	require.NoError(t, err)
	require.False(t, done)
	f.blob.offline = false
	for range 2 {
		f.due(p, first.ID)
		f.due(p, second.ID)
		report, err = f.Reconcile(bg, p.Tenant, 10)
		require.NoError(t, err)
		require.Equal(t, 2, report.Completed)
		f.equalUsage(t, p, [4]int64{})
		done, err = drain(bg, p.Tenant)
		require.NoError(t, err)
		require.False(t, done)
	}
	done, err = drain(bg, p.Tenant)
	require.NoError(t, err)
	require.True(t, done)
	f.disabled.Store(false)
	_, err = f.Get(ctx, p)
	require.ErrorIs(t, err, ErrNotFound)
	require.NoError(t, f.Download(otherCtx, q, other.ID, discard))
	f.equalUsage(t, q, [4]int64{5, 1, 0, 0})
	require.Len(t, f.blob.data, 1)
}

func TestReceiptResolution(t *testing.T) {
	f := newFixture(t)
	ctx, p := f.setup(t, "one")
	b, err := f.Get(ctx, p)
	require.NoError(t, err)
	var request string
	require.NoError(t, f.db.Get(&request, `SELECT request_id::text FROM hosting_bucket_creates
 WHERE tenant_id=$1 AND bucket_id=$2`, p.Tenant, p.Bucket))
	d, _ := entryaccess.RequestDecision(ctx)
	delete(d.Perms, "storage.read")
	ctx = entryaccess.WithDecision(ctx, d)
	_, err = f.Get(ctx, p)
	require.ErrorIs(t, err, ErrForbidden)
	tx := f.db.MustBegin()
	defer tx.Rollback()
	require.NoError(t, f.ReplayTx(ctx, tx, p, request, b.ComponentID, b.PlacementID))
	require.ErrorIs(t, f.ReplayTx(ctx, tx, p, request, uuid.NewString(), b.PlacementID), ErrNotFound)
	require.ErrorIs(t, f.ReplayTx(ctx, tx, p, request, b.ComponentID, uuid.NewString()), ErrNotFound)
	require.ErrorIs(t, f.ReplayTx(ctx, tx, p, uuid.NewString(), b.ComponentID, b.PlacementID), ErrNotFound)
	q := p
	q.Actor, q.Membership = "bob", "member-bob"
	require.ErrorIs(t, f.ReplayTx(login(t.Context(), q, "owner", "pro"), tx, q, request, b.ComponentID, b.PlacementID), ErrNotFound)
	q = p
	q.Environment = uuid.NewString()
	require.ErrorIs(t, f.ReplayTx(ctx, tx, q, request, b.ComponentID, b.PlacementID), ErrNotFound)
	require.Empty(t, f.blob.calls)
}
