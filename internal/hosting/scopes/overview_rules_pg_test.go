package scopes

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

// minuteAt writes one request minute for A's web placement at an exact
// minute, as the recorder does.
func (e *overviewEnv) minuteAt(tenant string, minute time.Time, n, failed int) {
	e.exec(`INSERT INTO hosting_request_minutes(tenant_id,placement_id,minute,replica_id,requests,failed_requests,histogram)
 SELECT h.tenant_id,h.placement_id,$2,gen_random_uuid(),$3,$4,'{}'
 FROM hosting_placements h WHERE h.tenant_id=$1 AND h.kind='app' AND h.environment_id=$5`,
		tenant, minute.UTC(), n, failed, "prod-"+tenant[:4])
}

func (e *overviewEnv) releaseLiveAt(tenant string, at time.Time) {
	e.exec(`UPDATE sandbox_app_releases SET created_at=$2::timestamptz-interval '1 minute',live_at=$2 WHERE id=$1`,
		"rel-"+tenant[:4], at.UTC())
}

// Finding 1: a release with no requests yet never inherits the failures of
// the release before it, even when both share a 15 minute series bucket.
func TestOverviewZeroTrafficReleaseInheritsNothing(t *testing.T) {
	e := newOverviewEnv(t, true)
	bucket := time.Now().UTC().Truncate(seriesBucket).Add(-2 * seriesBucket)
	e.minuteAt(e.a, bucket.Add(2*time.Minute), 500, 500)           // the old release, failing
	e.releaseLiveAt(e.a, bucket.Add(7*time.Minute+30*time.Second)) // the fix, no traffic yet
	require.NoError(t, e.svc.Rollup(context.Background(), e.a))
	var inBucket int
	require.NoError(t, e.db.Get(&inBucket, `SELECT count(*) FROM hosting_resource_series WHERE tenant_id=$1 AND bucket=$2`, e.a, bucket))
	require.NotZero(t, inBucket, "the series holds the bucket the release starts inside")

	web := cardFor(e.overview(e.ownerA), "app", "web")
	require.Equal(t, "", web.Rule, "the fix is not failing")
	require.NotEqual(t, GroupNeedsYou, web.Group)
	require.Nil(t, web.SinceRelease)

	// The minute the release went live inside straddles both releases: it
	// is not counted for the new one either.
	e.minuteAt(e.a, bucket.Add(7*time.Minute), 100, 100)
	require.Equal(t, "", cardFor(e.overview(e.ownerA), "app", "web").Rule)
}

func cardIn(o Overview, kind, name, environment string) *Card {
	for i := range o.Cards {
		c := &o.Cards[i]
		if c.Thing.Kind == kind && c.Thing.Name == name && c.Thing.Environment == environment {
			return c
		}
	}
	return nil
}

// Finding 2: a component placed in two environments keeps their changes
// apart. A release in the preview never marks the Production card.
func TestOverviewChangedPerEnvironment(t *testing.T) {
	e := newOverviewEnv(t, true)
	x := e.a[:4]
	e.env(e.a, "p-"+x, "pv-"+x, "feature", "preview")
	e.machine("pv-o-"+x, e.a)
	e.place(e.a, "p-"+x, "pv-"+x, "web-"+x, "app", "pv-o-"+x)
	e.exec(`INSERT INTO hosting_user_visits(tenant_id,platform_user_id,seen_at,previous_seen_at)
 VALUES($1,$2,now(),now()-interval '1 hour')`, e.a, e.person)
	record := func(environment, action, variable string) {
		e.exec(`INSERT INTO hosting_activity(tenant_id,project_id,environment_id,placement_id,occurred_at,actor_id,action,
 component_id,component_name,resource_kind,sandbox_id,incarnation,service_id,release_id,variable_name)
 SELECT h.tenant_id,h.project_id,h.environment_id,h.placement_id,clock_timestamp(),$3,$2,h.component_id,'web','app',
  h.sandbox_id,h.incarnation,NULL,CASE WHEN $2='release_served' THEN 'rel-pv' END,NULLIF($5,'')
 FROM hosting_placements h WHERE h.tenant_id=$1 AND h.environment_id=$4`, e.a, action, e.person, environment, variable)
	}
	record("pv-"+x, "release_served", "")
	o := e.overview(e.ownerA)
	prod := cardIn(o, "app", "web", "production")
	require.NotNil(t, prod)
	require.Equal(t, GroupQuiet, prod.Group, "the preview's release is not Production's change")
	require.NotEqual(t, RuleShipped, prod.Rule)
	require.Equal(t, "rel-"+x, prod.Release.ID, "Production links its own release")
	preview := cardIn(o, "sandbox", "web", "feature")
	require.NotNil(t, preview)
	require.Equal(t, GroupChanged, preview.Group)

	// A newer event that is not a change never hides a real one.
	record("prod-"+x, "variable_changed", "SMTP_HOST")
	record("prod-"+x, "resource_removed", "")
	prod = cardIn(e.overview(e.ownerA), "app", "web", "production")
	require.Equal(t, RuleVariableChanged, prod.Rule)
	require.Equal(t, "SMTP_HOST", prod.Variable)
}

// Finding 4: R1 leaves only after 60 minutes under 2%, never while the
// running ratio dips under it in the first hour.
func TestOverviewFailingLeavesAfterAnHourUnder(t *testing.T) {
	e := newOverviewEnv(t, true)
	now := time.Now().UTC().Truncate(time.Minute)
	e.releaseLiveAt(e.a, now.Add(-30*time.Minute))
	e.minuteAt(e.a, now.Add(-25*time.Minute), 100, 30) // fires: 30 of 100
	for m := 20; m >= 1; m-- {
		e.minuteAt(e.a, now.Add(-time.Duration(m)*time.Minute), 100, 0)
	}
	web := cardFor(e.overview(e.ownerA), "app", "web")
	require.Equal(t, RuleFailing, web.Rule, "30 of 2,100 is under 2%%, but not for an hour yet")
	require.Equal(t, GroupNeedsYou, web.Group)
	require.Equal(t, &Requests{Requests: 2100, Failed: 30}, web.SinceRelease)

	// The last bad minute an hour and more ago: it has left.
	e.exec(`DELETE FROM hosting_request_minutes WHERE tenant_id=$1`, e.a)
	e.releaseLiveAt(e.a, now.Add(-100*time.Minute))
	e.minuteAt(e.a, now.Add(-95*time.Minute), 100, 30)
	for m := 61; m >= 1; m -= 10 {
		e.minuteAt(e.a, now.Add(-time.Duration(m)*time.Minute), 100, 0)
	}
	require.Equal(t, "", cardFor(e.overview(e.ownerA), "app", "web").Rule)

	// Under the floor it never fired, whatever the ratio.
	e.exec(`DELETE FROM hosting_request_minutes WHERE tenant_id=$1`, e.a)
	e.releaseLiveAt(e.a, now.Add(-30*time.Minute))
	e.minuteAt(e.a, now.Add(-10*time.Minute), 19, 19)
	require.Equal(t, "", cardFor(e.overview(e.ownerA), "app", "web").Rule)
}

type statementLog struct {
	mu  sync.Mutex
	sql []string
}

func (l *statementLog) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sql = append(l.sql, strings.Join(strings.Fields(d.SQL), " "))
	return ctx
}

func (l *statementLog) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (l *statementLog) take() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.sql
	l.sql = nil
	return out
}

// Finding 5: the nav badge is a bounded read. It never reads activity,
// visits or names, and reads traffic only when R1 orders the page.
func TestNavCountsIsBounded(t *testing.T) {
	for _, live := range []bool{false, true} {
		e := newOverviewEnv(t, live)
		e.requests(e.a, 2*time.Minute, 100, 50)
		log := &statementLog{}
		traced := pgscratch.Reopen(t, e.db, log)
		store := &projects.Store{Instances: e.pf.Store.Instances, Accounts: e.pf.Store.Accounts, DB: traced, Products: e.pf.Store.Products}
		svc := New(traced, e.pf.Instances, store)
		svc.EnableDeployments(projects.Instances{e.a: {}, e.b: {}}, live)
		ctx := WithBucketCell(e.ownerA, e.cell)
		log.take()
		nav, err := svc.NavCounts(ctx, e.a, e.person)
		require.NoError(t, err)
		statements := log.take()
		for _, q := range statements {
			for _, table := range []string{"hosting_activity", "hosting_user_visits", "sandbox_app_previews", "sandbox_app_targets t WHERE t.release_id=live.id"} {
				require.NotContains(t, q, table, "live=%v", live)
			}
			if !live {
				for _, table := range []string{"hosting_request_minutes", "hosting_resource_series", "LEFT JOIN sandbox_app_releases live", ") latest ON true", "sandbox_app_private_machines"} {
					require.NotContains(t, q, table, "shadow counts read no release, traffic or private check")
				}
			}
		}
		// One snapshot of things (begin, the project count, four machine and
		// service parts, one per product source, commit); only while R1 is
		// live, the private check and the two traffic reads R1 needs.
		bound := 8
		if live {
			bound += 3
		}
		require.LessOrEqual(t, len(statements), bound, "live=%v: %v", live, statements)
		_, err = svc.Overview(ctx, e.a, e.person)
		require.NoError(t, err)
		entry := log.take()
		t.Logf("live=%v: nav %d statements, entry %d", live, len(statements), len(entry))
		require.Less(t, len(statements), len(entry))
		// The counts are the entry's own.
		want := 0
		if live {
			want = 1
		}
		require.Equal(t, want, nav.NeedsYou)
		require.Equal(t, want, nav.Items["projects"].NeedsYou)
	}
}

type allMachines bool

func (a allMachines) AllMachines(context.Context, string) bool { return bool(a) }

// N7: an app outside any project on a private machine. A caller without the
// private right sees what master's inventory gives (name, kind, status) and
// nothing of its releases, author, traffic or pictures.
func TestOverviewPrivateLoneApp(t *testing.T) {
	e := newOverviewEnv(t, true)
	x := e.a[:4]
	e.machine("pa-"+x, e.a)
	e.exec(`UPDATE sandbox_instances SET name='quiet-app',labels='{"framework":"next"}' WHERE id=$1`, "pa-"+x)
	e.app("pa-"+x, e.a, "plabel-"+x)
	e.release("prel-"+x, "plabel-"+x)
	e.promote("plabel-"+x, "prel-"+x, "pa-"+x)
	e.exec(`UPDATE sandbox_app_releases SET created_by=$2 WHERE id=$1`, "prel-"+x, e.person)
	e.exec(`INSERT INTO sandbox_app_releases(id,app_label,spec,state,created_at,finished_at,created_by)
 VALUES($1,$2,'{}','failed',now(),now(),$3)`, "pbad-"+x, "plabel-"+x, e.person)
	e.marker("pa-"+x, e.a)
	ctx := WithBucketCell(e.ownerA, e.cell)

	for name, machines := range map[string]Machines{"unset": nil, "viewer": allMachines(false)} {
		e.svc.SetMachines(machines)
		o := e.overview(ctx)
		app := cardFor(o, "app", "quiet-app")
		require.NotNil(t, app, name)
		got := *app
		got.nav, got.onset = "", time.Time{}
		require.Equal(t, Card{Group: GroupQuiet, Status: "running", Restricted: true,
			Thing: ThingRef{Kind: "app", ID: "pa-" + x, Name: "quiet-app"}}, got, name)
		raw, err := json.Marshal(app)
		require.NoError(t, err)
		for _, secret := range []string{"prel-", "pbad-", "release", "next", "at", "actor", "last_hour", "day", "copies"} {
			require.NotContains(t, string(raw), `"`+secret, "%s: %s", name, raw)
		}
		nav, err := e.svc.NavCounts(ctx, e.a, e.person)
		require.NoError(t, err)
		require.Zero(t, nav.NeedsYou, name)
	}

	// With the private right the card says what failed, as for any app.
	e.svc.SetMachines(allMachines(true))
	app := cardFor(e.overview(ctx), "app", "quiet-app")
	require.Equal(t, RuleReleaseFailed, app.Rule)
	require.Equal(t, "pbad-"+x, app.Release.ID)
	require.Equal(t, GroupNeedsYou, app.Group)
	nav, err := e.svc.NavCounts(ctx, e.a, e.person)
	require.NoError(t, err)
	require.Equal(t, 1, nav.NeedsYou)
}

// With the project and thing pages on, a placed app's card names its
// environment by id, beside the name it always had. A hidden machine's card
// is the one it was with them off: no id, no environment, no project.
func TestOverviewPrivateLoneAppWithPages(t *testing.T) {
	e := newOverviewEnv(t, true)
	x := e.a[:4]
	e.machine("pa-"+x, e.a)
	e.exec(`UPDATE sandbox_instances SET name='quiet-app',labels='{"framework":"next"}' WHERE id=$1`, "pa-"+x)
	e.app("pa-"+x, e.a, "plabel-"+x)
	e.release("prel-"+x, "plabel-"+x)
	e.promote("plabel-"+x, "prel-"+x, "pa-"+x)
	e.marker("pa-"+x, e.a)
	ctx := WithBucketCell(e.ownerA, e.cell)

	for name, machines := range map[string]Machines{"unset": nil, "viewer": allMachines(false)} {
		e.svc.SetMachines(machines)
		read := func(pages projects.Instances) (hidden, placed string) {
			e.svc.EnablePages(pages)
			o := e.overview(ctx)
			for thing, out := range map[string]*string{"quiet-app": &hidden, "web": &placed} {
				card := cardFor(o, "app", thing)
				require.NotNil(t, card, "%s: %s", name, thing)
				raw, err := json.Marshal(card)
				require.NoError(t, err)
				*out = string(raw)
			}
			return hidden, placed
		}
		hiddenOff, placedOff := read(nil)
		hiddenOn, placedOn := read(projects.Instances{e.a: {}})
		require.NotContains(t, placedOff, `"environment_id"`, name)
		require.Contains(t, placedOn, `"environment_id":"prod-`+x+`"`, name)
		require.Equal(t, hiddenOff, hiddenOn, name)
		require.Contains(t, hiddenOn, `"restricted":true`, name)
		require.NotContains(t, hiddenOn, `"environment`, name)
		require.NotContains(t, hiddenOn, `"project"`, name)
	}
}

// RL1 (plan R5): a placed app whose serving release has a copy on a private
// machine shows no copy count to a caller without the private right.
func TestOverviewPrivatePoolHidesCopies(t *testing.T) {
	e := newOverviewEnv(t, true)
	x := e.a[:4]
	ctx := WithBucketCell(e.ownerA, e.cell)
	copies := func(machines Machines) int {
		e.svc.SetMachines(machines)
		web := cardFor(e.overview(ctx), "app", "web")
		require.NotNil(t, web)
		return web.Copies
	}
	// rel-x serves on o-x and its replica r-x: two copies, none private.
	require.Equal(t, 2, copies(allMachines(false)))

	e.marker("r-"+x, e.a)
	for name, machines := range map[string]Machines{"unset": nil, "viewer": allMachines(false)} {
		require.Zero(t, copies(machines), name)
		raw, err := json.Marshal(cardFor(e.overview(ctx), "app", "web"))
		require.NoError(t, err)
		require.NotContains(t, string(raw), `"copies"`, name)
	}
	require.Equal(t, 2, copies(allMachines(true)), "the private right sees the pool")

	// Another instance's private marker never touches this card.
	e.exec(`DELETE FROM sandbox_app_private_machines WHERE sandbox_id=$1`, "r-"+x)
	e.marker("r-"+e.b[:4], e.b)
	require.Equal(t, 2, copies(allMachines(false)))
}
