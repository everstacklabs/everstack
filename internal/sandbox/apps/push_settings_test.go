package apps

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/auth/sessionlive/sessionlivetest"
	"github.com/everstacklabs/everstack/internal/github"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/access"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type pushRemote struct {
	mu       sync.Mutex
	tip      string
	private  bool
	requests []github.PushLookup
}

func (g *pushRemote) setTip(sha string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.tip = sha
}
func (g *pushRemote) OpenPushRepository(_ context.Context, q github.PushLookup) (github.PushHead, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.requests = append(g.requests, q)
	if g.private && !q.PrivateAllowed {
		return github.PushHead{}, github.ErrPushPrivate
	}
	if q.Ref.TenantKey == "" {
		q.Ref.TenantKey = q.Organization
		q.Ref.AppID = 22
	}
	return github.PushHead{Ref: q.Ref, FullName: "example/app", SHA: g.tip, Missing: g.tip == ""}, nil
}

type pushFixture struct {
	*Service
	guest                 *guest
	remote                *pushRemote
	platform              *sessionlivetest.Env
	tenant, org, user, id string
	ctx                   context.Context
}

func (f *pushFixture) addInstance(t *testing.T, org, tenant, id string) context.Context {
	t.Helper()
	ws := uuid.NewString()
	slug := "workspace-" + ws[:8]
	f.platform.Exec(t, `INSERT INTO everstack.workspaces(id,organization_id,slug,name,gateway_url)
 VALUES($1,$2,$3,'Workspace','https://instance.test')`, ws, org, slug)
	f.platform.Exec(t, `INSERT INTO everstack.managed_instances(id,organization_id,workspace_id,slug,gateway_url,status,version)
 VALUES($1,$2,$3,$4,'https://instance.test','running','test')`, tenant, org, ws, slug)
	f.platform.Exec(t, `INSERT INTO everstack.tenant_config(instance_id,organization_id,workspace_id,slug,org_slug,schema_name,gateway_url)
 VALUES($1,$2,$3,$4,'org',$5,'https://instance.test')`, tenant, org, ws, slug, "tenant_"+ws[:8])
	_, err := f.DB.Exec(`UPDATE sandbox_instances SET instance_id=$1 WHERE id=$2`, tenant, id)
	require.NoError(t, err)
	f.Projects.Instances[tenant] = struct{}{}
	login := contextkeys.WithTenantAuthenticated(contextkeys.WithUserID(contextkeys.WithTenantID(t.Context(), tenant), f.user))
	ctx := entryaccess.WithDecision(login, entryaccess.Decision{UserID: f.user, PlatformUserID: f.user, InstanceID: tenant, OrgID: org,
		Role: "owner", Known: true, Allowed: true, Mode: entryaccess.Enforce, Perms: access.Set{"sandboxes.read": {}, "sandboxes.write": {}, "sandboxes.delete": {}}})
	p, err := f.Projects.Create(ctx, tenant, f.user, "app-shop", "Shop")
	require.NoError(t, err)
	_, err = f.Projects.Place(ctx, tenant, p.ID, p.ProductionID, projects.Placement{Revision: p.Revision, Name: "Web", Slug: "web", SandboxID: id})
	require.NoError(t, err)
	d, err := f.Deploy(ctx, tenant, id, deployment())
	require.NoError(t, err)
	_, err = f.DB.Exec("UPDATE sandbox_apps SET next_check=now()+interval '1 hour' WHERE tenant_id<>$1", tenant)
	require.NoError(t, err)
	j, err := f.claim(t.Context())
	require.NoError(t, err)
	require.Equal(t, d.Pending, j.Key)
	f.process(t.Context(), j)
	live, err := f.deploymentStatus(t.Context(), tenant, id)
	require.NoError(t, err)
	require.Equal(t, j.Key, live.Active)
	return ctx
}

func newPushFixture(t *testing.T) *pushFixture {
	t.Helper()
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	s, g := setup(t)
	enableProjects(t, s)
	for _, name := range []string{"hosting_push_deploys_20261216145731", "hosting_push_retention_20261216173454", "hosting_operation_receipts_20261217024827"} {
		schema, err := os.ReadFile("../../database/migrations/sql/postgres/" + name + "/up.sql")
		require.NoError(t, err)
		pgscratch.MustExec(t, s.DB, string(schema))
	}
	e := sessionlivetest.NewPlatform(t)
	org := uuid.New()
	e.AddOrgMembership(t, org, "owner")
	git := &pushRemote{tip: sha}
	s.Push = &PushDeploys{GitHub: git, Retention: func(context.Context) (bool, error) { return false, nil }}
	s.Projects.Accounts = e.DB
	s.Projects.Instances = projects.Instances{}
	f := &pushFixture{Service: s, guest: g, remote: git, platform: e, tenant: uuid.NewString(), org: org.String(), user: e.UserID.String(), id: "main"}
	f.ctx = f.addInstance(t, f.org, f.tenant, f.id)
	return f
}

func pushChange(g PushSettings) PushChange {
	on := true
	return PushChange{Enabled: &on, Revision: &g.Revision, Placement: g.Placement, Active: g.Active, Digest: g.Digest,
		Installation: "601", Repository: "30", Branch: "main", Port: g.Port, OtherPort: 3001, Confirmed: true}
}

func (f *pushFixture) enable(t *testing.T) PushSettings {
	t.Helper()
	initial, err := f.GetPushSettings(f.ctx, f.tenant, f.id)
	require.NoError(t, err)
	saved, err := f.PutPushSettings(f.ctx, f.tenant, f.id, pushChange(initial))
	require.NoError(t, err)
	require.True(t, saved.Enabled)
	return saved
}

func TestPGPushSettings(t *testing.T) {
	f := newPushFixture(t)
	initial, err := f.GetPushSettings(f.ctx, f.tenant, f.id)
	require.NoError(t, err)
	require.False(t, initial.Enabled)
	require.Zero(t, initial.Revision)
	require.NotEmpty(t, initial.Active)
	require.Len(t, initial.Digest, 64)
	for _, mutate := range []func(*PushChange){
		func(c *PushChange) { c.Active = "stale" },
		func(c *PushChange) { c.Digest = strings.Repeat("0", 64) },
		func(c *PushChange) { c.Placement = uuid.NewString() },
	} {
		c := pushChange(initial)
		mutate(&c)
		_, err = f.PutPushSettings(f.ctx, f.tenant, f.id, c)
		require.ErrorIs(t, err, ErrPushConflict)
	}
	for _, mutate := range []func(*PushChange){
		func(c *PushChange) { c.OtherPort = c.Port },
		func(c *PushChange) { c.OtherPort = 8080 },
		func(c *PushChange) { c.Confirmed = false },
		func(c *PushChange) { c.Installation = "-1" },
		func(c *PushChange) { c.Revision = nil },
	} {
		c := pushChange(initial)
		mutate(&c)
		_, err = f.PutPushSettings(f.ctx, f.tenant, f.id, c)
		require.ErrorIs(t, err, ErrPushInvalid)
	}
	c := pushChange(initial)
	c.OtherPort = 6080
	_, err = f.PutPushSettings(f.ctx, f.tenant, f.id, c)
	require.ErrorIs(t, err, projects.ErrControlPort)
	saved := f.enable(t)
	require.EqualValues(t, 1, saved.Revision)
	require.Equal(t, f.user, saved.EnabledBy)
	require.Equal(t, "enabled", saved.Events[0].Transition)
	require.Equal(t, initial.Active, saved.Active)
	require.Equal(t, "30", saved.Repository)
	require.Equal(t, 3001, saved.OtherPort)
	require.Equal(t, sha, f.remote.requests[0].ServingCommit)
	var count int
	require.NoError(t, f.DB.Get(&count, "SELECT count(*) FROM hosting_push_runs WHERE tenant_id=$1", f.tenant))
	require.Zero(t, count)
	_, err = f.PutPushSettings(f.ctx, f.tenant, f.id, pushChange(initial))
	require.ErrorIs(t, err, ErrPushConflict)
	before := len(f.remote.requests)
	off := false
	res, err := f.PutPushSettings(f.ctx, f.tenant, f.id, PushChange{Enabled: &off, Revision: &saved.Revision})
	require.NoError(t, err)
	require.False(t, res.Enabled)
	require.Equal(t, "disabled", res.Events[0].Transition)
	require.Equal(t, before, len(f.remote.requests))
	require.EqualValues(t, 2, res.Revision)
	require.NoError(t, f.DB.Get(&count, "SELECT count(*) FROM hosting_push_sources WHERE tenant_id=$1", f.tenant))
	require.Zero(t, count)
}

func TestPGPushDisableWithInterruptedPolicy(t *testing.T) {
	for _, tc := range []struct{ name, role string }{{"Off", "owner"}, {"Unavailable", "admin"}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPushFixture(t)
			saved := f.enable(t)
			f.observe(t, strings.Repeat("b", 40))
			require.Equal(t, 1, f.count(t, countWaiting))
			before := len(f.remote.requests)
			// The incoming dashboard request has already been verified. Only
			// the subsequent standing-approval lookup is off or unavailable.
			login, ok := entryaccess.RequestDecision(f.ctx)
			require.True(t, ok)
			login.Role = tc.role
			if tc.role == "admin" {
				// Another eligible operator can withdraw the owner's approval.
				login.UserID = uuid.NewString()
				login.PlatformUserID = login.UserID
			}
			ctx := contextkeys.WithUserID(f.ctx, login.UserID)
			ctx = retention.WithPolicy(entryaccess.WithDecision(ctx, login), false)
			if tc.name == "Off" {
				t.Setenv("EVS_ACCESS_ENTRY_MODE", "off")
			} else {
				// The isolated gateway database has no platform schema.
				f.Projects.Accounts = f.DB
			}
			target := entryaccess.Target{OrganizationID: f.org, InstanceID: f.tenant}
			fresh := entryaccess.DecideMembership(ctx, f.Projects.Accounts, login.PlatformUserID, target)
			if tc.name == "Off" {
				require.Equal(t, entryaccess.Off, fresh.Mode)
			} else {
				require.True(t, fresh.Unavailable)
			}
			off := false
			change := PushChange{Enabled: &off, Revision: &saved.Revision}
			out, err := f.PutPushSettings(ctx, f.tenant, f.id, change)
			require.NoError(t, err)
			require.False(t, out.Enabled)
			require.Equal(t, saved.Revision+1, out.Revision)
			require.Equal(t, "disabled", out.Events[0].Transition)
			require.Zero(t, f.count(t, countWaiting))
			require.Equal(t, 1, f.count(t, countRuns+" AND state='superseded'"))
			var actor string
			require.NoError(t, f.DB.Get(&actor, `SELECT r.disabled_by FROM hosting_push_rules r
 JOIN hosting_push_events e ON e.tenant_id=$1 AND e.rule_id=r.rule_id AND e.transition='disabled'
 AND e.actor_id=r.disabled_by AND e.approver_id=r.enabled_by
 WHERE r.tenant_id=$1 AND NOT r.enabled AND r.disabled_at IS NOT NULL AND r.source_id IS NULL AND r.desired_run_id IS NULL`, f.tenant))
			require.Equal(t, login.PlatformUserID, actor)
			_, err = f.PutPushSettings(ctx, f.tenant, f.id, change)
			require.ErrorIs(t, err, ErrPushConflict)

			f.Projects.Accounts = f.platform.DB
			t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
			require.ErrorIs(t, f.sweepPushSources(ctx, f.DB, f.tenant), sql.ErrNoRows)
			require.ErrorIs(t, f.admitNextPush(ctx, f.DB, f.tenant), sql.ErrNoRows)
			after, err := f.GetPushSettings(ctx, f.tenant, f.id)
			require.NoError(t, err)
			require.False(t, after.Enabled)
			require.Equal(t, out.Revision, after.Revision)
			require.Equal(t, 1, f.count(t, countEvents+" AND transition='disabled'"))
			require.Len(t, f.remote.requests, before)
		})
	}
}

func TestPGPushDisableRequiresVerifiedRequest(t *testing.T) {
	f := newPushFixture(t)
	saved := f.enable(t)
	off := false
	change := PushChange{Enabled: &off, Revision: &saved.Revision}
	for _, mutate := range []func(*entryaccess.Decision){
		func(d *entryaccess.Decision) { d.Known = false },
		func(d *entryaccess.Decision) { d.Mode = entryaccess.Off },
		func(d *entryaccess.Decision) { d.Unavailable = true },
		func(d *entryaccess.Decision) { d.Role = "member" },
		func(d *entryaccess.Decision) { d.Perms = access.Set{"sandboxes.read": {}} },
		func(d *entryaccess.Decision) { d.InstanceID = uuid.NewString() },
		func(d *entryaccess.Decision) { d.OrgID = uuid.NewString() },
	} {
		login, ok := entryaccess.RequestDecision(f.ctx)
		require.True(t, ok)
		mutate(&login)
		_, err := f.PutPushSettings(entryaccess.WithDecision(f.ctx, login), f.tenant, f.id, change)
		require.Error(t, err)
	}
	_, err := f.PutPushSettings(retention.WithPolicy(f.ctx, true), f.tenant, f.id, change)
	require.ErrorIs(t, err, ErrPushUnavailable)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM hosting_push_rules WHERE tenant_id=$1 AND enabled AND revision=1"))
	require.Zero(t, f.count(t, countEvents+" AND transition='disabled'"))
}

func TestPGPushSettingsRace(t *testing.T) {
	f := newPushFixture(t)
	initial, err := f.GetPushSettings(f.ctx, f.tenant, f.id)
	require.NoError(t, err)
	done := make(chan error, 2)
	for range 2 {
		go func() { _, err := f.PutPushSettings(f.ctx, f.tenant, f.id, pushChange(initial)); done <- err }()
	}
	a, b := <-done, <-done
	if a != nil {
		a, b = b, a
	}
	require.NoError(t, a)
	require.ErrorIs(t, b, ErrPushConflict)
}

func TestPGPushCompetingSiblingBindings(t *testing.T) {
	f := newPushFixture(t)
	sibling := uuid.NewString()
	other := f.addInstance(t, f.org, sibling, "other")
	start := make(chan struct{})
	type result struct {
		tenant string
		err    error
	}
	done := make(chan result, 2)
	for _, c := range []struct {
		login                    context.Context
		tenant, id, installation string
	}{{f.ctx, f.tenant, f.id, "601"}, {other, sibling, "other", "999"}} {
		review, err := f.GetPushSettings(c.login, c.tenant, c.id)
		require.NoError(t, err)
		change := pushChange(review)
		change.Installation = c.installation
		go func() {
			select {
			case <-start:
			case <-t.Context().Done():
				return
			}
			_, err := f.PutPushSettings(c.login, c.tenant, c.id, change)
			done <- result{c.tenant, err}
		}()
	}
	close(start)
	winner, loser := <-done, <-done
	if winner.err != nil {
		winner, loser = loser, winner
	}
	require.NoError(t, winner.err)
	require.ErrorIs(t, loser.err, ErrPushConflict)
	for _, query := range []string{
		"SELECT count(*) FROM hosting_push_sources WHERE tenant_id=$1",
		"SELECT count(*) FROM hosting_push_rules WHERE tenant_id=$1 AND enabled",
		countEvents + " AND transition='enabled'",
	} {
		for tenant, expected := range map[string]int{winner.tenant: 1, loser.tenant: 0} {
			var n int
			require.NoError(t, f.DB.Get(&n, query, tenant))
			require.Equal(t, expected, n)
		}
	}
}
