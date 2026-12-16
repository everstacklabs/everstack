package apps

import (
	"encoding/json"
	"testing"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/access"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/stretchr/testify/require"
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
