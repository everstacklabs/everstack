package usage

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/stretchr/testify/require"
)

func TestPGVisibleSnapshotsAndParentIsolation(t *testing.T) {
	f := newFixture(t)
	at := time.Date(2027, time.February, 10, 12, 0, 0, 0, time.UTC)
	f.clock(at)
	for _, id := range []string{"public", "secret"} {
		f.machine(t, "one", id, at)
	}
	f.machine(t, "two", "foreign", at)
	p, public := f.place(t, "one", "public", "shared")
	other, foreign := f.place(t, "two", "foreign", "shared")
	private, err := f.store.Place(t.Context(), "one", p.ID, p.ProductionID, projects.Placement{
		Revision: public.Revision, Slug: "private", Name: "Private", SandboxID: "secret"})
	require.NoError(t, err)
	f.exec(t, `INSERT INTO sandbox_app_private_machines(sandbox_id,incarnation,tenant_id) VALUES('secret','inc-secret','one')`)
	// Exercise the existing protected-machine predicate with the same raw
	// meter alias, organization, project slug and a single DB connection.
	f.db.SetMaxOpenConns(1)
	svc := &apps.Service{DB: f.db, AllowVariables: func(ctx context.Context, tenant string) bool { return projects.Access(ctx, tenant).Production }}
	l := New(f.db, f.store.Instances, f.cache, svc.CanAccessMachine)
	cutoff := at.Add(time.Minute)
	for _, id := range []string{"one", "two"} {
		f.sweep(t, id, cutoff)
	}
	query := Query{ProjectID: p.ID}
	member := reader(t, "one", "member")
	owner := reader(t, "one", "owner")
	read := func(ctx context.Context, q Query) Report {
		t.Helper()
		r, err := l.read(ctx, "one", q, cutoff)
		require.NoError(t, err)
		return r
	}
	before, home := read(member, query), read(member, Query{})
	require.Equal(t, "60", metric(t, before, "compute").Quantity)
	require.Equal(t, []string{p.ID}, home.Projects)
	require.Equal(t, before, home)
	require.Equal(t, before, read(member, Query{ProjectID: p.ID, EnvironmentID: p.ProductionID, ComponentID: public.ComponentID}))
	encoded, err := json.Marshal(before)
	require.NoError(t, err)
	for _, s := range []string{private.ComponentID, foreign.ComponentID, "legacy", "PRIVATE", "inc-secret", "inc-public", "foreign"} {
		require.NotContains(t, string(encoded), s)
	}
	// A change restricted to other principals cannot move the visible page
	// boundary, choices, prices or revision input.
	f.exec(t, `UPDATE hosting_usage_entries SET quantity=quantity+100000
		WHERE tenant_id='one' AND component_id=$1`, private.ComponentID)
	f.exec(t, `UPDATE hosting_usage_entries SET quantity=quantity+200000
		WHERE tenant_id='two' AND component_id=$1`, foreign.ComponentID)
	f.exec(t, `UPDATE hosting_usage_entries SET slice_start=slice_start-interval '2 hours'
		WHERE tenant_id='one' AND component_id=$1`, private.ComponentID)
	f.exec(t, `INSERT INTO hosting_usage_periods(tenant_id,month,started_at,through,closed_at,gaps)
		VALUES ('one','2027-01-01','2027-01-01 00:00Z','2027-01-01 00:00Z',now(),ARRAY['unobserved'])`)
	require.Equal(t, before, read(member, query))
	require.Equal(t, home, read(member, Query{}))
	admin := read(owner, Query{ProjectID: p.ID, ComponentID: private.ComponentID})
	require.Equal(t, "100060", metric(t, admin, "compute").Quantity)
	for _, q := range []Query{
		{ProjectID: p.ID, ComponentID: private.ComponentID}, {ProjectID: p.ID, ComponentID: foreign.ComponentID},
		{ProjectID: p.ID, EnvironmentID: other.ProductionID}, {ProjectID: other.ID},
		{ProjectID: p.ID, ComponentID: "absent"}, {ProjectID: "absent"},
	} {
		got, err := l.read(member, "one", q, cutoff)
		require.ErrorIs(t, err, projects.ErrNotFound)
		require.Empty(t, got)
	}
	for _, q := range []Query{{Month: "bad"}, {Month: "2027-13"}, {Month: "2030-01"}, {ComponentID: "unscoped"}, {ProjectID: "a\nb"}} {
		_, err := l.read(member, "one", q, cutoff)
		require.ErrorIs(t, err, projects.ErrInvalid)
	}
	for _, bad := range []context.Context{t.Context(), reader(t, "two", "owner"), contextkeys.WithAPIKeyID(member, "key")} {
		_, err := l.Read(bad, "one", query)
		require.ErrorIs(t, err, projects.ErrForbidden)
	}
	_, err = New(f.db, f.store.Instances, nil, nil).Read(member, "one", query)
	require.ErrorIs(t, err, projects.ErrForbidden)
	unrecorded := read(member, Query{ProjectID: p.ID, Month: "2027-01"})
	require.Empty(t, unrecorded.Rows)
	require.Nil(t, unrecorded.AsOf)
	require.Contains(t, unrecorded.Gaps, "unobserved")
}
