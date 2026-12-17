package usage

import (
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestPGPurgeRequiresVerifiedImmutableDeletion(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	accounts := pgscratch.New(t, "usage_accounts")
	pgscratch.MustExec(t, accounts, `CREATE SCHEMA IF NOT EXISTS everstack`,
		`CREATE TABLE everstack.managed_instances(id uuid PRIMARY KEY,status text,deleted_at timestamptz)`)
	id, other := uuid.NewString(), uuid.NewString()
	enabled := projects.Instances{id: {}, other: {}}
	f.ledger = New(f.db, enabled, f.cache, nil)
	f.store.Instances = enabled
	start := time.Now().UTC().Add(-time.Minute)
	f.clock(start)
	for _, tenant := range []string{id, other} {
		f.machine(t, tenant, tenant, start)
		f.place(t, tenant, tenant, "project")
		f.sweep(t, tenant, start.Add(time.Second))
		f.exec(t, `INSERT INTO hosting_usage_readings(tenant_id,kind,source_key,generation,sampled_at,quality,processed_at)
			SELECT $1,'network',i::text,'a',now(),'partial',now() FROM generate_series(1,$2::int) i`, tenant, pageSize+1)
	}
	clean := New(f.db, projects.Instances{other: {}}, nil, nil)
	_, err := clean.PurgeDeleted(ctx, accounts, "project")
	require.ErrorIs(t, err, projects.ErrInvalid)
	_, err = clean.PurgeDeleted(ctx, accounts, id)
	require.ErrorIs(t, err, projects.ErrNotFound)
	_, err = accounts.ExecContext(ctx, `INSERT INTO everstack.managed_instances VALUES ($1,'deleting',NULL),($2,'running',NULL)`, id, other)
	require.NoError(t, err)
	_, err = clean.PurgeDeleted(ctx, accounts, id)
	require.ErrorIs(t, err, projects.ErrNotFound)
	_, err = accounts.ExecContext(ctx, `UPDATE everstack.managed_instances SET deleted_at=now() WHERE id=$1`, id)
	require.NoError(t, err)
	_, err = f.ledger.PurgeDeleted(ctx, accounts, id)
	require.ErrorIs(t, err, projects.ErrForbidden)
	done, err := clean.PurgeDeleted(ctx, accounts, id)
	require.NoError(t, err)
	require.False(t, done)
	require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM hosting_usage_readings WHERE tenant_id=$1`, id))
	for range 2 {
		done, err = clean.PurgeDeleted(ctx, accounts, id)
		require.NoError(t, err)
		require.True(t, done)
	}
	for _, suffix := range []string{"readings", "entries", "builds", "allocations", "bindings", "periods"} {
		require.Zero(t, f.count(t, "SELECT count(*) FROM hosting_usage_"+suffix+" WHERE tenant_id=$1", id))
	}
	require.EqualValues(t, 1, f.total(t, other, "compute"))
	require.EqualValues(t, pageSize+1, f.count(t, `SELECT count(*) FROM hosting_usage_readings WHERE tenant_id=$1`, other))
	require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM hosting_price_revisions`))
	require.EqualValues(t, 2, f.count(t, `SELECT count(*) FROM hosting_projects`))
	require.EqualValues(t, 2, f.count(t, `SELECT count(*) FROM sandbox_instances`))
}
