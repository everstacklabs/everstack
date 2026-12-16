package apps

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
)

func workerRequest() Request {
	return Request{Worker: true, KeepRunning: true, Source: &Source{Start: "node consumer.js"}}
}

func requirePrivateWorker(t *testing.T, s *Service, d Deployment) {
	t.Helper()
	require.True(t, d.Worker)
	require.False(t, LabelPattern.MatchString(d.Label))
	require.Empty(t, d.URL)
	require.Empty(t, d.Port)
	require.Empty(t, d.HealthPath)
	require.Empty(t, d.Domain)
	require.False(t, d.Verified)
	for _, release := range d.History {
		require.True(t, release.Worker)
		require.Zero(t, release.Port)
		require.Empty(t, release.HealthPath)
		require.Empty(t, release.Pool)
		require.Equal(t, 1, release.Minimum)
		require.Zero(t, release.RPM)
	}
	for _, host := range []string{d.Label, "app-" + strings.TrimPrefix(d.Label, workerPrefix), "stale.example.com"} {
		m, err := s.Resolve(t.Context(), host)
		require.ErrorIs(t, err, sql.ErrNoRows, host)
		require.Nil(t, m)
	}
}

// A release can exit immediately after execve or be canceled between
// systemd-run and promotion. The unit remains on the simulated VM until the
// runner cleans it, even when the guest reports that it is no longer active.
type workerGuest struct {
	*guest
	started   func()
	exitEarly bool
	samples   int
	delay     time.Duration
}

func (g *workerGuest) ExecBySandboxID(ctx context.Context, id string, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	result, err := g.guest.ExecBySandboxID(ctx, id, req)
	if req.Command[0] == "systemd-run" && g.started != nil {
		g.started()
	}
	return result, err
}

func (g *workerGuest) ObserveExec(ctx context.Context, tenant, id string, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	result, err := g.guest.ObserveExec(ctx, tenant, id, req)
	if req.Command[0] == "systemctl" && req.Command[1] == "is-active" && result.ExitCode == 0 {
		if g.delay > 0 {
			time.Sleep(g.delay)
		}
		g.samples++
		if g.exitEarly && g.samples > 1 {
			result.ExitCode = 1
		}
	}
	return result, err
}

func TestWorkerNeedsContinuousActivity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		vm := &workerGuest{guest: &guest{units: map[string]bool{"main/evs-release-key.service": true}}}
		s := &Service{Runtime: vm}
		start := time.Now()
		require.True(t, s.workerReady(t.Context(), "t", "main", "key"))
		require.Equal(t, 2*time.Second, time.Since(start))
		vm.delay = releaseRestartDelay
		require.False(t, s.workerReady(t.Context(), "t", "main", "key"))
	})
}

func TestPGWorkerValidationAndMode(t *testing.T) {
	s, g := setup(t)
	enableProjects(t, s)
	ctx := t.Context()
	s.Dialer = nil // A worker request must never attempt an HTTP probe.
	deploy := func(req Request, want error) {
		t.Helper()
		_, err := s.Deploy(ctx, "t", "main", req)
		require.ErrorIs(t, err, want)
	}
	for _, change := range []func(*Request){
		func(r *Request) { r.Public = true },
		func(r *Request) { r.KeepRunning = false },
		func(r *Request) { r.Source = nil },
		func(r *Request) { r.Port = 1024 },
		func(r *Request) { r.HealthPath = "/" },
		func(r *Request) { r.Domain = new(string) },
		func(r *Request) { r.Source.Pool = []string{"replica"} },
		func(r *Request) { r.Source.Minimum = 2 },
		func(r *Request) { r.Source.RPM = 1 },
	} {
		req := workerRequest()
		change(&req)
		deploy(req, ErrWorker)
	}
	s.Transport = nil
	deploy(workerRequest(), ErrWorkerRunner)
	s.Transport = g
	// Off until every gateway supports workers, even with a verified runner.
	s.Workers = false
	deploy(workerRequest(), ErrWorkerRunner)
	s.Workers = true
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET backend='docker' WHERE id='main'`)
	deploy(workerRequest(), ErrManagedBackend)
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET backend='firecracker-agent' WHERE id='main'`)
	s.Projects.Instances["x"] = struct{}{}
	_, err := s.Deploy(ctx, "x", "main", workerRequest())
	require.ErrorIs(t, err, ErrUnavailable)
	// Rejected variables must not leave the sandbox reserved for a worker.
	invalid := workerRequest()
	invalid.Variables = &VariablePatch{Version: "stale"}
	_, err = s.Deploy(ctx, "t", "replica", invalid)
	require.ErrorIs(t, err, ErrVariablesUnavailable)
	unassigned, err := s.Status(ctx, "t", "replica")
	require.NoError(t, err)
	require.Empty(t, unassigned.Label)
	queued, err := s.Deploy(ctx, "t", "main", workerRequest())
	require.NoError(t, err)
	requirePrivateWorker(t, s, queued)
	require.False(t, queued.Published)
	require.Equal(t, ReleaseBuilding, queued.State)
	require.Equal(t, "workspace", queued.History[0].Kind)
	deploy(Request{Public: true, Port: 1024}, ErrMode)
	deploy(deployment(), ErrMode)
	deploy(Request{Domain: new(string)}, ErrWorker)
	deploy(workerRequest(), ErrBusy)
	j, err := s.claim(ctx)
	require.NoError(t, err)
	require.NoError(t, s.Unpublish(ctx, "t", "main"))
	s.process(ctx, j)
	require.Empty(t, g.commands)
	deploy(Request{Public: true, Port: 1024}, ErrMode)
	require.Empty(t, g.units)
	// Reject mismatched persisted metadata before executing guest commands.
	_, err = s.Deploy(ctx, "t", "main", workerRequest())
	require.NoError(t, err)
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_app_releases SET spec=spec-'worker' WHERE state='queued'`)
	require.Equal(t, ReleaseFailed, cycle(t, s).State)
	require.Empty(t, g.commands)
	s.Dialer = g
	httpApp, err := s.Deploy(ctx, "t", "replica", Request{Public: true, Port: 1024})
	require.NoError(t, err)
	require.False(t, httpApp.Worker)
	_, err = s.Deploy(ctx, "t", "replica", workerRequest())
	require.ErrorIs(t, err, ErrMode)
	m, err := s.Resolve(ctx, httpApp.Label)
	require.NoError(t, err)
	require.Equal(t, 1024, m.Port)
}

func TestPGWorkerPrivateLifecycle(t *testing.T) {
	s, g := setup(t)
	enableProjects(t, s)
	ctx := t.Context()
	s.Dialer = nil
	vm := &workerGuest{guest: g}
	s.Runtime = vm
	queued, err := s.Deploy(ctx, "t", "main", workerRequest())
	require.NoError(t, err)
	vm.started = func() {
		d, err := s.Status(ctx, "t", "main")
		require.NoError(t, err)
		require.Equal(t, queued.Pending, d.Pending)
		require.False(t, d.Published)
		requirePrivateWorker(t, s, d)
	}
	d := cycle(t, s)
	vm.started = nil
	requirePrivateWorker(t, s, d)
	require.Equal(t, queued.Pending, d.Active)
	require.True(t, d.Published && d.KeepRunning && *d.Healthy)
	require.Len(t, d.Targets, 1)
	require.True(t, d.Targets[0].Wanted && d.Targets[0].Ready)
	require.GreaterOrEqual(t, vm.samples, 3)
	require.Len(t, g.files, 1)
	commands := strings.Join(g.commands, "\n")
	require.Contains(t, commands, "--uid=sandbox")
	require.Contains(t, commands, "--property=EnvironmentFile=/run/evs-releases/"+d.Active+".env")
	require.NotContains(t, commands, "--setenv=PORT")
	require.NotContains(t, commands, "s.bind(")
	s.CheckHealth(ctx, "main", &d)
	release, err := s.Release(ctx, "t", "main", d.Active)
	require.NoError(t, err)
	require.True(t, release.Worker)
	require.Equal(t, ReleaseLive, release.State)
	targets, err := s.followTargets(ctx, "")
	require.NoError(t, err)
	require.Len(t, targets, 1)
	require.Equal(t, d.Active, targets[0].Release)
	// A stale or erroneously verified custom alias must still fail closed.
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_apps SET custom_domain='stale.example.com',verified_until=now()+interval '1 day'`)
	domain := "stale.example.com"
	_, err = s.Deploy(ctx, "t", "main", Request{Domain: &domain})
	require.ErrorIs(t, err, ErrWorker)
	probe := func(healthy bool) {
		t.Helper()
		pgscratch.MustExec(t, s.DB, `UPDATE sandbox_app_targets SET next_probe=now(),ready_until=now()+interval '30 seconds'`)
		run, err := s.nextProbe(ctx)
		require.NoError(t, err)
		run()
		status, err := s.Status(ctx, "t", "main")
		require.NoError(t, err)
		requirePrivateWorker(t, s, status)
		require.Equal(t, healthy, *status.Healthy)
	}
	probe(true)
	clear(g.units)
	probe(false)
	// A single successful sample during a same-boot restart is insufficient.
	g.units["main/evs-release-"+d.Active+".service"] = true
	vm.samples, vm.exitEarly = 0, true
	require.Equal(t, ReleaseUnhealthy, cycle(t, s).State)
	require.Empty(t, g.units)
	vm.exitEarly = false
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET workspace_run_id='next-run' WHERE id='main'`)
	recovered := cycle(t, s)
	requirePrivateWorker(t, s, recovered)
	require.Equal(t, d.Active, recovered.Active)
	require.Equal(t, ReleaseLive, recovered.State)
	require.Len(t, g.units, 1)
	// Workspace sources can be replayed, but there is no immutable Git
	// snapshot to roll back to. A failed replacement must spare the old unit.
	_, err = s.Deploy(ctx, "t", "main", Request{Worker: true, Rollback: recovered.Active})
	require.ErrorIs(t, err, ErrUnavailable)
	replay, err := s.Deploy(ctx, "t", "main", Request{Worker: true, Redeploy: recovered.Active})
	require.NoError(t, err)
	vm.samples, vm.exitEarly = 0, true
	failed := cycle(t, s)
	requirePrivateWorker(t, s, failed)
	require.Equal(t, recovered.Active, failed.Active)
	require.Equal(t, replay.Pending, failed.History[0].ID)
	require.Equal(t, ReleaseFailed, failed.History[0].State)
	require.Len(t, g.units, 1)
	require.True(t, g.units["main/evs-release-"+recovered.Active+".service"])
	require.NoError(t, s.Unpublish(ctx, "t", "main"))
	stopped, err := s.Status(ctx, "t", "main")
	require.NoError(t, err)
	requirePrivateWorker(t, s, stopped)
	require.False(t, stopped.Published || stopped.KeepRunning)
	require.Equal(t, ReleaseRetired, stopped.History[1].State)
	require.Empty(t, stopped.Active)
	require.Empty(t, g.files)
	require.Empty(t, g.units)
}

func TestPGWorkerCanceledOrExitedDuringStart(t *testing.T) {
	for _, action := range []string{"unpublish", "exit", "paused"} {
		t.Run(action, func(t *testing.T) {
			s, g := setup(t)
			enableProjects(t, s)
			ctx := t.Context()
			vm := &workerGuest{guest: g}
			s.Runtime, s.Dialer = vm, nil
			switch action {
			case "unpublish":
				vm.started = func() { require.NoError(t, s.Unpublish(ctx, "t", "main")) }
			case "exit":
				vm.exitEarly = true
			case "paused":
				g.paused = true
			}
			_, err := s.Deploy(ctx, "t", "main", workerRequest())
			require.NoError(t, err)
			d := cycle(t, s)
			requirePrivateWorker(t, s, d)
			require.Empty(t, d.Active)
			require.Empty(t, d.Pending)
			require.False(t, d.Published)
			require.Empty(t, g.units)
			require.Empty(t, g.files)
			switch action {
			case "unpublish":
				require.Equal(t, ReleaseRetired, d.State)
			case "exit":
				require.Greater(t, vm.samples, 1)
				require.Equal(t, ReleaseFailed, d.State)
				require.Contains(t, d.History[0].Detail, "did not stay running")
			case "paused":
				require.Equal(t, ReleaseFailed, d.State)
				require.Empty(t, g.commands)
			}
		})
	}
}

func TestPGWorkerCleanupRetriesWithoutVariables(t *testing.T) {
	s, g := setup(t)
	enableProjects(t, s)
	ctx := t.Context()
	vm := &cleanupGuest{guest: g, failStop: true}
	s.Runtime, s.Transport, s.Dialer = vm, vm, nil
	q, err := s.Deploy(ctx, "t", "main", workerRequest())
	require.NoError(t, err)
	active := cycle(t, s)
	require.Equal(t, q.Pending, active.Active)
	// A lost promotion acknowledgement cannot cancel a live worker.
	var lease string
	require.NoError(t, s.DB.GetContext(ctx, &lease, `SELECT lease FROM sandbox_app_runtime_units WHERE release_id=$1`, active.Active))
	s.cancelUnit(ctx, job{Tenant: "t", Label: active.Label, Key: active.Active, Lease: lease}, "main")
	require.Empty(t, vm.stops)
	require.NoError(t, s.Unpublish(ctx, "t", "main"))
	require.Len(t, vm.stops, 1)
	require.Len(t, g.units, 1)
	require.Equal(t, q.Pending, vm.stops[0].ReleaseID)
	require.Equal(t, "backend-main", vm.stops[0].OwnerRunID)
	pgscratch.MustExec(t, s.DB, `DELETE FROM sandbox_app_releases`, `UPDATE sandbox_app_runtime_units SET next_check=now() WHERE cleanup`)
	vm.failStop = false
	s.reapUnits(ctx, "", "")
	require.Len(t, vm.stops, 2)
	require.Empty(t, g.units)
	require.Empty(t, g.files)
}

func TestPGWorkerLinkedRedeployAndRollback(t *testing.T) {
	s, g, _, pg, rd := withServices(t)
	enableProjects(t, s)
	ctx := t.Context()
	vm := &linkVM{guest: g, links: map[string]ssh.Conn{}}
	s.Transport, s.Dialer = vm, nil
	startSupervisor(t, s)
	req := workerRequest()
	req.Source.Repo = deployment().Source.Repo
	req.Source.Build = "npm ci"
	req.Variables = &VariablePatch{Set: []VariableInput{
		serviceVariable(appservices.Postgres, pg.ID), serviceVariable(appservices.Redis, rd.ID),
		variable("TOKEN", "worker-private", true),
	}}
	g.startOutput = "worker-private"
	_, err := s.Deploy(ctx, "t", "main", req)
	require.NoError(t, err)
	first := cycle(t, s)
	requirePrivateWorker(t, s, first)
	require.Equal(t, ReleaseLive, first.State, first.History[0].Detail)
	require.Equal(t, "github", first.History[0].Kind)
	require.Equal(t, sha, first.History[0].CommitSHA)
	var grants []linkGrant
	require.NoError(t, s.DB.SelectContext(ctx, &grants, supervisedLinks, "t", false, maxLinks, nil))
	require.Empty(t, grants)
	require.NoError(t, s.DB.SelectContext(ctx, &grants, supervisedLinks, "t", false, maxLinks, s.hostingInstances()))
	require.Len(t, grants, 1)
	pgStream := openDatabase(t, vm.link("main", first.Active), appservices.Postgres)
	redisStream := openDatabase(t, vm.link("main", first.Active), appservices.Redis)
	vars, err := s.Variables(ctx, "t", "main")
	require.NoError(t, err)
	logs, err := s.ReleaseLogs(ctx, "t", "main", first.Active, "")
	require.NoError(t, err)
	encoded, err := json.Marshal([]any{first, vars, logs})
	require.NoError(t, err)
	require.NotContains(t, string(encoded)+strings.Join(g.commands, " "), "worker-private")
	require.Contains(t, string(encoded), "[REDACTED]")
	change := &VariablePatch{Version: vars.Version, Set: []VariableInput{variable("TOKEN", "new-token", true)}}
	for _, bad := range []Request{
		{Public: true, Redeploy: first.Active, Port: 3001, Variables: change},
		{Public: true, Rollback: first.Active, Port: 3001},
		{Worker: true, Public: true, Rollback: first.Active},
		{Worker: true, Port: 3001, Redeploy: first.Active, Variables: change},
		{Worker: true, HealthPath: "/ready", Rollback: first.Active},
	} {
		_, err = s.Deploy(ctx, "t", "main", bad)
		require.Error(t, err)
	}
	_, err = s.Deploy(ctx, "t", "main", Request{Worker: true, Redeploy: first.Active})
	require.ErrorIs(t, err, ErrVariablesChanged)
	queued, err := s.Deploy(ctx, "t", "main", Request{Worker: true, Redeploy: first.Active, Variables: change})
	require.NoError(t, err)
	requirePrivateWorker(t, s, queued)
	require.Equal(t, first.Active, queued.Active)
	require.Equal(t, sha, queued.History[0].Ref)
	pingDatabase(t, pgStream)
	second := cycle(t, s)
	requirePrivateWorker(t, s, second)
	require.Equal(t, queued.Pending, second.Active, second.History[0].Detail)
	expectRevoked(t, pgStream)
	expectRevoked(t, redisStream)
	require.Len(t, g.units, 1)
	require.Len(t, g.files, 1)
	current, err := s.Variables(ctx, "t", "main")
	require.NoError(t, err)
	require.NotEqual(t, current.Version, vars.Version)
	_, err = s.Deploy(ctx, "t", "main", Request{Worker: true, Rollback: first.Active, Variables: &VariablePatch{Version: current.Version}})
	require.NoError(t, err)
	restored := cycle(t, s)
	requirePrivateWorker(t, s, restored)
	require.Equal(t, ReleaseLive, restored.State)
	require.NotEqual(t, second.Active, restored.Active)
	require.Equal(t, sha, restored.History[0].Ref)
	require.Len(t, g.units, 1)
	require.Len(t, g.files, 1)
	for _, content := range g.files {
		require.Contains(t, content, "new-token")
		require.NotContains(t, content, "worker-private")
	}
	rollbackStream := openDatabase(t, vm.link("main", restored.Active), appservices.Redis)
	require.NoError(t, s.Unpublish(ctx, "t", "main"))
	expectRevoked(t, rollbackStream)
	require.Empty(t, g.units)
	require.Empty(t, g.files)
}
