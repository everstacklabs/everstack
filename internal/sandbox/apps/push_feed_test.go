package apps

import (
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/stretchr/testify/require"
)

func TestPGPushFeed(t *testing.T) {
	f := newPushFixture(t)
	f.runtime()
	saved := f.enable(t)
	require.Equal(t, f.tenant, saved.Instance)
	require.Equal(t, "Shop", saved.ProjectName)
	require.Equal(t, "Web", saved.AppName)
	key := f.admit(t, strings.Repeat("b", 40))
	f.process(t.Context(), f.claimPush(t))
	read := func() []projects.Activity {
		env, err := f.Projects.Environment(f.ctx, f.tenant, "app-shop", "production")
		require.NoError(t, err)
		return env.Activity
	}
	for _, event := range read() {
		require.False(t, strings.HasPrefix(event.Action, "push_"))
	}
	f.Projects.PushEnabled = f.PushEnabled
	feed := read()
	require.NotEmpty(t, feed)
	require.Equal(t, "push_served", feed[0].Action)
	require.Equal(t, key, feed[0].ReleaseID)
	require.Equal(t, "GitHub", feed[0].ActorName)
	require.Equal(t, "main", feed[0].Branch)
	require.Equal(t, "bbbbbbbb", feed[0].SHA)
	require.Equal(t, 1, feed[0].Attempt)
	// Dedupe a second source of the same success in the bounded feed.
	tx, err := f.DB.BeginTxx(t.Context(), nil)
	require.NoError(t, err)
	defer tx.Rollback()
	require.NoError(t, f.Projects.ReleaseServed(f.ctx, tx, f.tenant, f.status(t).Label, key, f.user))
	require.NoError(t, tx.Commit())
	n := 0
	for _, event := range read() {
		if event.ReleaseID == key && (event.Action == "release_served" || event.Action == "push_served") {
			n++
		}
	}
	require.Equal(t, 1, n)
	_, err = f.DB.Exec(`UPDATE sandbox_instances SET workspace_incarnation=gen_random_uuid()::text WHERE instance_id=$1`, f.tenant)
	require.NoError(t, err)
	for _, event := range read() {
		require.False(t, strings.HasPrefix(event.Action, "push_"))
	}
	require.Equal(t, "served", f.lastEvent(t, key).Transition)
}
