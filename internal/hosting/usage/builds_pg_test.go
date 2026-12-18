package usage

import (
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestPGBuildObservations(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	at := time.Now().UTC().Add(-time.Minute)
	for _, id := range []string{"origin", "candidate", "replaced"} {
		f.machine(t, "one", id, at)
	}
	f.machine(t, "two", "foreign", at)
	p, placement := f.place(t, "one", "origin", "builds")
	f.exec(t, `INSERT INTO sandbox_apps(sandbox_id,tenant_id,incarnation,run_id,label,port,health_path,keep_running,published,revision,pending_release)
		VALUES('origin','one','inc-origin','run-origin','test-app',3000,'/',true,false,1,'release');
	INSERT INTO sandbox_app_releases(id,app_label,spec,state) VALUES
		('release','test-app','{"build":"PRIVATE","Machines":[{"ID":"origin","Incarnation":"inc-origin"},
		{"ID":"candidate","Incarnation":"inc-candidate"},{"ID":"replaced","Incarnation":"old"},
		{"ID":"foreign","Incarnation":"inc-foreign"}]}','building')`)
	event := func(id string) apps.BuildEvent {
		return apps.BuildEvent{ReleaseEvent: apps.ReleaseEvent{Tenant: "one", Label: "test-app", ReleaseID: "release", Origin: "origin", Placement: placement.PlacementID},
			AttemptID: uuid.NewString(), Machine: id}
	}
	l := f.ledger
	origin := event("origin")
	l.ReleaseQueued(ctx, origin.ReleaseEvent)
	l.ReleaseFinished(ctx, origin.ReleaseEvent, "failed")
	l.BuildFinished(ctx, origin, "succeeded", time.Hour)
	for _, id := range []string{"foreign", "replaced", "missing"} {
		l.BuildStarted(ctx, event(id))
	}
	other := event("origin")
	other.Tenant = "two"
	l.BuildStarted(ctx, other)
	require.Zero(t, f.count(t, `SELECT count(*) FROM hosting_usage_builds`))
	l.BuildStarted(ctx, origin)
	l.BuildStarted(ctx, origin)
	wrong := origin
	wrong.Tenant = "two"
	l.BuildFinished(ctx, wrong, "failed", time.Hour)
	wrong = origin
	wrong.Machine = "candidate"
	l.BuildFinished(ctx, wrong, "succeeded", time.Hour)
	l.BuildFinished(ctx, origin, "invalid", time.Hour)
	l.BuildFinished(ctx, origin, "failed", 12001*time.Microsecond)
	l.BuildFinished(ctx, origin, "succeeded", time.Minute)
	for i := range 2 {
		peer := event("candidate")
		l.BuildStarted(ctx, peer)
		l.BuildFinished(ctx, peer, []string{"succeeded", "canceled"}[i], 1200*time.Millisecond)
	}
	lost := event("candidate")
	l.BuildStarted(ctx, lost)
	failed, _ := l.Counters()
	require.Zero(t, failed)
	require.EqualValues(t, 4, f.count(t, `SELECT count(*) FROM hosting_usage_builds WHERE tenant_id='one'`))
	require.EqualValues(t, 12, f.count(t, `SELECT elapsed_ms FROM hosting_usage_builds WHERE tenant_id='one' AND outcome='failed'`))
	require.Zero(t, f.count(t, `SELECT count(*) FROM hosting_usage_bindings WHERE sandbox_id='candidate'`))
	cutoff := time.Now().UTC().Add(11 * time.Minute)
	for range 2 {
		f.sweep(t, "one", cutoff)
	}
	require.EqualValues(t, 2412, f.total(t, "one", "build"))
	require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM hosting_usage_builds WHERE outcome='incomplete' AND elapsed_ms IS NULL`))
	r, err := l.read(reader(t, "one", "owner"), "one", Query{ProjectID: p.ID}, cutoff)
	require.NoError(t, err)
	require.Contains(t, r.Gaps, "build_incomplete")
	require.Equal(t, "2412", metric(t, r, "build").Quantity)
	if r.Pricing != nil {
		require.Equal(t, "0", *metric(t, r, "build").EstimateMicros)
	}
	l.BuildFinished(ctx, lost, "failed", time.Second)
	f.sweep(t, "one", cutoff.Add(time.Second))
	require.EqualValues(t, 3412, f.total(t, "one", "build"))
	require.EqualValues(t, 0, f.count(t, `SELECT count(*) FROM billing_usage_records`))
}

func TestPGBuildCutByRemoval(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	at := time.Now().UTC().Truncate(time.Second)
	membership := f.clock(at.Add(-time.Minute))
	f.machine(t, "one", "web", at.Add(-2*time.Minute))
	p, placement := f.place(t, "one", "web", "release")
	f.exec(t, `INSERT INTO sandbox_apps(sandbox_id,tenant_id,incarnation,run_id,label,port,health_path,keep_running,published,revision,pending_release)
		VALUES('web','one','inc-web','run-web','app',3000,'/',true,false,1,'r');
	INSERT INTO sandbox_app_releases(id,app_label,spec,state) VALUES
		('r','app','{"Machines":[{"ID":"web","Incarnation":"inc-web"}]}','building')`)
	e := apps.BuildEvent{ReleaseEvent: apps.ReleaseEvent{Tenant: "one", Label: "app", ReleaseID: "r", Placement: placement.PlacementID, Origin: "web"}, AttemptID: uuid.NewString(), Machine: "web"}
	f.ledger.BuildStarted(ctx, e)
	var started time.Time
	require.NoError(t, f.db.Get(&started, `SELECT started_at FROM hosting_usage_builds WHERE tenant_id='one' AND attempt_id=$1`, e.AttemptID))
	membership.at = started.Add(2375 * time.Millisecond)
	_, err := f.store.Remove(ctx, "one", p.ID, p.ProductionID, placement.ComponentID, projects.Removal{Revision: placement.Revision})
	require.NoError(t, err)
	f.ledger.BuildFinished(ctx, e, "failed", 5*time.Second)
	f.sweep(t, "one", started.Add(10*time.Second))
	require.EqualValues(t, 2375, f.total(t, "one", "build"))
}

func TestPGBuildCutoffUsesObservationTimeAndUTC(t *testing.T) {
	f := newFixture(t)
	boundary := time.Date(2028, time.March, 1, 0, 0, 0, 0, time.UTC)
	start := boundary.Add(-time.Minute)
	f.clock(start)
	f.machine(t, "one", "machine", start)
	p, _ := f.place(t, "one", "machine", "build-cutoff")
	f.sweep(t, "one", boundary.Add(-10*time.Second))
	for _, attempt := range []struct{ start, duration, observed time.Duration }{
		{-time.Second, 300 * time.Millisecond, -400 * time.Millisecond},
		{-time.Second, 200 * time.Millisecond, time.Second},                         // late completion
		{-500 * time.Millisecond, 1500 * time.Millisecond, 1200 * time.Millisecond}, // crosses midnight
	} {
		from := boundary.Add(attempt.start)
		f.exec(t, `INSERT INTO hosting_usage_builds(tenant_id,attempt_id,project_id,environment_id,component_id,
			placement_id,kind,release_id,origin_id,origin_incarnation,sandbox_id,incarnation,started_at,ended_at,
			completion_observed_at,elapsed_ms,outcome,verified_end)
			SELECT tenant_id,gen_random_uuid(),project_id,environment_id,component_id,placement_id,'app','r',
				origin_id,origin_incarnation,sandbox_id,incarnation,$1,$2,$3,$4,'failed',true
			FROM hosting_usage_bindings WHERE tenant_id='one' AND valid_until IS NULL`,
			from, from.Add(attempt.duration), boundary.Add(attempt.observed), attempt.duration.Milliseconds())
	}
	for range 2 {
		f.sweep(t, "one", boundary.Add(2*time.Second))
	}
	check := func(posted, used string, want int64) {
		t.Helper()
		require.Equal(t, want, f.count(t, `SELECT sum(quantity) FROM hosting_usage_entries
			WHERE tenant_id='one' AND metric='build' AND project_id=$1 AND posted_month=$2 AND usage_month=$3`,
			p.ID, posted, used))
	}
	check("2028-02-01", "2028-02-01", 300)
	check("2028-03-01", "2028-02-01", 700)
	check("2028-03-01", "2028-03-01", 1000)
	require.EqualValues(t, 2000, f.total(t, "one", "build"))
}
