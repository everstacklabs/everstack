package usage

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/stretchr/testify/require"
)

// Home covers at most 100 projects. Past that it must say so, so a project
// left out never reads as a project with no usage.
func TestPGHomeSaysWhenProjectsAreCutOff(t *testing.T) {
	f := newFixture(t)
	at := time.Date(2027, time.April, 10, 12, 0, 0, 0, time.UTC)
	f.clock(at)
	create := func(n int) {
		_, err := f.store.Create(t.Context(), "one", "actor", fmt.Sprintf("p-%03d", n), "Project")
		require.NoError(t, err)
	}
	for n := range 100 {
		create(n)
	}
	l := New(f.db, f.store.Instances, f.cache, everyMachine{})
	home := func() map[string]any {
		r, err := l.read(reader(t, "one", "member"), "one", Query{}, at)
		require.NoError(t, err)
		raw, err := json.Marshal(r.Home(false, nil))
		require.NoError(t, err)
		var out map[string]any
		require.NoError(t, json.Unmarshal(raw, &out))
		return out
	}
	full := home()
	require.Len(t, full["projects"], 100)
	require.Equal(t, false, full["projects_truncated"])
	// The store stops at 100 projects under its grouping lock, so only a
	// row written outside it (a restore, or a raised limit) gets here.
	_, err := f.store.Create(t.Context(), "one", "actor", "p-100", "Project")
	require.ErrorIs(t, err, projects.ErrLimit)
	f.exec(t, `WITH project AS (
		INSERT INTO hosting_projects(tenant_id,id,slug,name,created_by) VALUES('one',gen_random_uuid()::text,'p-100','Project','actor')
		RETURNING tenant_id,id)
		INSERT INTO hosting_environments(tenant_id,project_id,id,slug,name,kind)
		SELECT tenant_id,id,gen_random_uuid()::text,'production','Production','production' FROM project`)
	cut := home()
	require.Len(t, cut["projects"], 100)
	require.Equal(t, true, cut["projects_truncated"], "Home must say it left projects out")
}
