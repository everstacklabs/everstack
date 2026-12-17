package usage

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

// queryLog counts statements and the rows each one returned to Go.
type queryLog struct {
	mu         sync.Mutex
	on         bool
	statements int
	maxRows    int64
	sql        []string
}

func (l *queryLog) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.on {
		l.statements++
		l.sql = append(l.sql, strings.Join(strings.Fields(d.SQL), " "))
	}
	return ctx
}

func (l *queryLog) TraceQueryEnd(_ context.Context, _ *pgx.Conn, d pgx.TraceQueryEndData) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.on && strings.HasPrefix(d.CommandTag.String(), "SELECT") {
		l.maxRows = max(l.maxRows, d.CommandTag.RowsAffected())
	}
}

func (l *queryLog) record(run func()) (statements int, maxRows int64) {
	l.mu.Lock()
	l.on, l.statements, l.maxRows, l.sql = true, 0, 0, nil
	l.mu.Unlock()
	run()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.on = false
	return l.statements, l.maxRows
}

// scaleFixture places 4 projects of 30 services, sweeps one minute and then
// copies every entry into 150 earlier one-minute slices that touch end to
// start: about 72,000 entry rows for 120 machines in one month. A sweep that
// started a slice before ending the previous one would count two copies.
func scaleFixture(t *testing.T) (*fixture, time.Time, []projects.Project) {
	t.Helper()
	f := newFixture(t)
	at := time.Date(2027, time.April, 10, 12, 0, 0, 0, time.UTC)
	f.clock(at)
	var list []projects.Project
	for p := range 4 {
		project, err := f.store.Create(t.Context(), "one", "actor", fmt.Sprintf("scale-%d", p), "Scale")
		require.NoError(t, err)
		revision := project.Revision
		for s := range 30 {
			id := fmt.Sprintf("m-%d-%d", p, s)
			f.machine(t, "one", id, at)
			placed, err := f.store.Place(t.Context(), "one", project.ID, project.ProductionID, projects.Placement{
				Revision: revision, Slug: fmt.Sprintf("svc-%d", s), Name: "Service", SandboxID: id})
			require.NoError(t, err)
			revision = placed.Revision
		}
		list = append(list, project)
	}
	f.sweep(t, "one", at.Add(time.Minute))
	f.exec(t, `INSERT INTO hosting_usage_entries(tenant_id,posted_month,usage_month,source_key,binding_id,metric,dimension,
		project_id,environment_id,component_id,placement_id,kind,origin_id,origin_incarnation,sandbox_id,incarnation,
		quantity,quality,slice_start,slice_end)
		SELECT tenant_id,posted_month,usage_month,source_key||'-copy-'||g,binding_id,metric,dimension,
		project_id,environment_id,component_id,placement_id,kind,origin_id,origin_incarnation,sandbox_id,incarnation,
		quantity,quality,slice_start-g*interval '1 minute',slice_end-g*interval '1 minute'
		FROM hosting_usage_entries, generate_series(1,150) g WHERE tenant_id='one'`)
	require.GreaterOrEqual(t, f.count(t, `SELECT count(*) FROM hosting_usage_entries WHERE tenant_id='one'`), int64(50_000))
	// One private machine stays hidden from members.
	f.exec(t, `INSERT INTO sandbox_app_private_machines(tenant_id,sandbox_id,incarnation) VALUES ('one','m-0-0','inc-m-0-0')`)
	return f, at.Add(time.Minute), list
}

// A member's Home read on a tenant with 120 machines and about 72,000
// entry rows must check visibility as a set and keep Go memory bounded by
// the number of services, not the number of slices.
func TestPGMemberHomeReadIsSetBasedAndBounded(t *testing.T) {
	f, cutoff, list := scaleFixture(t)
	log := &queryLog{}
	traced := pgscratch.Reopen(t, f.db, log)
	svc := &apps.Service{DB: traced, AllowVariables: func(ctx context.Context, tenant string) bool {
		return projects.Access(ctx, tenant).Production
	}}
	l := New(traced, f.store.Instances, f.cache, svc)
	ctx, cancel := context.WithTimeout(reader(t, "one", "member"), 5*time.Second)
	defer cancel()
	var home Report
	var err error
	statements, rows := log.record(func() { home, err = l.read(ctx, "one", Query{}, cutoff) })
	require.NoError(t, err)
	require.LessOrEqual(t, statements, 12, "visibility must be one query per page, not one per machine")
	require.LessOrEqual(t, rows, int64(2_000), "facts must be grouped in SQL before they reach Go")
	require.Len(t, home.Projects, 4)
	// Per service: 151 one-minute slices that never overlap.
	const seconds = 151 * 60
	for i, p := range list {
		services := int64(30)
		if i == 0 {
			services-- // the private machine
		}
		var compute int64
		for _, row := range home.Rows {
			if row.ProjectID == p.ID && row.Metric == "compute" {
				var n int64
				_, scanErr := fmt.Sscan(row.Quantity, &n)
				require.NoError(t, scanErr)
				compute += n
			}
			if row.ProjectID == p.ID && row.Metric == "copies.peak" {
				require.Equal(t, "1", row.Quantity, "one machine per service never overlaps itself")
			}
		}
		require.Equal(t, services*seconds, compute, p.ID)
		require.Equal(t, int(services), home.projects[p.ID].peak, "every service runs in the same slices")
	}
	// The owner sees the private service, from the same bounded read.
	owner, err := l.read(reader(t, "one", "owner"), "one", Query{ProjectID: list[0].ID}, cutoff)
	require.NoError(t, err)
	require.Equal(t, 30, owner.projects[list[0].ID].peak)
}

// A visibility read that fails must fail the report, never return smaller
// totals that look complete.
func TestPGFailedVisibilityCheckFailsTheRead(t *testing.T) {
	f := newFixture(t)
	at := time.Date(2027, time.April, 10, 12, 0, 0, 0, time.UTC)
	f.clock(at)
	f.machine(t, "one", "guest", at)
	p, _ := f.place(t, "one", "guest", "alpha")
	f.sweep(t, "one", at.Add(time.Minute))
	svc := &apps.Service{DB: f.db, AllowVariables: func(context.Context, string) bool { return false }}
	l := New(f.db, f.store.Instances, f.cache, svc)
	member := reader(t, "one", "member")
	before, err := l.read(member, "one", Query{ProjectID: p.ID}, at.Add(time.Minute))
	require.NoError(t, err)
	require.Equal(t, "60", metric(t, before, "compute").Quantity)
	f.exec(t, `ALTER TABLE sandbox_app_private_machines RENAME TO sandbox_app_private_machines_unavailable`)
	for _, q := range []Query{{ProjectID: p.ID}, {}} {
		got, err := l.read(member, "one", q, at.Add(time.Minute))
		require.Error(t, err, "a failed machine check must not drop usage silently")
		for _, sentinel := range []error{projects.ErrNotFound, projects.ErrForbidden, projects.ErrInvalid} {
			require.NotErrorIs(t, err, sentinel, "the handler must answer 503, not a client error")
		}
		require.Empty(t, got.Rows)
	}
}

// The peak sweep runs in SQL: services that run one after another peak at
// one copy together, overlapping services add up, ties end before they
// start, and a component filter narrows the project peak.
func TestPGPeaksSweepIntervalsInSQL(t *testing.T) {
	f := newFixture(t)
	at := time.Date(2027, time.April, 10, 12, 0, 0, 0, time.UTC)
	f.clock(at)
	place := func(slug string, machines ...string) (projects.Project, []projects.Placed) {
		p, err := f.store.Create(t.Context(), "one", "actor", slug, slug)
		require.NoError(t, err)
		var placed []projects.Placed
		revision := p.Revision
		for _, id := range machines {
			f.machine(t, "one", id, at)
			got, err := f.store.Place(t.Context(), "one", p.ID, p.ProductionID, projects.Placement{
				Revision: revision, Slug: id, Name: id, SandboxID: id})
			require.NoError(t, err)
			revision = got.Revision
			placed = append(placed, got)
		}
		return p, placed
	}
	sequential, _ := place("sequential", "first", "second", "third")
	overlapping, placed := place("overlapping", "overlap", "peer")
	f.sweep(t, "one", at.Add(time.Minute))
	// Minutes before the cutoff each machine ran.
	for id, span := range map[string][2]int{"first": {3, 2}, "second": {2, 1}, "third": {1, 0}, "overlap": {3, 1}, "peer": {2, 0}} {
		f.exec(t, `UPDATE hosting_usage_entries SET slice_start=$2::timestamptz-$3*interval '1 minute',
			slice_end=$2::timestamptz-$4*interval '1 minute' WHERE tenant_id='one' AND sandbox_id=$1 AND metric='compute'`,
			id, at.Add(time.Minute), span[0], span[1])
	}
	// Only the machines that ran up to the cutoff still run.
	f.exec(t, `DELETE FROM hosting_usage_allocations WHERE tenant_id='one' AND sandbox_id IN ('first','second','overlap')`)
	l := New(f.db, f.store.Instances, f.cache, everyMachine{})
	owner := reader(t, "one", "owner")
	r, err := l.read(owner, "one", Query{}, at.Add(time.Minute))
	require.NoError(t, err)
	require.Equal(t, 1, r.projects[sequential.ID].peak, "back to back services never overlap")
	require.Equal(t, 2, r.projects[overlapping.ID].peak, "overlapping services add up")
	for _, row := range r.Rows {
		if row.Metric == "copies.peak" {
			require.Equal(t, "1", row.Quantity, row.ComponentID)
		}
	}
	peer := placed[1].ComponentID
	narrow, err := l.read(owner, "one", Query{ProjectID: overlapping.ID, ComponentID: peer}, at.Add(time.Minute))
	require.NoError(t, err)
	require.Equal(t, 1, narrow.projects[overlapping.ID].peak)
}
