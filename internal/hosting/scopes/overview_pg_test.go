package scopes

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/producttest"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/stretchr/testify/require"
)

type overviewEnv struct {
	*resolveEnv
	person string
}

// Each instance has the resolve fixture's shop (app web with a replica,
// database db, site landing) plus a lone stopped sandbox, and A also a
// bucket. A's web has failing requests since its release.
func newOverviewEnv(t *testing.T, live bool) *overviewEnv {
	e := &overviewEnv{resolveEnv: newResolveEnv(t)}
	e.person = e.pf.Platform.UserID.String()
	e.svc.EnableDeployments(projects.Instances{e.a: {}, e.b: {}}, live)
	// The serving releases went live half an hour ago.
	e.exec(`UPDATE sandbox_app_releases SET created_at=now()-interval '31 minutes',live_at=now()-interval '30 minutes'`)
	for _, tenant := range []string{e.a, e.b} {
		x := tenant[:4]
		e.machine("lone-"+x, tenant)
		e.exec(`UPDATE sandbox_instances SET name=$2,lifecycle_state='stopped' WHERE id=$1`, "lone-"+x, "lone-"+x)
		// The placed site is a real site row, as the Sites server keeps it.
		e.exec(`WITH s AS (INSERT INTO sites(tenant_id,slug) VALUES($1::text::uuid,$2) RETURNING id,created_at)
 UPDATE hosting_product_placements p SET resource_id=s.id,resource_created_at=s.created_at FROM s
 WHERE p.tenant_id=$1::text AND p.kind='site'`, tenant, "landing-"+x)
	}
	return e
}

// requests writes request minutes for A's web placement, as the recorder
// does, at minute offsets before now.
func (e *overviewEnv) requests(tenant string, ago time.Duration, n, failed int) {
	e.exec(`INSERT INTO hosting_request_minutes(tenant_id,placement_id,minute,replica_id,requests,failed_requests,histogram)
 SELECT h.tenant_id,h.placement_id,date_trunc('minute',now()-make_interval(secs=>$2)),gen_random_uuid(),$3,$4,'{}'
 FROM hosting_placements h WHERE h.tenant_id=$1 AND h.kind='app'`, tenant, ago.Seconds(), n, failed)
}

func (e *overviewEnv) overview(ctx context.Context) Overview {
	e.t.Helper()
	o, err := e.svc.Overview(ctx, e.a, e.person)
	require.NoError(e.t, err)
	return o
}

func cardFor(o Overview, kind, name string) *Card {
	for i := range o.Cards {
		if o.Cards[i].Thing.Kind == kind && o.Cards[i].Thing.Name == name {
			return &o.Cards[i]
		}
	}
	return nil
}

func TestVisitMovesOnlyAfterAGap(t *testing.T) {
	e := newOverviewEnv(t, false)
	first, err := e.svc.Visit(e.ownerA, e.a, e.person)
	require.NoError(t, err)
	require.Nil(t, first, "a first visit has no last visit")
	again, err := e.svc.Visit(e.ownerA, e.a, e.person)
	require.NoError(t, err)
	require.Nil(t, again, "opening again within 30 minutes keeps the visit")

	e.exec(`UPDATE hosting_user_visits SET seen_at=now()-interval '2 hours' WHERE tenant_id=$1`, e.a)
	later, err := e.svc.Visit(e.ownerA, e.a, e.person)
	require.NoError(t, err)
	require.NotNil(t, later)
	require.WithinDuration(t, time.Now().Add(-2*time.Hour), *later, time.Minute)
	stored, err := e.svc.lastVisit(e.ownerA, e.a, e.person)
	require.NoError(t, err)
	require.Equal(t, later.UTC(), stored.UTC())

	// Another person and another instance keep their own visits.
	other, err := e.svc.lastVisit(e.ownerA, e.a, "someone-else")
	require.NoError(t, err)
	require.Nil(t, other)
	b, err := e.svc.lastVisit(e.ownerB, e.b, e.person)
	require.NoError(t, err)
	require.Nil(t, b)

	// Outside the scopes set nothing is recorded.
	off := New(e.db, projects.Instances{e.b: {}}, e.pf.Store)
	_, err = off.Visit(e.ownerA, e.a, e.person)
	require.ErrorIs(t, err, ErrNotFound)
}

func TestOverviewGroupsAndShadow(t *testing.T) {
	e := newOverviewEnv(t, false)
	x := e.a[:4]
	e.requests(e.a, 5*time.Minute, 100, 40)
	e.requests(e.a, 3*time.Minute, 100, 0)
	e.requests(e.a, 45*time.Minute, 500, 500) // before the release: not counted for it
	e.exec(`UPDATE sandbox_instances SET labels=COALESCE(labels,'{}'::jsonb)||'{"framework":"next"}'
 WHERE id IN (SELECT sandbox_id FROM hosting_placements WHERE tenant_id=$1 AND kind='app')`, e.a)

	// Shadow: the failing release sits under Changed with its facts.
	o := e.overview(e.ownerA)
	require.Nil(t, o.LastVisit)
	require.WithinDuration(t, time.Now().Add(-window), o.Since, time.Minute)
	web := cardFor(o, "app", "web")
	require.NotNil(t, web)
	require.Equal(t, GroupChanged, web.Group)
	require.Equal(t, RuleFailing, web.Rule)
	require.Equal(t, &Requests{Requests: 200, Failed: 40}, web.SinceRelease)
	require.Equal(t, &Requests{Requests: 700, Failed: 540}, web.LastHour)
	require.Equal(t, "rel-"+x, web.Release.ID)
	require.Equal(t, "next", web.Thing.Framework, "the framework label picks the logo")
	require.False(t, web.New)

	lone := cardFor(o, "sandbox", "lone-"+x)
	require.NotNil(t, lone)
	require.True(t, lone.Asleep)
	require.Equal(t, GroupChanged, lone.Group, "created since the window began")
	require.Equal(t, RuleCreated, lone.Rule)
	db := cardFor(o, "postgres", "db")
	require.NotNil(t, db)
	require.Equal(t, GroupQuiet, db.Group)
	require.Equal(t, "shop", db.Thing.Project.Slug)

	// Live: R1 orders the page. New only after a previous visit.
	e.svc.EnableDeployments(projects.Instances{e.a: {}}, true)
	o = e.overview(e.ownerA)
	web = cardFor(o, "app", "web")
	require.Equal(t, GroupNeedsYou, web.Group)
	require.False(t, web.New)
	require.Equal(t, GroupNeedsYou, o.Cards[0].Group, "Needs you comes first")
	e.exec(`INSERT INTO hosting_user_visits(tenant_id,platform_user_id,seen_at,previous_seen_at)
 VALUES($1,$2,now(),now()-interval '3 hours')`, e.a, e.person)
	o = e.overview(e.ownerA)
	web = cardFor(o, "app", "web")
	require.True(t, web.New, "the release went live after the last visit")
	require.NotNil(t, o.LastVisit)
	require.False(t, cardFor(o, "sandbox", "lone-"+x).New, "no New tag under Changed")

	// Below the floor the rule does not fire.
	e.exec(`DELETE FROM hosting_request_minutes WHERE tenant_id=$1`, e.a)
	e.requests(e.a, 5*time.Minute, 1000, 19)
	require.Equal(t, "", cardFor(e.overview(e.ownerA), "app", "web").Rule)

	// The newest release failed while the old one serves.
	e.exec(`INSERT INTO sandbox_app_releases(id,app_label,spec,state,created_at,finished_at)
 VALUES('bad-'||$1,'label-'||$1,'{}','failed',now(),now())`, x)
	web = cardFor(e.overview(e.ownerA), "app", "web")
	require.Equal(t, RuleReleaseFailed, web.Rule)
	require.Equal(t, "bad-"+x, web.Release.ID)
	require.Equal(t, GroupNeedsYou, web.Group)
}

func TestOverviewChangedFromActivity(t *testing.T) {
	e := newOverviewEnv(t, true)
	x := e.a[:4]
	e.exec(`INSERT INTO hosting_user_visits(tenant_id,platform_user_id,seen_at,previous_seen_at)
 VALUES($1,$2,now(),now()-interval '1 hour')`, e.a, e.person)
	add := func(action, variable string, ago string) {
		e.exec(`INSERT INTO hosting_activity(tenant_id,project_id,environment_id,placement_id,occurred_at,actor_id,action,
 component_id,component_name,resource_kind,sandbox_id,incarnation,service_id,release_id,variable_name)
 SELECT h.tenant_id,h.project_id,h.environment_id,h.placement_id,now()-$3::interval,$4,$2,h.component_id,'web','app',
  h.sandbox_id,h.incarnation,NULL,CASE WHEN $2='release_served' THEN 'rel-'||$5 END,NULLIF($6,'')
 FROM hosting_placements h WHERE h.tenant_id=$1 AND h.kind='app'`, e.a, action, ago, e.person, x, variable)
	}
	add("release_served", "", "2 hours")
	add("variable_changed", "SMTP_HOST", "0 seconds")
	web := cardFor(e.overview(e.ownerA), "app", "web")
	require.Equal(t, GroupChanged, web.Group)
	require.Equal(t, RuleVariableChanged, web.Rule)
	require.Equal(t, "SMTP_HOST", web.Variable)
	require.False(t, web.New, "no New tag under Changed")

	// Without sandboxes.write the variable change is not shown at all.
	member := producttest.Restrict(t, e.ownerA, "member", "sandboxes.write")
	o, err := e.svc.Overview(member, e.a, e.person)
	require.NoError(t, err)
	raw, err := json.Marshal(o)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "SMTP_HOST")
	require.Equal(t, GroupQuiet, cardFor(o, "app", "web").Group, "the release was served before the last visit")

	// Zero retention hides activity, as the environment overview does.
	o, err = e.svc.Overview(retention.WithPolicy(e.ownerA, true), e.a, e.person)
	require.NoError(t, err)
	require.NotEqual(t, RuleVariableChanged, cardFor(o, "app", "web").Rule)
}

// Kinds the caller cannot read are absent from cards and nav, never zero.
func TestOverviewReadableKindsOnly(t *testing.T) {
	e := newOverviewEnv(t, false)
	nav, err := e.svc.NavCounts(WithBucketCell(e.ownerA, e.cell), e.a, e.person)
	require.NoError(t, err)
	require.Equal(t, NavItem{Count: 1}, nav.Items["projects"])
	require.Equal(t, NavItem{Count: 1}, nav.Items["sandboxes"])
	require.Equal(t, NavItem{Count: 1}, nav.Items["sites"])
	require.Equal(t, NavItem{Count: 1}, nav.Items["storage"])
	_, functions := nav.Items["functions"]
	require.False(t, functions, "functions have no product source on this gateway")

	o, err := e.svc.Overview(WithBucketCell(e.ownerA, e.cell), e.a, e.person)
	require.NoError(t, err)
	require.NotNil(t, cardFor(o, "bucket", "files"))
	require.NotNil(t, cardFor(o, "site", "landing"))

	restricted := producttest.Restrict(t, e.ownerA, "member", "sites.read")
	nav, err = e.svc.NavCounts(restricted, e.a, e.person)
	require.NoError(t, err)
	_, sites := nav.Items["sites"]
	_, storage := nav.Items["storage"]
	require.False(t, sites)
	require.False(t, storage, "no bucket cell, no storage")
	o, err = e.svc.Overview(restricted, e.a, e.person)
	require.NoError(t, err)
	raw, _ := json.Marshal(o)
	require.NotContains(t, string(raw), "landing")
	require.NotContains(t, string(raw), e.bucket)
}

func TestOverviewTenantIsolation(t *testing.T) {
	e := newOverviewEnv(t, true)
	x, xb := e.a[:4], e.b[:4]
	e.requests(e.b, 2*time.Minute, 100, 50)
	o := e.overview(e.ownerA)
	raw, err := json.Marshal(o)
	require.NoError(t, err)
	for _, foreign := range []string{"o-" + xb, "r-" + xb, "lone-" + xb, "svc-" + xb, "p-" + xb, "rel-" + xb} {
		require.NotContains(t, string(raw), foreign)
	}
	require.Contains(t, string(raw), "o-"+x)
	require.Equal(t, "", cardFor(o, "app", "web").Rule, "B's failures never count for A")

	ob, err := e.svc.Overview(e.ownerB, e.b, e.person)
	require.NoError(t, err)
	require.Equal(t, RuleFailing, cardFor(ob, "app", "web").Rule)
	raw, _ = json.Marshal(ob)
	require.NotContains(t, string(raw), "o-"+x)

	// A's session never reads B, and nobody but a person on the
	// dashboard reads at all.
	for name, ctx := range map[string]context.Context{
		"other tenant session": e.ownerA,
		"agent hop":            contextkeys.WithAgentHop(e.ownerB, 1),
		"agent sandbox":        sandbox.WithAgentSandbox(e.ownerB),
		"api key":              contextkeys.WithAPIKeyID(e.ownerB, "key"),
		"no sandboxes.read":    producttest.Restrict(t, e.ownerB, "owner", "sandboxes.read"),
	} {
		_, err := e.svc.Overview(ctx, e.b, e.person)
		require.ErrorIs(t, err, ErrNotFound, name)
		_, err = e.svc.NavCounts(ctx, e.b, e.person)
		require.ErrorIs(t, err, ErrNotFound, name)
	}
	// Outside the nav set: not found, even inside the scopes set.
	e.svc.EnableDeployments(projects.Instances{e.b: {}}, true)
	_, err = e.svc.Overview(e.ownerA, e.a, e.person)
	require.ErrorIs(t, err, ErrNotFound)
}
