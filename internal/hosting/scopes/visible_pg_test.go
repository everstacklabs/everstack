package scopes

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func (e *resolveEnv) visible(t *testing.T, ref ScopeRef, private bool) (Resolved, Visible) {
	t.Helper()
	from := time.Now().Add(-24 * time.Hour)
	got, err := e.svc.Resolve(e.ownerA, e.a, ref, Window{From: from})
	require.NoError(t, err)
	v, err := e.svc.Windows(e.ownerA, e.a, got.Members, from, time.Now().Add(time.Minute), private, nil)
	require.NoError(t, err)
	return got, v
}

func machinesOf(v Visible) map[string][]string {
	out := map[string][]string{}
	for _, w := range v.Windows {
		out[w.SandboxID] = w.Tenants
	}
	return out
}

// Owner and member both read the placed app and its replica, each window
// keyed by the instance and the machine's own backend tenant.
func TestWindowsTenantPair(t *testing.T) {
	e := newResolveEnv(t)
	x := e.a[:4]
	_, v := e.visible(t, ScopeRef{Project: "shop"}, false)
	got := machinesOf(v)
	require.Equal(t, []string{e.a, "backend-" + x}, got["o-"+x])
	require.Equal(t, []string{e.a, "backend-" + x}, got["r-"+x])
	require.Len(t, got, 2, "no other tenant's machine, no database")
	require.False(t, v.About)
}

// B1: a private marker hides the machine from a caller without the private
// right, and only from them.
func TestWindowsPrivateMarker(t *testing.T) {
	e := newResolveEnv(t)
	x := e.a[:4]
	_, before := e.visible(t, ScopeRef{Project: "shop"}, false)
	e.marker("r-"+x, e.a)
	_, hidden := e.visible(t, ScopeRef{Project: "shop"}, false)
	require.NotContains(t, machinesOf(hidden), "r-"+x)
	require.Contains(t, machinesOf(hidden), "o-"+x)
	require.NotEqual(t, before.Members, hidden.Members, "hiding a machine changes the fence")
	_, shown := e.visible(t, ScopeRef{Project: "shop"}, true)
	require.Contains(t, machinesOf(shown), "r-"+x)
}

// B1: a restricted interval anywhere in the window hides the machine whole,
// even one recorded under another tenant and already closed, and even when
// the current incarnation carries no marker.
func TestWindowsRestrictedElsewhere(t *testing.T) {
	e := newResolveEnv(t)
	x := e.a[:4]
	e.exec(`INSERT INTO hosting_placement_intervals(tenant_id,placement_id,project_id,environment_id,component_id,kind,
 resource_id,sandbox_id,incarnation,machine_tenant,restricted,valid_from,verified_through,valid_until)
 VALUES($1,gen_random_uuid(),'p','e','c','app','o-'||$2,'o-'||$2,'old-inc','backend',true,
 now()-interval '3 hours',now()-interval '2 hours',now()-interval '2 hours')`, e.b, x)
	_, v := e.visible(t, ScopeRef{Project: "shop"}, false)
	require.NotContains(t, machinesOf(v), "o-"+x)
	require.Contains(t, machinesOf(v), "r-"+x)
	_, v = e.visible(t, ScopeRef{Project: "shop"}, true)
	require.Contains(t, machinesOf(v), "o-"+x)

	// Outside the window it no longer hides anything.
	got, err := e.svc.Resolve(e.ownerA, e.a, ScopeRef{Project: "shop"}, Window{From: time.Now().Add(-time.Hour)})
	require.NoError(t, err)
	v, err = e.svc.Windows(e.ownerA, e.a, got.Members, time.Now().Add(-time.Hour), time.Now(), false, nil)
	require.NoError(t, err)
	require.Contains(t, machinesOf(v), "o-"+x)
}

// A restricted member is dropped for a non-private caller even if the hidden
// query had nothing to say about its machine.
func TestWindowsRestrictedMember(t *testing.T) {
	e := newResolveEnv(t)
	now := time.Now()
	members := []Member{
		{Kind: "app", ResourceID: "m1", SandboxID: "m1", MachineTenant: "bt", From: now.Add(-time.Hour), Until: now, Restricted: true},
		{Kind: "app", ResourceID: "m2", SandboxID: "m2", MachineTenant: "bt", From: now.Add(-time.Hour), Until: now},
		{Kind: "postgres", ResourceID: "db"},
	}
	v, err := e.svc.Windows(e.ownerA, e.a, members, now.Add(-2*time.Hour), now, false, nil)
	require.NoError(t, err)
	require.Equal(t, map[string][]string{"m2": {e.a, "bt"}}, machinesOf(v))
	v, err = e.svc.Windows(e.ownerA, e.a, members, now.Add(-2*time.Hour), now, true, nil)
	require.NoError(t, err)
	require.Len(t, v.Windows, 2)
}

// A machine moved from one resource to another keeps two windows that never
// overlap, and a member split into touching intervals merges into one.
func TestWindowsMovedMachine(t *testing.T) {
	e := newResolveEnv(t)
	t0 := time.Now().Add(-3 * time.Hour).Truncate(time.Second)
	members := []Member{
		{Kind: "app", ResourceID: "a1", SandboxID: "m", MachineTenant: "bt", From: t0, Until: t0.Add(time.Hour)},
		{Kind: "app", ResourceID: "b1", SandboxID: "m", MachineTenant: "bt", From: t0.Add(time.Hour + time.Second), Until: t0.Add(2 * time.Hour)},
		{Kind: "app", ResourceID: "a1", SandboxID: "m", MachineTenant: "bt", From: t0.Add(time.Hour), Until: t0.Add(90 * time.Minute)},
	}
	v, err := e.svc.Windows(e.ownerA, e.a, members, t0, time.Now(), false, nil)
	require.NoError(t, err)
	require.Len(t, v.Windows, 2)
	byResource := map[string]MachineWindow{}
	for _, w := range v.Windows {
		byResource[w.ResourceID] = w
	}
	require.Equal(t, t0, byResource["a1"].From)
	require.Equal(t, t0.Add(90*time.Minute), byResource["a1"].To, "touching intervals merge")
	require.Equal(t, t0.Add(time.Hour+time.Second), byResource["b1"].From)
}

// An uncertain member makes every total "about".
func TestWindowsUncertain(t *testing.T) {
	e := newResolveEnv(t)
	x := e.a[:4]
	e.exec(`INSERT INTO hosting_placement_intervals(tenant_id,placement_id,project_id,environment_id,component_id,kind,
 resource_id,sandbox_id,incarnation,machine_tenant,restricted,uncertain,valid_from,verified_through,valid_until)
 VALUES($1,gen_random_uuid(),$2,$3,$4,'app','u-'||$5,'u-'||$5,'inc-1','backend-'||$5,false,true,
 now()-interval '3 hours',now()-interval '2 hours',now()-interval '2 hours')`, e.a, "p-"+x, "prod-"+x, "web-"+x, x)
	_, v := e.visible(t, ScopeRef{Project: "shop"}, false)
	require.True(t, v.About)
	var uncertain bool
	for _, w := range v.Windows {
		if w.SandboxID == "u-"+x {
			uncertain = w.Uncertain
		}
	}
	require.True(t, uncertain)
}

// The stream fence (Members) does not move with the clock and moves when a
// member leaves. The bounded fence (Fence) is fixed for a fixed window, even
// when a member closes after the window's end.
func TestWindowsFence(t *testing.T) {
	e := newResolveEnv(t)
	x := e.a[:4]
	_, one := e.visible(t, ScopeRef{Project: "shop"}, false)
	time.Sleep(20 * time.Millisecond)
	_, two := e.visible(t, ScopeRef{Project: "shop"}, false)
	require.Equal(t, one.Members, two.Members)
	_, owner := e.visible(t, ScopeRef{Project: "shop"}, true)
	require.NotEqual(t, one.Members, owner.Members, "the private right is part of the fence")
	require.NotEqual(t, one.Fence, owner.Fence, "the private right is part of the fence")

	from, end := time.Now().Add(-24*time.Hour), time.Now()
	bounded := func() Visible {
		got, err := e.svc.Resolve(e.ownerA, e.a, ScopeRef{Project: "shop"}, Window{From: from, To: end})
		require.NoError(t, err)
		v, err := e.svc.Windows(e.ownerA, e.a, got.Members, from, end, false, nil)
		require.NoError(t, err)
		return v
	}
	first := bounded()
	time.Sleep(20 * time.Millisecond)
	require.Equal(t, first.Fence, bounded().Fence, "a fixed window has a fixed fence")
	e.unpublish("o-"+x, e.a)
	require.Equal(t, first.Fence, bounded().Fence, "a member closing after the end changes nothing before it")
	_, three := e.visible(t, ScopeRef{Project: "shop"}, false)
	require.NotEqual(t, one.Members, three.Members)
}

// Instance Logs holds every narrow scope's windows for the same caller, plus
// the tenant's own current machines; terminated and foreign machines are out.
func TestInstanceVisibleContainsNarrow(t *testing.T) {
	e := newResolveEnv(t)
	x := e.a[:4]
	e.exec(`INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,lifecycle_state,workspace_incarnation)
 VALUES('own-'||$2,'own-'||$2,$1,$1,'firecracker','image','running','inc-1'),
 ('dead-'||$2,'dead-'||$2,$1,$1,'firecracker','image','terminated','inc-1')`, e.a, x)
	e.exec(`INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,lifecycle_state,workspace_incarnation)
 VALUES('own-b','own-b',$1,$1,'firecracker','image','running','inc-1')`, e.b)
	from := time.Now().Add(-24 * time.Hour)
	for _, private := range []bool{false, true} {
		var narrow []MachineWindow
		for _, ref := range []ScopeRef{{Project: "shop"}, {Project: "shop", Environment: "production"},
			{Project: "shop", Environment: "production", Kind: "app", ID: "web-" + x}} {
			got, err := e.svc.Resolve(e.ownerA, e.a, ref, Window{From: from})
			require.NoError(t, err)
			v, err := e.svc.Windows(e.ownerA, e.a, got.Members, from, time.Now(), private, nil)
			require.NoError(t, err)
			require.NotEmpty(t, v.Windows)
			narrow = append(narrow, v.Windows...)
		}
		inst, err := e.svc.InstanceVisible(e.ownerA, e.a, from, time.Now().Add(time.Minute), private, MaxWindows)
		require.NoError(t, err)
		for _, n := range narrow {
			covered := false
			for _, w := range inst.Windows {
				if w.SandboxID == n.SandboxID && !w.From.After(n.From) && !w.To.Before(n.To) &&
					len(w.Tenants) >= len(n.Tenants) && w.Levels == LevelInstance {
					covered = true
				}
			}
			require.True(t, covered, "instance covers %s [%s,%s]", n.SandboxID, n.From, n.To)
		}
		got := machinesOf(inst)
		require.Equal(t, []string{e.a}, got["own-"+x])
		require.NotContains(t, got, "dead-"+x)
		require.NotContains(t, got, "own-b")
		require.NotContains(t, got, "o-"+e.b[:4])
	}
}

// R1: the series of a resource is clipped to its own member intervals, so a
// machine moved away does not carry its old numbers; machine numbers come
// only from visible windows and from the window's own tenants.
func TestMetricsClipped(t *testing.T) {
	e := newResolveEnv(t)
	base := time.Now().UTC().Truncate(15 * time.Minute)
	for _, b := range []time.Duration{4 * time.Hour, 150 * time.Minute, time.Hour} {
		e.exec(`INSERT INTO hosting_resource_series(tenant_id,kind,resource_id,metric,bucket,value) VALUES($1,'app','m','requests',$2,1)`,
			e.a, base.Add(-b))
	}
	e.exec(`INSERT INTO hosting_resource_series(tenant_id,kind,resource_id,metric,bucket,value) VALUES($1,'app','m','requests',$2,7)`,
		e.b, base.Add(-150*time.Minute).Add(15*time.Minute))
	e.exec(`INSERT INTO sandbox_metrics_history(sandbox_id,tenant_id,cpu_percent,collected_at) VALUES
 ('m','bt',10,$1),('m','bt',20,$2),('m','foreign',99,$3)`,
		base.Add(-170*time.Minute), base.Add(-30*time.Minute), base.Add(-125*time.Minute))
	member := Member{Kind: "app", ResourceID: "m", SandboxID: "m", MachineTenant: "bt",
		From: base.Add(-3 * time.Hour), Until: base.Add(-2 * time.Hour)}
	from, to := base.Add(-6*time.Hour), base
	v, err := e.svc.Windows(e.ownerA, e.a, []Member{member}, from, to, false, nil)
	require.NoError(t, err)
	got, err := e.svc.Metrics(e.ownerA, e.a, Resolved{Members: []Member{member}}, from, to, v)
	require.NoError(t, err)
	require.Len(t, got.Series, 1)
	require.Equal(t, []Point{{Bucket: base.Add(-150 * time.Minute), Value: 1}}, got.Series[0].Points)
	require.Len(t, got.Machines, 1)
	require.Equal(t, 10.0, got.Machines[0].CPUPercent, "latest sample inside the window, own tenant only")

	// Hidden machines have no numbers at all.
	got, err = e.svc.Metrics(e.ownerA, e.a, Resolved{Members: []Member{member}}, from, to, Visible{})
	require.NoError(t, err)
	require.Empty(t, got.Machines)
}

// A series cut by the row cap says so; an uncut read does not.
func TestMetricsTruncated(t *testing.T) {
	e := newResolveEnv(t)
	base := time.Now().UTC().Truncate(15 * time.Minute)
	for i := 1; i <= 4; i++ {
		e.exec(`INSERT INTO hosting_resource_series(tenant_id,kind,resource_id,metric,bucket,value) VALUES($1,'app','m','requests',$2,1)`,
			e.a, base.Add(-time.Duration(i)*15*time.Minute))
	}
	member := Member{Kind: "app", ResourceID: "m", SandboxID: "m", From: base.Add(-2 * time.Hour), Until: base}
	from, to := base.Add(-2*time.Hour), base
	got, err := e.svc.Metrics(e.ownerA, e.a, Resolved{Members: []Member{member}}, from, to, Visible{})
	require.NoError(t, err)
	require.False(t, got.Truncated)
	require.Len(t, got.Series[0].Points, 4)

	defer SetSeriesRowLimit(4)()
	got, err = e.svc.Metrics(e.ownerA, e.a, Resolved{Members: []Member{member}}, from, to, Visible{})
	require.NoError(t, err)
	require.False(t, got.Truncated, "exactly the cap is not a cut")
	SetSeriesRowLimit(3)
	got, err = e.svc.Metrics(e.ownerA, e.a, Resolved{Members: []Member{member}}, from, to, Visible{})
	require.NoError(t, err)
	require.True(t, got.Truncated)
	require.Len(t, got.Series[0].Points, 3)
}

// More windows than one read may carry is refused, not cut.
func TestWindowsTooLarge(t *testing.T) {
	e := newResolveEnv(t)
	now := time.Now()
	var members []Member
	for i := 0; i <= MaxWindows; i++ {
		id := "m" + time.Duration(i).String()
		members = append(members, Member{Kind: "app", ResourceID: id, SandboxID: id, From: now.Add(-time.Hour), Until: now})
	}
	_, err := e.svc.Windows(e.ownerA, e.a, members, now.Add(-time.Hour), now, true, nil)
	require.ErrorIs(t, err, ErrTooLarge)
}

// The cap counts query windows: a machine read through two members, or as a
// placed and a current machine, is one window toward it, and attribution
// keeps both members.
func TestWindowsCapCountsMachinesOnce(t *testing.T) {
	e := newResolveEnv(t)
	now := time.Now()
	var members []Member
	for i := 0; i < MaxWindows; i++ {
		id := "m" + time.Duration(i).String()
		members = append(members,
			Member{Kind: "app", ResourceID: id, SandboxID: id, MachineTenant: e.a, From: now.Add(-time.Hour), Until: now},
			Member{SandboxID: id, MachineTenant: e.a, From: now.Add(-2 * time.Hour), Until: now, Open: true})
	}
	v, err := e.svc.Windows(e.ownerA, e.a, members, now.Add(-2*time.Hour), now, true, nil)
	require.NoError(t, err)
	require.Len(t, v.Windows, 2*MaxWindows, "both members stay for attribution")
	require.Len(t, QueryWindows(v.Windows), MaxWindows)
	for _, w := range QueryWindows(v.Windows) {
		require.Equal(t, now.Add(-2*time.Hour), w.From)
	}
}
