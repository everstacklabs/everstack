package apps

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

// Old gateway layouts include port-only, Git, worker, linked and push specs.
// Generate the original bytes independently of the optional extension fields.
func TestLegacySpecBytes(t *testing.T) {
	type legacy struct {
		Source
		Push            *pushMarker `json:"push,omitempty"`
		PushBoot        string      `json:"push_boot,omitempty"`
		Worker          bool        `json:"worker,omitempty"`
		HostingActor    string      `json:"hosting_actor,omitempty"`
		VariableVersion string      `json:"variable_version,omitempty"`
		Linked          bool        `json:"linked,omitempty"`
		VariableChanges []string    `json:"variable_changes,omitempty"`
		Port            int
		Health          string
		Machines        []machine
	}
	for _, row := range []legacy{
		{}, {Port: 3000, Health: "/"},
		{Source: *deployment().Source, Port: 3000, Health: "/ready", Machines: []machine{{ID: "main", Incarnation: "inc"}}},
		{Source: Source{Start: "exec ./worker", Minimum: 1}, Worker: true, HostingActor: "user", Machines: []machine{{ID: "worker", Incarnation: "inc"}}},
		{Source: *deployment().Source, Linked: true, VariableVersion: "v", VariableChanges: []string{"DATABASE_URL"}, Machines: []machine{}},
		{Source: *deployment().Source, Push: &pushMarker{Tenant: "t", Rule: "rule", Run: "run", SHA: sha}, PushBoot: "boot"},
	} {
		raw, err := json.Marshal(row)
		require.NoError(t, err)
		var decoded spec
		require.NoError(t, json.Unmarshal(raw, &decoded))
		got, err := json.Marshal(decoded)
		require.NoError(t, err)
		require.Equal(t, string(raw), string(got))
	}
}

func TestSpecReaders(t *testing.T) {
	var keys SpecKeys
	want := []string{"artifact", "bucket_links", "build_settings", "hosting_plan", "preview", "private_network", "ship"}
	cfg := spec{Source: *deployment().Source, Port: 3000, Health: "/ready", Machines: []machine{{ID: "main", Incarnation: "inc"}}, Requires: want}
	raw := json.RawMessage(`{"schema_version":1}`)
	cfg.Artifact, cfg.BucketLinks, cfg.BuildSettings, cfg.HostingPlan, cfg.Preview, cfg.PrivateNetwork, cfg.Ship = raw, raw, raw, raw, raw, raw, raw
	b, err := json.Marshal(cfg)
	require.NoError(t, err)
	var persisted spec
	require.NoError(t, json.Unmarshal(b, &persisted))
	require.Equal(t, cfg, persisted)
	calls := 0
	reader := SpecKey{Owner: "test", Validate: func(data json.RawMessage, flat SpecView) error {
		require.Equal(t, raw, data)
		require.Equal(t, SpecView{Build: cfg.Build, Start: cfg.Start, Ref: "main", Port: 3000, Health: "/ready", Machines: []string{"main"}}, flat)
		data[0] = 'x'
		flat.Machines[0] = "other"
		calls++
		return nil
	}}
	for _, key := range want {
		keys.Register(key, reader)
	}
	require.Panics(t, func() { keys.Register("artifact", reader) })
	require.Panics(t, func() { keys.Register("push", reader) })
	require.Equal(t, want, keys.names())
	require.NoError(t, keys.validatePending(persisted))
	require.Equal(t, len(want), calls)
	require.Equal(t, cfg, persisted)
	for _, bad := range []spec{
		{Requires: []string{"unknown"}},
		{Requires: []string{"ship"}},
		{Requires: []string{"ship", "ship"}, Ship: raw},
		{Requires: []string{"ship"}, Ship: json.RawMessage("null")},
		{Ship: json.RawMessage("[]")},
	} {
		require.ErrorIs(t, keys.validatePending(bad), ErrSpec)
	}
	var late SpecKeys
	require.NoError(t, late.validatePending(spec{}))
	require.Panics(t, func() { late.Register("ship", reader) })
}

func TestPGRequiredSpecReaders(t *testing.T) {
	s, g := setup(t)
	ctx := t.Context()
	d, err := s.Deploy(ctx, "t", "main", deployment())
	require.NoError(t, err)
	for _, requires := range []string{`["new_key"]`, `["build_settings"]`, `null`, `"build_settings"`, `[1]`} {
		_, err = s.DB.Exec(`UPDATE sandbox_app_releases SET spec=spec||jsonb_build_object('requires',$1::jsonb,'build_settings','{}'::jsonb) WHERE id=$2`, requires, d.Pending)
		require.NoError(t, err)
		_, err = s.claim(ctx)
		require.ErrorIs(t, err, sql.ErrNoRows)
		var untouched bool
		require.NoError(t, s.DB.Get(&untouched, `SELECT lease IS NULL AND lease_until IS NULL AND pending_release=$1 FROM sandbox_apps WHERE tenant_id='t' AND sandbox_id='main'`, d.Pending))
		require.True(t, untouched)
	}
	_, err = s.DB.Exec(`UPDATE sandbox_app_releases SET spec=spec||'{"requires":["build_settings"]}'::jsonb WHERE id=$1`, d.Pending)
	require.NoError(t, err)
	// A skipped candidate must not starve an unrelated release.
	other, err := s.Deploy(ctx, "t", "replica", deployment())
	require.NoError(t, err)
	j, err := s.claim(ctx)
	require.NoError(t, err)
	require.Equal(t, other.Pending, j.Key)
	require.NoError(t, s.Unpublish(ctx, "t", "replica"))
	// A newer reader rejects a bad payload, then accepts a corrected one.
	next := *s
	next.SpecKeys = SpecKeys{}
	next.SpecKeys.Register("build_settings", SpecKey{Owner: "build", Validate: func(raw json.RawMessage, flat SpecView) error {
		var r struct{ Start string }
		if json.Unmarshal(raw, &r) != nil || r.Start != flat.Start {
			return errors.New("private validator detail")
		}
		return nil
	}})
	_, err = next.claim(ctx)
	require.ErrorIs(t, err, ErrSpec)
	require.Empty(t, g.commands)
	var rejected bool
	require.NoError(t, s.DB.Get(&rejected, `SELECT state='failed' AND detail='Invalid release settings.' FROM sandbox_app_releases WHERE id=$1`, d.Pending))
	require.True(t, rejected)
	d, err = next.Deploy(ctx, "t", "main", deployment())
	require.NoError(t, err)
	_, err = s.DB.Exec(`UPDATE sandbox_app_releases SET spec=spec||'{"requires":["build_settings"],"build_settings":{"Start":"npm start"}}'::jsonb WHERE id=$1`, d.Pending)
	require.NoError(t, err)
	live := cycle(t, &next)
	require.Equal(t, d.Pending, live.Active)
	// A rolled-back reader can recover the live release but cannot turn it
	// into a fresh, unchecked candidate by dropping its required settings.
	clear(g.units)
	g.commands = nil
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET workspace_run_id='new' WHERE id='main'`)
	recovered := cycle(t, s)
	require.Equal(t, live.Active, recovered.Active)
	require.Contains(t, strings.Join(g.commands, " "), sha)
	_, err = s.Deploy(ctx, "t", "main", Request{Rollback: live.Active, Public: true, Port: 3001})
	require.ErrorIs(t, err, ErrSpec)
}

func TestPGIncompatiblePendingAllowsLiveRecovery(t *testing.T) {
	s, g := setup(t)
	ctx := t.Context()
	_, err := s.Deploy(ctx, "t", "main", deployment())
	require.NoError(t, err)
	live := cycle(t, s)
	req := deployment()
	req.Port = 3001
	d, err := s.Deploy(ctx, "t", "main", req)
	require.NoError(t, err)
	_, err = s.DB.Exec(`UPDATE sandbox_app_releases SET spec=spec||'{"requires":["build_settings"],"build_settings":{}}'::jsonb WHERE id=$1`, d.Pending)
	require.NoError(t, err)
	clear(g.units)
	g.commands = nil
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET workspace_run_id='new-boot' WHERE id='main'`)
	j, err := s.claim(ctx)
	require.NoError(t, err)
	require.False(t, j.Pending)
	require.Equal(t, live.Active, j.Key)
	// A failed recovery leaves the old run on the target. That stale boot
	// must not cause the controller to immediately reacquire the same lease.
	g.paused = true
	s.process(ctx, j)
	_, err = s.claim(ctx)
	require.ErrorIs(t, err, sql.ErrNoRows)
	g.paused = false
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_apps SET next_check=now() WHERE tenant_id='t'`)
	j, err = s.claim(ctx)
	require.NoError(t, err)
	require.Equal(t, live.Active, j.Key)
	s.process(ctx, j)
	got, err := s.Status(ctx, "t", "main")
	require.NoError(t, err)
	require.Equal(t, live.Active, got.Active)
	require.Equal(t, d.Pending, got.Pending)
	require.True(t, got.Targets[0].Ready)
	require.Contains(t, strings.Join(g.commands, " "), sha)
	var untouched bool
	require.NoError(t, s.DB.Get(&untouched, `SELECT state='queued' AND commit_sha='' FROM sandbox_app_releases WHERE id=$1`, d.Pending))
	require.True(t, untouched)
	// Give an upgraded reader the next turn without waiting for a probe.
	_, err = s.claim(ctx)
	require.ErrorIs(t, err, sql.ErrNoRows)
	next := *s
	next.SpecKeys = SpecKeys{}
	next.SpecKeys.Register("build_settings", SpecKey{Owner: "settings", Validate: func(json.RawMessage, SpecView) error { return nil }})
	j, err = next.claim(ctx)
	require.NoError(t, err)
	require.True(t, j.Pending)
	require.Equal(t, d.Pending, j.Key)
}

func TestPGMalformedCandidateLeavesLiveRecoverable(t *testing.T) {
	s, g := setup(t)
	ctx := t.Context()
	_, err := s.Deploy(ctx, "t", "main", deployment())
	require.NoError(t, err)
	live := cycle(t, s)
	for i, invalid := range []string{`{"start":123}`, `{"worker":true}`} {
		req := deployment()
		req.Port = 3001
		d, err := s.Deploy(ctx, "t", "main", req)
		require.NoError(t, err)
		_, err = s.DB.Exec(`UPDATE sandbox_app_releases SET spec=spec||$1::jsonb WHERE id=$2`, invalid, d.Pending)
		require.NoError(t, err)
		_, err = s.DB.Exec(`UPDATE sandbox_instances SET workspace_run_id=$1 WHERE id='main'`, []string{"boot-2", "boot-3"}[i])
		require.NoError(t, err)
		clear(g.units)
		g.commands = nil
		candidate, err := s.claim(ctx)
		if err == nil {
			require.Equal(t, d.Pending, candidate.Key)
			s.process(ctx, candidate)
		} else {
			require.ErrorIs(t, err, ErrSpec)
		}
		require.Empty(t, g.commands)
		var failed bool
		require.NoError(t, s.DB.Get(&failed, `SELECT a.pending_release IS NULL AND a.lease IS NULL AND r.state='failed'
 FROM sandbox_apps a JOIN sandbox_app_releases r ON r.app_label=a.label WHERE a.tenant_id='t' AND r.id=$1`, d.Pending))
		require.True(t, failed, invalid)
		got := cycle(t, s)
		require.Equal(t, live.Active, got.Active)
		require.True(t, got.Targets[0].Ready)
		require.Contains(t, strings.Join(g.commands, " "), sha)
	}
}

func TestPGRetireUsesOnlyCleanupFields(t *testing.T) {
	s, g := setup(t)
	ctx := t.Context()
	pgscratch.MustExec(t, s.DB, `INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image)
 VALUES ('r2','r2','t','firecracker-agent','img'),('r3','r3','t','firecracker-agent','img')`)
	var targets []machine
	require.NoError(t, s.DB.Select(&targets, `SELECT id, workspace_incarnation AS incarnation FROM sandbox_instances ORDER BY id`))
	require.Len(t, targets, 5)
	const old = "3eeadb9b-14c6-4713-8ad3-d85fc61bd311"
	unit := "/evs-release-" + old + ".service"
	for _, m := range targets {
		g.units[m.ID+unit] = true
	}
	payload, err := json.Marshal(map[string]any{"Machines": targets, "requires": "bad", "start": 7})
	require.NoError(t, err)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	s.stopRetired(canceled, job{Tenant: "t"}, old, payload)
	require.Equal(t, map[string]bool{"other" + unit: true}, g.units)
}

func TestPGMalformedLiveDoesNotStarveOtherInstances(t *testing.T) {
	s, _ := setup(t)
	ctx := t.Context()
	_, err := s.Deploy(ctx, "t", "main", deployment())
	require.NoError(t, err)
	live := cycle(t, s)
	other, err := s.Deploy(ctx, "x", "other", deployment())
	require.NoError(t, err)
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_apps SET next_check=now()-interval '1 hour' WHERE tenant_id='t'`)
	for _, raw := range []string{`null`, `"bad"`, `42`, `[]`} {
		_, err = s.DB.Exec(`UPDATE sandbox_app_releases SET spec=$2::jsonb WHERE id=$1`, live.Active, raw)
		require.NoError(t, err)
		j, err := s.claim(ctx)
		require.NoError(t, err)
		require.Equal(t, "x", j.Tenant)
		require.Equal(t, other.Pending, j.Key)
		pgscratch.MustExec(t, s.DB, `UPDATE sandbox_apps SET lease=NULL,lease_until=NULL WHERE tenant_id='x'`)
	}
}

func TestPGIncompleteCandidateFailsBeforeGuestWork(t *testing.T) {
	s, g := setup(t)
	ctx := t.Context()
	d, err := s.Deploy(ctx, "t", "main", deployment())
	require.NoError(t, err)
	_, err = s.DB.Exec(`UPDATE sandbox_app_releases SET spec='{}'::jsonb WHERE id=$1`, d.Pending)
	require.NoError(t, err)
	j, err := s.claim(ctx)
	require.NoError(t, err)
	require.NotPanics(t, func() { s.process(ctx, j) })
	require.Empty(t, g.commands)
	var failed bool
	require.NoError(t, s.DB.Get(&failed, `SELECT state='failed' FROM sandbox_app_releases WHERE id=$1`, d.Pending))
	require.True(t, failed)
}

type minimumHook func(context.Context, *sqlx.Tx, string, string) (int, bool, error)

func (f minimumHook) MinimumOverride(ctx context.Context, tx *sqlx.Tx, tenant, label string) (int, bool, error) {
	return f(ctx, tx, tenant, label)
}

func TestPGReleaseGuards(t *testing.T) {
	s, _ := setup(t)
	p := enableProjects(t, s)
	admin := projectUser(t.Context(), "admin")
	require.NoError(t, placeMachine(admin, s, p, "main"))
	var placement string
	require.NoError(t, s.DB.Get(&placement, "SELECT placement_id FROM hosting_placements WHERE tenant_id='t' AND sandbox_id='main'"))
	var checks []ReleaseCheck
	block := true
	guard := func(ctx context.Context, tx *sqlx.Tx, c ReleaseCheck) error {
		require.Equal(t, "t", c.Tenant)
		require.Equal(t, "main", c.Origin)
		require.Equal(t, placement, c.Placement)
		var pending string
		require.NoError(t, tx.GetContext(ctx, &pending, "SELECT pending_release FROM sandbox_apps WHERE tenant_id=$1 AND label=$2", c.Tenant, c.Label))
		require.NotEmpty(t, pending)
		checks = append(checks, c)
		if block {
			return projects.ErrBusy
		}
		return nil
	}
	s.ReleaseGuards.Add("first", guard)
	require.Panics(t, func() { s.ReleaseGuards.Add("first", guard) })
	s.ReleaseGuards.Add("last", func(context.Context, *sqlx.Tx, ReleaseCheck) error { require.False(t, block); return nil })
	_, err := s.Deploy(projectUser(t.Context(), "member"), "t", "main", deployment())
	require.ErrorIs(t, err, projects.ErrForbidden)
	require.Empty(t, checks)
	_, err = s.Deploy(admin, "t", "main", deployment())
	require.ErrorIs(t, err, projects.ErrBusy)
	require.Len(t, checks, 1)
	require.Equal(t, ActionDeploy, checks[0].Action)
	require.Panics(t, func() { s.ReleaseGuards.Add("late", guard) })
	var count int
	require.NoError(t, s.DB.Get(&count, "SELECT count(*) FROM sandbox_apps WHERE tenant_id='t' AND pending_release IS NOT NULL"))
	require.Zero(t, count)
	require.NoError(t, s.DB.Get(&count, "SELECT count(*) FROM sandbox_app_releases"))
	require.Zero(t, count)
	block = false
	override := true
	s.ScaleOverrides = minimumHook(func(_ context.Context, tx *sqlx.Tx, tenant, label string) (int, bool, error) {
		require.NotNil(t, tx)
		require.Equal(t, "t", tenant)
		require.NotEmpty(t, label)
		return 2, override, nil
	})
	_, err = s.Deploy(admin, "t", "main", deployment())
	require.ErrorIs(t, err, ErrScaleOverridden)
	override = false
	_, err = s.Deploy(admin, "t", "main", deployment())
	require.NoError(t, err)
	live := cycle(t, s)
	_, err = s.Deploy(admin, "t", "main", Request{Rollback: live.Active, Public: true, Port: 3001})
	require.NoError(t, err)
	require.Equal(t, ActionRollback, checks[len(checks)-1].Action)
}
