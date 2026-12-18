package apps

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/access"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestPGHostingOverviewChanges(t *testing.T) {
	s, _, _, pg, rd := withServices(t)
	p := enableProjects(t, s)
	ctx := projectUser(t.Context(), "owner")
	require.NoError(t, placeMachine(ctx, s, p, "main"))
	activity := func() []projects.Activity {
		t.Helper()
		env, err := s.Projects.Environment(ctx, "t", "shop", "production")
		require.NoError(t, err)
		raw, err := json.Marshal(env.Activity)
		require.NoError(t, err)
		for _, bad := range []string{"sensitive-value", "postgresql:", "npm start", "actor_id", "npm ci"} {
			require.NotContains(t, string(raw), bad)
		}
		return env.Activity
	}
	req := deployment()
	req.CreatedBy = "deployer"
	req.Variables = &VariablePatch{Set: []VariableInput{variable("TOKEN", "sensitive-value", true), variable("REGION", "sensitive-value", false)}}
	d, err := s.Deploy(ctx, "t", "main", req)
	require.NoError(t, err)
	events := activity()
	require.Len(t, events, 3)
	require.Equal(t, "variable_changed", events[0].Action)
	readOnly, ok := entryaccess.RequestDecision(ctx)
	require.True(t, ok)
	readOnly.Perms = access.Set{"sandboxes.read": {}}
	public, err := s.Projects.Environment(entryaccess.WithDecision(ctx, readOnly), "t", "shop", "production")
	require.NoError(t, err)
	require.Len(t, public.Activity, 1)
	require.Equal(t, "resource_added", public.Activity[0].Action)
	require.ElementsMatch(t, []string{"TOKEN", "REGION"}, []string{events[0].VariableName, events[1].VariableName})
	require.Equal(t, d.Pending, cycle(t, s).Active)
	events = activity()
	require.Len(t, events, 4)
	require.Equal(t, "release_served", events[0].Action)
	require.Equal(t, "app", events[0].ResourceKind)
	require.Equal(t, d.Pending, events[0].ReleaseID)
	var actor string
	require.NoError(t, s.DB.Get(&actor, `SELECT actor_id FROM hosting_activity WHERE tenant_id='t' AND release_id=$1`, d.Pending))
	require.Equal(t, "deployer", actor)

	current, err := s.Variables(ctx, "t", "main")
	require.NoError(t, err)
	req.Port++
	req.Variables = &VariablePatch{Version: current.Version, Set: []VariableInput{serviceVariable(appservices.Postgres, rd.ID)}}
	_, err = s.Deploy(ctx, "t", "main", req)
	require.ErrorIs(t, err, appservices.ErrReference)
	require.Equal(t, events, activity(), "failed writes must not append activity")
	req.Variables.Set = []VariableInput{serviceVariable(appservices.Postgres, pg.ID)}
	_, err = s.Deploy(ctx, "t", "main", req)
	require.NoError(t, err)
	require.Equal(t, "database_linked", activity()[0].Action)
	require.Equal(t, pg.ID, activity()[0].ServiceID)
	require.NoError(t, s.Unpublish(ctx, "t", "main"))
	current, err = s.Variables(ctx, "t", "main")
	require.NoError(t, err)
	require.NoError(t, s.DetachServices(ctx, "t", "main", VariablePatch{Version: current.Version, Remove: []string{"DATABASE_URL"}}))
	events = activity()
	require.Len(t, events, 5)
	require.Equal(t, "database_unlinked", events[0].Action)
	require.Equal(t, pg.ID, events[0].ServiceID)
	require.Empty(t, events[0].VariableName)
	for i, e := range events {
		require.Equal(t, "main", e.SandboxID)
		if i > 0 {
			require.False(t, events[i-1].OccurredAt.Before(e.OccurredAt))
		}
	}
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET workspace_incarnation='next' WHERE id='main'`)
	require.Empty(t, activity())
}

func TestPGHostingOverviewWorkerIssues(t *testing.T) {
	s, g := setup(t)
	p := enableProjects(t, s)
	ctx := projectUser(t.Context(), "owner")
	require.NoError(t, placeMachine(ctx, s, p, "main"))
	vm := &workerGuest{guest: g, exitEarly: true}
	s.Runtime, s.Dialer = vm, nil
	spans := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	defer provider.Shutdown(context.Background())
	s.Projects.IssueTracer = provider.Tracer("test")
	_, err := s.Deploy(ctx, "t", "main", workerRequest())
	require.NoError(t, err)
	require.Empty(t, cycle(t, s).Active)
	require.Len(t, spans.Ended(), 1)
	require.Equal(t, "Hosting worker release failed", spans.Ended()[0].Status().Description)
	vm.exitEarly = false
	_, err = s.Deploy(ctx, "t", "main", workerRequest())
	require.NoError(t, err)
	live := cycle(t, s)
	require.NotEmpty(t, live.Active)
	env, err := s.Projects.Environment(ctx, "t", "shop", "production")
	require.NoError(t, err)
	require.Len(t, env.Activity, 2)
	require.Equal(t, "worker", env.Activity[0].ResourceKind)
	require.Equal(t, "release_served", env.Activity[0].Action)
	require.Equal(t, live.Active, env.Activity[0].ReleaseID)
	clear(g.units)
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_app_targets SET next_probe=now(),ready_until=now()+interval '30 seconds'`)
	run, err := s.nextProbe(ctx)
	require.NoError(t, err)
	run()
	run()
	require.Len(t, spans.Ended(), 2, "a stale probe should not emit a second issue")
	require.Equal(t, "Hosting worker health check failed", spans.Ended()[1].Status().Description)
	var signatures []string
	require.NoError(t, s.DB.Select(&signatures, "SELECT signature FROM hosting_issue_occurrences WHERE tenant_id='t'"))
	require.ElementsMatch(t, []string{"hosting worker release failed", "hosting worker health check failed"}, signatures)
}

func TestPGHostingOverviewRunningPort(t *testing.T) {
	s, g := setup(t)
	p := enableProjects(t, s)
	ctx := projectUser(t.Context(), "admin")
	spans := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	defer provider.Shutdown(context.Background())
	s.Projects.IssueTracer = provider.Tracer("test")
	// An existing release does not become new activity when it is placed.
	_, err := s.Deploy(ctx, "t", "main", Request{Public: true, Port: 3000, CreatedBy: "before"})
	require.NoError(t, err)
	require.NoError(t, placeMachine(ctx, s, p, "main"))
	live, err := s.Deploy(ctx, "t", "main", Request{Public: true, Port: 3001, CreatedBy: "user"})
	require.NoError(t, err)
	g.broken["main"] = true
	_, err = s.Deploy(ctx, "t", "main", Request{Public: true, Port: 3002})
	require.ErrorIs(t, err, ErrUnhealthy)
	require.Len(t, spans.Ended(), 1)
	require.Equal(t, "Hosting app release failed", spans.Ended()[0].Status().Description)
	env, err := s.Projects.Environment(ctx, "t", "shop", "production")
	require.NoError(t, err)
	require.Len(t, env.Activity, 2)
	require.Equal(t, "release_served", env.Activity[0].Action)
	require.Equal(t, live.Active, env.Activity[0].ReleaseID)
	require.Equal(t, "resource_added", env.Activity[1].Action)
}

func TestPGHostingOverviewReleaseActor(t *testing.T) {
	for _, queued := range []bool{true, false} {
		name := "running port"
		if queued {
			name = "queued"
		}
		t.Run(name, func(t *testing.T) {
			s, _ := setup(t)
			p := enableProjects(t, s)
			s.Projects.Accounts = s.DB
			pgscratch.MustExec(t, s.DB, `CREATE SCHEMA IF NOT EXISTS everstack;
    CREATE TABLE everstack.users(id text PRIMARY KEY, name text);
    CREATE TABLE everstack.organization_members(user_id text,organization_id text);
    INSERT INTO everstack.users VALUES ('platform-user','Alex Rivera'),('user','Wrong Person');
    INSERT INTO everstack.organization_members VALUES ('platform-user','org'),('user','org')`)
			ctx := projectUser(t.Context(), "admin")
			d, ok := entryaccess.RequestDecision(ctx)
			require.True(t, ok)
			d.OrgID = "org"
			d.PlatformUserID = "platform-user"
			ctx = entryaccess.WithDecision(ctx, d)
			require.NoError(t, placeMachine(ctx, s, p, "main"))
			req := Request{Public: true, Port: 3000}
			if queued {
				req = deployment()
			}
			req.CreatedBy = d.UserID
			live, err := s.Deploy(ctx, "t", "main", req)
			require.NoError(t, err)
			if queued {
				live = cycle(t, s)
			}
			require.NotEmpty(t, live.Active)
			require.Equal(t, d.UserID, live.History[0].CreatedBy)
			env, err := s.Projects.Environment(ctx, "t", "shop", "production")
			require.NoError(t, err)
			require.Len(t, env.Activity, 2)
			require.Equal(t, "release_served", env.Activity[0].Action)
			require.Equal(t, "Alex Rivera", env.Activity[0].ActorName)
			raw, err := json.Marshal([]any{env.Activity, live.History})
			require.NoError(t, err)
			require.NotContains(t, string(raw), d.PlatformUserID)
		})
	}
}

func TestPGHostingOverviewReleasePrivacy(t *testing.T) {
	for _, tc := range []string{"unplaced", "zero retention", "same identity"} {
		t.Run(tc, func(t *testing.T) {
			s, _ := setup(t)
			p := enableProjects(t, s)
			ctx := projectUser(t.Context(), "owner")
			d, ok := entryaccess.RequestDecision(ctx)
			require.True(t, ok)
			d.PlatformUserID = "platform-user"
			if tc == "same identity" {
				d.PlatformUserID = d.UserID
			}
			ctx = entryaccess.WithDecision(ctx, d)
			if tc == "zero retention" {
				ctx = retention.WithPolicy(ctx, true)
			}
			if tc != "unplaced" {
				require.NoError(t, placeMachine(ctx, s, p, "main"))
			}
			req := deployment()
			req.CreatedBy = d.UserID
			release, err := s.Deploy(ctx, "t", "main", req)
			require.NoError(t, err)
			var recorded bool
			require.NoError(t, s.DB.Get(&recorded, `SELECT spec ? 'hosting_actor' FROM sandbox_app_releases WHERE id=$1`, release.Pending))
			require.False(t, recorded)
		})
	}
}

func TestPGHostingWithoutOverview(t *testing.T) {
	admin := projectUser(t.Context(), "admin")
	withoutOverview := func(t *testing.T, s *Service) {
		t.Helper()
		sql, err := os.ReadFile("../../database/migrations/sql/postgres/hosting_overview_20261216081337/down.sql")
		require.NoError(t, err)
		pgscratch.MustExec(t, s.DB, string(sql))
	}
	t.Run("ingress", func(t *testing.T) {
		s, _ := setup(t)
		enableProjects(t, s)
		d, err := s.Deploy(admin, "t", "main", Request{Public: true, Port: 3000})
		require.NoError(t, err)
		withoutOverview(t, s)
		m, err := s.Resolve(admin, d.Label)
		require.NoError(t, err)
		require.Equal(t, "main", m.SandboxID)
		require.Empty(t, m.HostingPlacementID)
		// A missing *policy* table still stops writes.
		pgscratch.MustExec(t, s.DB, "DROP TABLE hosting_placements")
		_, err = s.Deploy(admin, "t", "main", Request{Public: true, Port: 3001})
		require.Error(t, err)
		m, err = s.Resolve(admin, d.Label)
		require.NoError(t, err)
		require.Equal(t, 3000, m.Port)
	})
	t.Run("placement and removal", func(t *testing.T) {
		s, _ := setup(t)
		p := enableProjects(t, s)
		withoutOverview(t, s)
		c, err := s.Projects.Place(admin, "t", p.ID, p.ProductionID, projects.Placement{Revision: p.Revision, Name: "Main", Slug: "main", SandboxID: "main"})
		require.NoError(t, err)
		_, err = s.Deploy(projectUser(t.Context(), "member"), "t", "main", Request{Public: true, Port: 3000})
		require.ErrorIs(t, err, projects.ErrForbidden)
		_, err = s.Projects.Remove(admin, "t", p.ID, p.ProductionID, c.ComponentID, projects.Removal{Revision: c.Revision})
		require.NoError(t, err)
	})
	t.Run("variables and promotion", func(t *testing.T) {
		s, _, _, _, _ := withServices(t)
		p := enableProjects(t, s)
		require.NoError(t, placeMachine(admin, s, p, "main"))
		pgscratch.MustExec(t, s.DB, "DROP TABLE hosting_activity")
		req := deployment()
		req.Variables = &VariablePatch{Set: []VariableInput{variable("REGION", "west", false)}}
		d, err := s.Deploy(admin, "t", "main", req)
		require.NoError(t, err)
		require.NotEmpty(t, d.Pending)
		require.Equal(t, d.Pending, cycle(t, s).Active)
	})
}
