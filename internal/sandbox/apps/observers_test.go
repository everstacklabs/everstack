package apps

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

type recordingObserver struct {
	t                *testing.T
	db               *sqlx.DB
	queued, finished []ReleaseEvent
	starts, ends     []BuildEvent
	outcomes, builds []string
	members          []projects.MembershipChange
}

type panickingObserver struct{ ReleaseObserver }

func (panickingObserver) ReleaseQueued(context.Context, ReleaseEvent) {
	panic("private observer diagnostic")
}

func TestPGReleaseObserverIsolation(t *testing.T) {
	s, _ := setup(t)
	p := enableProjects(t, s)
	admin := projectUser(t.Context(), "admin")
	require.True(t, projects.Access(admin, "t").Production)
	require.NoError(t, placeMachine(admin, s, p, "main"))
	o := &recordingObserver{t: t, db: s.DB}
	s.Observers = []ReleaseObserver{panickingObserver{}, o}
	d, err := s.Deploy(admin, "t", "main", deployment())
	require.NoError(t, err)
	require.Len(t, o.queued, 1)
	require.Equal(t, d.Pending, o.queued[0].ReleaseID)
}

func (o *recordingObserver) unlocked(ctx context.Context, event ReleaseEvent, states ...string) {
	o.t.Helper()
	require.Equal(o.t, projects.Permissions{}, projects.Access(ctx, event.Tenant))
	deadline, ok := ctx.Deadline()
	require.True(o.t, ok)
	require.LessOrEqual(o.t, time.Until(deadline), 2*time.Second)
	require.NoError(o.t, ctx.Err())
	var state string
	require.NoError(o.t, o.db.GetContext(ctx, &state, `SELECT r.state FROM sandbox_apps a
 JOIN sandbox_app_releases r ON r.app_label=a.label
 WHERE a.tenant_id=$1 AND a.label=$2 AND a.sandbox_id=$3 AND r.id=$4 FOR UPDATE OF a,r NOWAIT`,
		event.Tenant, event.Label, event.Origin, event.ReleaseID))
	require.Contains(o.t, states, state)
}
func (o *recordingObserver) ReleaseQueued(ctx context.Context, e ReleaseEvent) {
	o.unlocked(ctx, e, "queued")
	o.queued = append(o.queued, e)
}
func (o *recordingObserver) ReleaseFinished(ctx context.Context, e ReleaseEvent, state string) {
	o.unlocked(ctx, e, "live", "retired", "failed")
	o.finished = append(o.finished, e)
	o.outcomes = append(o.outcomes, state)
}
func (o *recordingObserver) BuildStarted(ctx context.Context, e BuildEvent) {
	o.unlocked(ctx, e.ReleaseEvent, "building", "live")
	_, err := uuid.Parse(e.AttemptID)
	require.NoError(o.t, err)
	o.starts = append(o.starts, e)
}
func (o *recordingObserver) BuildFinished(ctx context.Context, e BuildEvent, state string, elapsed time.Duration) {
	o.unlocked(ctx, e.ReleaseEvent, "building", "live")
	require.GreaterOrEqual(o.t, elapsed, time.Duration(0))
	o.ends = append(o.ends, e)
	o.builds = append(o.builds, state)
}
func (o *recordingObserver) ChangeTx(_ context.Context, _ *sqlx.Tx, _ time.Time, c projects.MembershipChange) error {
	o.members = append(o.members, c)
	return nil
}

func TestPGReleaseObservers(t *testing.T) {
	s, g := setup(t)
	p := enableProjects(t, s)
	admin := projectUser(t.Context(), "admin")
	o := &recordingObserver{t: t, db: s.DB}
	s.Observers = []ReleaseObserver{o}
	s.Projects.Membership = []projects.MembershipHook{o}
	require.NoError(t, placeMachine(admin, s, p, "main"))
	require.Len(t, o.members, 1)
	placement := o.members[0].PlacementID
	require.NotEmpty(t, placement)
	req := deployment()
	req.Source.Pool = []string{"replica"}
	req.Source.Minimum = 2
	d, err := s.Deploy(admin, "t", "main", req)
	require.NoError(t, err)
	require.Len(t, o.queued, 1)
	require.Len(t, o.members, 1, "pending pool is not membership")
	live := cycle(t, s)
	require.Equal(t, d.Pending, live.Active)
	require.Len(t, o.members, 2)
	promoted := o.members[1]
	require.Equal(t, projects.MembershipPromoted, promoted.Kind)
	require.Equal(t, placement, promoted.PlacementID)
	require.Equal(t, "app", promoted.ResourceKind)
	require.Len(t, promoted.Machines, 2)
	for i, id := range []string{"main", "replica"} {
		require.Equal(t, id, promoted.Machines[i].ID)
		require.NotEmpty(t, promoted.Machines[i].Incarnation)
		require.Equal(t, i, promoted.Machines[i].Position)
	}
	require.Equal(t, []string{"live"}, o.outcomes)
	require.Equal(t, o.queued, o.finished)
	require.Len(t, o.starts, 1)
	require.Equal(t, ReleaseEvent{Tenant: "t", Label: d.Label, Origin: "main", ReleaseID: d.Pending, Placement: placement, Action: ActionDeploy}, o.queued[0])
	require.Equal(t, o.queued[0], o.starts[0].ReleaseEvent)
	require.Equal(t, "main", o.starts[0].Machine)
	cycle(t, s)
	require.Len(t, o.starts, 2, "replica build gets its own attempt")
	require.Equal(t, "replica", o.starts[1].Machine)
	require.NotEqual(t, o.starts[0].AttemptID, o.starts[1].AttemptID)
	cycle(t, s)
	require.Len(t, o.starts, 2, "adoption has no guest build")
	require.Len(t, o.finished, 1, "live probes do not publish again")

	req.Port = 3001
	g.failBuild = true
	_, err = s.Deploy(admin, "t", "main", req)
	require.NoError(t, err)
	require.Equal(t, live.Active, cycle(t, s).Active)
	require.Equal(t, []string{"live", "failed"}, o.outcomes)
	require.Equal(t, []string{"succeeded", "succeeded", "failed"}, o.builds)
	require.Equal(t, o.starts, o.ends)
	require.Len(t, o.members, 2, "failed promotion cannot replace committed members")

	_, err = s.Deploy(admin, "t", "main", req)
	require.NoError(t, err)
	j, err := s.claim(t.Context())
	require.NoError(t, err)
	require.NoError(t, s.Unpublish(admin, "t", "main"))
	s.process(t.Context(), j)
	require.Equal(t, []string{"live", "failed", "canceled"}, o.outcomes)
	require.Equal(t, o.queued, o.finished)
	require.Len(t, o.starts, 3)
	require.Len(t, o.members, 3)
	unpublished := o.members[2]
	require.Equal(t, projects.MembershipUnpublished, unpublished.Kind)
	require.Equal(t, placement, unpublished.PlacementID)
	require.Equal(t, promoted.Machines[:1], unpublished.Machines)
}

func TestPGObserversDoNotGrantReleaseAccess(t *testing.T) {
	s, g := setup(t)
	p := enableProjects(t, s)
	ctx := projectUser(t.Context(), "owner")
	require.NoError(t, placeMachine(ctx, s, p, "main"))
	o := &recordingObserver{t: t, db: s.DB}
	s.Observers = []ReleaseObserver{o}
	_, err := s.Deploy(projectUser(t.Context(), "member"), "t", "main", deployment())
	require.ErrorIs(t, err, projects.ErrForbidden)
	require.Empty(t, o.queued)
	s.ReleaseGuards.Add("deny", func(context.Context, *sqlx.Tx, ReleaseCheck) error { return projects.ErrBusy })
	_, err = s.Deploy(ctx, "t", "main", deployment())
	require.ErrorIs(t, err, projects.ErrBusy)
	require.Empty(t, o.queued)
	require.Empty(t, g.commands)
	// Unlisted tenants keep the original deployment behavior.
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET workspace_run_id='other-run' WHERE id='other'`)
	d, err := s.Deploy(t.Context(), "x", "other", deployment())
	require.NoError(t, err)
	j, err := s.claim(t.Context())
	require.NoError(t, err)
	require.Equal(t, d.Pending, j.Key)
	s.process(t.Context(), j)
	require.Empty(t, o.queued)
	require.Empty(t, o.starts)
	require.Empty(t, o.finished)
}

func TestPGPushObservers(t *testing.T) {
	f := newPushFixture(t)
	g := f.runtime()
	o := &recordingObserver{t: t, db: f.DB}
	f.Observers = []ReleaseObserver{o}
	saved := f.enable(t)
	first := f.admit(t, strings.Repeat("a", 40))
	g.billing = sandbox.ErrTenantPaused
	f.process(t.Context(), f.claimPush(t))
	require.Equal(t, "queued", f.releaseState(t, first))
	require.Empty(t, o.finished, "a retry is not a terminal outcome")
	require.Empty(t, o.starts, "a paused tenant does not start a build")
	g.billing = nil
	f.process(t.Context(), f.claimPush(t))
	require.Equal(t, "live", f.releaseState(t, first))
	second := f.admit(t, strings.Repeat("b", 40))
	f.guest.failBuild = true
	f.process(t.Context(), f.claimPush(t))
	require.Equal(t, "failed", f.releaseState(t, second))
	require.Len(t, o.queued, 2)
	require.Equal(t, saved.Placement, o.queued[0].Placement)
	require.Equal(t, o.queued, o.finished)
	require.Equal(t, []string{"live", "failed"}, o.outcomes)
	require.Equal(t, []string{"succeeded", "failed"}, o.builds)
	require.Equal(t, o.starts, o.ends)
}

type tenantObserver struct {
	ReleaseObserver
	tenant string
	calls  int
}

func (o *tenantObserver) ObservesTenant(tenant string) bool           { return tenant == o.tenant }
func (o *tenantObserver) ReleaseQueued(context.Context, ReleaseEvent) { o.calls++ }
func (o *tenantObserver) ReleaseFinished(context.Context, ReleaseEvent, string) {
	o.calls++
}

// An observer for other tenants must not move an unlisted tenant off the
// plain build path or add a placement lookup. A nil database panics on the
// first query, so passing proves no statement ran.
func TestReleaseObserversSkipUnobservedTenantsBeforeLookup(t *testing.T) {
	o := &tenantObserver{tenant: "one"}
	s := &Service{Projects: &projects.Store{Instances: projects.Instances{"one": {}, "two": {}}}, Observers: []ReleaseObserver{o}}
	require.True(t, s.observing("one"))
	require.False(t, s.observing("two"))
	require.False(t, s.observing("unlisted"))
	require.NotPanics(t, func() {
		s.observeQueued(t.Context(), ReleaseEvent{Tenant: "two", Label: "l", Origin: "o", ReleaseID: "r"})
		s.observeFinished(t.Context(), ReleaseEvent{Tenant: "two", Label: "l", Origin: "o", ReleaseID: "r"}, "live")
	})
	require.Zero(t, o.calls)
	// The listed tenant still resolves its placement first.
	require.Panics(t, func() {
		s.observeQueued(t.Context(), ReleaseEvent{Tenant: "one", Label: "l", Origin: "o", ReleaseID: "r"})
	})
	// An event that already carries its placement needs no lookup.
	s.observeQueued(t.Context(), ReleaseEvent{Tenant: "one", Label: "l", Origin: "o", ReleaseID: "r", Placement: "p"})
	require.Equal(t, 1, o.calls)
}
