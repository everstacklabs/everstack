package usage

import (
	"context"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	"github.com/everstacklabs/everstack/internal/hosting/pricing"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/access"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func reader(t *testing.T, tenant, role string) context.Context {
	ctx := contextkeys.WithTenantAuthenticated(contextkeys.WithUserID(contextkeys.WithTenantID(t.Context(), tenant), "actor"))
	d := entryaccess.Decision{InstanceID: tenant, OrgID: "shared", UserID: "actor", Role: role, Mode: entryaccess.Enforce, Known: true, Allowed: true, Perms: access.Set{"sandboxes.read": {}, "sandboxes.write": {}}}
	return entryaccess.WithDecision(ctx, d)
}

func metric(t *testing.T, r Report, key string) Row {
	t.Helper()
	for _, v := range r.Rows {
		if v.Metric == key {
			return v
		}
	}
	t.Fatalf("missing metric %s in %#v", key, r.Rows)
	return Row{}
}

type fixture struct {
	db     *sqlx.DB
	ledger *Ledger
	store  *projects.Store
	cache  *pricing.Cache
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db := migratedpg.New(t, "hosting_usage")
	cache := pricing.NewCache(db)
	require.NoError(t, cache.Reload(t.Context()))
	instances := projects.Instances{"one": {}, "two": {}}
	ledger := New(db, instances, cache, func(context.Context, string, string) bool { return true })
	return &fixture{db, ledger, &projects.Store{DB: db, Instances: instances, Membership: []projects.MembershipHook{ledger}}, cache}
}

func (f *fixture) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	_, err := f.db.ExecContext(t.Context(), q, args...)
	require.NoError(t, err)
}

func (f *fixture) count(t *testing.T, q string, args ...any) int64 {
	t.Helper()
	var n int64
	require.NoError(t, f.db.GetContext(t.Context(), &n, q, args...))
	return n
}

func (f *fixture) sweep(t *testing.T, tenant string, at time.Time) {
	t.Helper()
	won, _, err := f.ledger.sweep(t.Context(), tenant, at)
	require.NoError(t, err)
	require.True(t, won)
}

const terms = `{"version":1,"tier":"basic","pricing":{"enabled":true,"currency":"USD","cpu_per_hour_usd":0.0504,"memory_gb_per_hour_usd":0.0162}}`

func (f *fixture) machine(t *testing.T, tenant, id string, start time.Time) {
	t.Helper()
	f.exec(t, `INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,lifecycle_state,
		workspace_incarnation,workspace_run_id,billing_started_at,billing_terms,config)
		VALUES($1::text,$1::text,'legacy',$2,'firecracker','test','running','inc-'||$1,'run-'||$1,$3,$4::jsonb,
		'{"cpu_limit":1,"memory_mb":1024,"disk_mb":10240,"env_vars":{"TOKEN":"PRIVATE"}}')`, id, tenant, start, terms)
}

func (f *fixture) place(t *testing.T, tenant, id, slug string) (projects.Project, projects.Placed) {
	t.Helper()
	p, err := f.store.Create(t.Context(), tenant, "actor", slug, slug)
	require.NoError(t, err)
	placed, err := f.store.Place(t.Context(), tenant, p.ID, p.ProductionID, projects.Placement{Revision: 1, Slug: "main", Name: "Main", SandboxID: id})
	require.NoError(t, err)
	return p, placed
}

func TestPGMembershipAndMeter(t *testing.T) {
	f := newFixture(t)
	start := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	f.machine(t, "one", "guest", start)
	p, placed := f.place(t, "one", "guest", "alpha")
	failed, _ := f.ledger.Counters()
	require.Zero(t, failed)
	var from time.Time
	require.NoError(t, f.db.Get(&from, `SELECT valid_from FROM hosting_usage_bindings WHERE tenant_id='one' AND placement_id=$1`, placed.PlacementID))
	require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM hosting_usage_allocations WHERE tenant_id='one' AND meter_tenant_id='legacy'`))
	at := from.Add(1200 * time.Millisecond)
	f.sweep(t, "one", at)
	f.sweep(t, "one", at)
	require.Equal(t, startedSeconds(start, at)-startedSeconds(start, from), f.count(t, `SELECT sum(quantity) FROM hosting_usage_entries WHERE tenant_id='one' AND metric='compute' AND project_id=$1`, p.ID))
	require.EqualValues(t, 4, f.count(t, `SELECT count(*) FROM hosting_usage_entries WHERE tenant_id='one'`))
	require.EqualValues(t, 0, f.count(t, `SELECT count(*) FROM sandbox_usage_records`))
	require.EqualValues(t, 0, f.count(t, `SELECT count(*) FROM billing_usage_records`))
	f.db.SetMaxOpenConns(1)
	l := New(f.db, f.store.Instances, f.cache, func(ctx context.Context, tenant, id string) bool {
		return f.count(t, `SELECT count(*) FROM sandbox_instances WHERE id=$1 AND instance_id=$2`, id, tenant) == 1
	})
	ctx, cancel := context.WithTimeout(reader(t, "one", "member"), 2*time.Second)
	defer cancel()
	r, err := l.read(ctx, "one", Query{ProjectID: p.ID}, at)
	require.NoError(t, err)
	require.Equal(t, "small", metric(t, r, "compute").Dimension)
	require.Equal(t, "1", metric(t, r, "copies.current").Quantity)
	require.Equal(t, "1", metric(t, r, "copies.peak").Quantity)
	if r.Pricing != nil {
		require.NotNil(t, metric(t, r, "compute").EstimateMicros)
		require.Equal(t, "estimated", metric(t, r, "compute.sandbox_charge").Quality)
	}
	require.Equal(t, []string{p.ID}, r.Projects)
	require.Equal(t, at.UTC(), *r.AsOf)
	_, err = l.read(ctx, "two", Query{ProjectID: p.ID}, at)
	require.ErrorIs(t, err, projects.ErrForbidden)
	_, err = l.read(reader(t, "two", "member"), "two", Query{ProjectID: p.ID}, at)
	require.ErrorIs(t, err, projects.ErrNotFound)
}

// The ledger is the filter every writer consults before any statement.
func TestLedgerObservesOnlyListedTenants(t *testing.T) {
	l := New(&sqlx.DB{}, projects.Instances{"one": {}}, nil, nil)
	require.True(t, l.ObservesTenant("one"))
	require.False(t, l.ObservesTenant("two"))
	require.False(t, (*Ledger)(nil).ObservesTenant("one"))
	require.False(t, New(nil, projects.Instances{"one": {}}, nil, nil).ObservesTenant("one"))
	var _ projects.TenantHook = l
}
