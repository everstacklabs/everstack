package apps

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/github"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	lifecycle "github.com/everstacklabs/everstack/internal/orchestrator/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/previewurl"
)

type guest struct {
	files                  map[string]string
	failWrite              bool
	startOutput            string
	address                string
	commands               []string
	failBuild, paused      bool
	broken                 map[string]bool
	units                  map[string]bool
	authenticatedCheckouts int
	checkoutErr            error
}

const sha = "12abcd3412abcd3412abcd3412abcd3412abcd34"

func (g *guest) DialPort(ctx context.Context, id string, port int) (net.Conn, error) {
	if g.broken[id] {
		return nil, errors.New("down")
	}
	return (&net.Dialer{}).DialContext(ctx, "tcp", g.address)
}
func (g *guest) RequireSandboxBilling(string) error {
	if g.paused {
		return errors.New("paused")
	}
	return nil
}
func (g *guest) ConcurrentSandboxLimit(string) int { return 10 }
func (g *guest) ConcurrencyScope(context.Context, string) sandbox.TenantScope {
	return sandbox.SingleTenantScope("t")
}
func (g *guest) CheckoutAuthenticatedGitHubRelease(_ context.Context, _, _, _, _, _ string, access *github.RepositoryAccess, _ func(string)) (string, error) {
	if access == nil {
		return "", errors.New("missing checkout credentials")
	}
	g.authenticatedCheckouts++
	return sha, g.checkoutErr
}
func (g *guest) ReleaseOutputRedactor(context.Context, string, string) func(string) string {
	return func(output string) string { return output }
}

func (g *guest) ReleaseTransportEnabled() bool { return true }
func (g *guest) DialReleaseLink(context.Context, sandbox.ReleaseTarget, []byte) (net.Conn, error) {
	return nil, sandbox.ErrReleaseTarget
}
func (g *guest) InstallReleaseEnvironment(_ context.Context, target sandbox.ReleaseTarget, content []byte) error {
	if g.failWrite || target.TenantID != "t" || target.OwnerRunID != "backend-"+target.SandboxID {
		return errors.New("guest write failed")
	}
	if g.files == nil {
		g.files = map[string]string{}
	}
	path := target.SandboxID + ":/run/evs-releases/" + target.ReleaseID + ".env"
	if len(content) == 0 {
		delete(g.files, path)
		delete(g.units, target.SandboxID+"/evs-release-"+target.ReleaseID+".service")
	} else {
		g.files[path] = string(content)
	}
	return nil
}

func (g *guest) ObserveExec(_ context.Context, _, id string, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	if !g.units[id+"/"+req.Command[len(req.Command)-1]] {
		return &sandbox.ExecResult{ExitCode: 1}, nil
	}
	return &sandbox.ExecResult{}, nil
}

func (g *guest) ExecBySandboxID(_ context.Context, id string, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	args := strings.Join(req.Command, " ")
	g.commands = append(g.commands, id+" "+args)
	if strings.Contains(args, "github_git fetch") {
		return &sandbox.ExecResult{Stdout: sha + "\n"}, nil
	}
	if req.Command[0] == "systemd-run" {
		g.units[id+"/"+strings.TrimPrefix(req.Command[1], "--unit=")] = true
		return &sandbox.ExecResult{Stdout: g.startOutput}, nil
	}
	if req.Command[0] == "systemctl" {
		key := id + "/" + req.Command[len(req.Command)-1]
		if req.Command[1] == "stop" {
			delete(g.units, key)
		}
		if req.Command[1] == "is-active" && !g.units[key] {
			return &sandbox.ExecResult{ExitCode: 1}, nil
		}
	}
	if strings.Contains(args, "npm ci") && g.failBuild {
		return &sandbox.ExecResult{ExitCode: 1}, nil
	}
	return &sandbox.ExecResult{}, nil
}

type records struct{ label string }

func (r records) LookupTXT(context.Context, string) ([]string, error) {
	return []string{"everstack=" + r.label}, nil
}
func (r records) LookupCNAME(context.Context, string) (string, error) {
	return r.label + ".preview.test.", nil
}

func setup(t *testing.T) (*Service, *guest) {
	db := pgscratch.New(t, "releases")
	for _, name := range []string{
		"orchestrator/sandbox/testdata/sandbox_instances.sql",
		"database/migrations/sql/postgres/sandbox_apps_20261212000200/up.sql",
		"database/migrations/sql/postgres/sandbox_app_releases_20261212000300/up.sql",
		"database/migrations/sql/postgres/sandbox_release_details_20261213002000/up.sql",
		"database/migrations/sql/postgres/sandbox_app_release_logs_20261213002100/up.sql",
		"database/migrations/sql/postgres/sandbox_app_release_log_ordinals_20261213002300/up.sql",
		"database/migrations/sql/postgres/sandbox_app_environments_20261213180000/up.sql",
		"database/migrations/sql/postgres/sandbox_app_services_20261213182000/up.sql",
	} {
		b, err := os.ReadFile("../../" + name)
		if err != nil {
			t.Fatal(err)
		}
		pgscratch.MustExec(t, db, string(b))
	}
	pgscratch.MustExec(t, db, `INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image)
 VALUES ('main','main','t','firecracker-agent','img'), ('replica','replica','t','firecracker-agent','img'),('other','other','x','firecracker-agent','img')`,
		`UPDATE sandbox_instances SET config=jsonb_build_object('owner_run_id','backend-'||id)`,
		`CREATE TABLE sandbox_network_activity(tenant_id text,sandbox_id text,direction text,target text,minute timestamptz,count bigint)`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") }))
	t.Cleanup(server.Close)
	g := &guest{address: server.Listener.Addr().String(), broken: map[string]bool{}, units: map[string]bool{}}
	return &Service{DB: db, Runtime: g, Dialer: g, Transport: g, Workers: true, Domain: previewurl.Config{BaseDomain: "preview.test", TLSEnabled: true}}, g
}
func cycle(t *testing.T, s *Service) Deployment {
	t.Helper()
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_apps SET next_check=now()`)
	j, err := s.claim(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.claim(t.Context()); err == nil {
		t.Fatal("double claim")
	}
	s.process(t.Context(), j)
	result, err := s.Status(t.Context(), "t", "main")
	if err != nil {
		t.Fatal(err)
	}
	return result
}
func deployment() Request {
	return Request{Port: 3000, Public: true, KeepRunning: true, HealthPath: "/ready", Source: &Source{Repo: "https://github.com/example/app", Build: "npm ci", Start: "npm start", Ref: "main"}}
}

type blockingDeployments struct {
	*guest
	ctx     context.Context
	started chan string
	unblock chan struct{}
}

func (g *blockingDeployments) RequireSandboxBilling(tenant string) error {
	g.started <- tenant
	if tenant == "tenant-0" {
		select {
		case <-g.ctx.Done():
		case <-g.unblock:
		}
	} else {
		<-g.ctx.Done()
	}
	return errors.New("test deployment finished")
}

func TestPGDeploymentJobsBoundTenantAndGateway(t *testing.T) {
	s, g := setup(t)
	pgscratch.MustExec(t, s.DB, `INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image)
 SELECT 'box-'||tenant||'-'||item,'apps','tenant-'||tenant,'firecracker-agent','img'
 FROM generate_series(0,4) tenant CROSS JOIN generate_series(0,2) item`,
		`INSERT INTO sandbox_apps(sandbox_id,tenant_id,incarnation,run_id,label,port,health_path,keep_running,published,revision,pending_release,next_check)
 SELECT id,tenant_id,workspace_incarnation,workspace_run_id,'label-'||id,3000,'/',false,false,1,'release-'||id,
   now()-interval '1 minute'+row_number() OVER (ORDER BY id)*interval '1 second'
 FROM sandbox_instances WHERE id LIKE 'box-%'`,
		`INSERT INTO sandbox_app_releases(id,app_label,spec,state)
 SELECT pending_release,label,'{}','queued' FROM sandbox_apps`)

	ctx, cancel := context.WithCancel(t.Context())
	runtime := &blockingDeployments{guest: g, ctx: ctx, started: make(chan string, 15), unblock: make(chan struct{})}
	s.Runtime = runtime
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		s.runJobs(ctx)
	}()
	defer func() { cancel(); <-stopped }()
	readStart := func() string {
		t.Helper()
		select {
		case tenant := <-runtime.started:
			return tenant
		case <-time.After(5 * time.Second):
			t.Fatal("expected a deployment job to start")
			return ""
		}
	}

	counts := make(map[string]int)
	for range 8 {
		counts[readStart()]++
	}
	for i := range 4 {
		tenant := fmt.Sprintf("tenant-%d", i)
		if counts[tenant] != 2 {
			t.Fatalf("expected two jobs per tenant with queued work: %v", counts)
		}
	}
	select {
	case tenant := <-runtime.started:
		t.Fatalf("gateway started a ninth job for %s", tenant)
	case <-time.After(250 * time.Millisecond):
	}
	runtime.unblock <- struct{}{}
	if tenant := readStart(); tenant != "tenant-0" {
		t.Fatalf("expected oldest waiting tenant to resume, got %s", tenant)
	}
}

func TestPGCanaryScope(t *testing.T) {
	s, _ := setup(t)
	ctx := t.Context()
	if _, err := s.Deploy(ctx, "t", "main", deployment()); err != nil {
		t.Fatal(err)
	}
	s.CanaryTenant = "x"
	if _, err := s.claim(ctx); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("unexpected build claim: %v", err)
	}
	s.CanaryTenant = "t"
	live := cycle(t, s)
	if _, err := s.Resolve(ctx, live.Label); err != nil {
		t.Fatal(err)
	}
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_app_targets SET next_probe=now(), ready_until=now()+interval '30 seconds'`)
	s.CanaryTenant = "x"
	if _, err := s.Resolve(ctx, live.Label); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("excluded app resolved: %v", err)
	}
	if _, err := s.nextProbe(ctx); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("unexpected probe: %v", err)
	}
	s.CanaryTenant = "t"
	if _, err := s.nextProbe(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestPGReleaseLifecycle(t *testing.T) {
	s, g := setup(t)
	ctx := t.Context()
	req := deployment()
	req.Source.Pool = []string{"other"}
	if _, err := s.Deploy(ctx, "t", "main", req); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	req.Source.Pool = nil
	queued, err := s.Deploy(ctx, "t", "main", req)
	if err != nil || queued.Pending == "" || queued.Published {
		t.Fatalf("%+v %v", queued, err)
	}
	live := cycle(t, s)
	if live.Active != queued.Pending || !live.Published || len(live.Targets) != 1 || !live.Targets[0].Ready || live.History[0].Commit != sha {
		t.Fatalf("%+v", live)
	}
	if _, err := s.Resolve(ctx, live.Label); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Deploy(ctx, "t", "main", req); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	req.Port = 3001
	g.failBuild = true
	if _, err = s.Deploy(ctx, "t", "main", req); err != nil {
		t.Fatal(err)
	}
	failed := cycle(t, s)
	if failed.Active != live.Active || failed.History[0].State != "failed" || failed.Pending != "" {
		t.Fatalf("%+v", failed)
	}
	g.failBuild = false
	g.commands = nil
	clear(g.units)
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET workspace_run_id='replacement' WHERE id='main'`)
	if _, err = s.Resolve(ctx, live.Label); err == nil {
		t.Fatal("served before recovery")
	}
	recovered := cycle(t, s)
	if _, err = s.Resolve(ctx, live.Label); err != nil || recovered.URL != live.URL || !strings.Contains(strings.Join(g.commands, " "), sha) {
		t.Fatalf("recovery %v %v", err, g.commands)
	}
	if _, err = s.Deploy(ctx, "t", "main", Request{Rollback: live.Active, Public: true, Port: 3002}); err != nil {
		t.Fatal(err)
	}
	rolled := cycle(t, s)
	if rolled.Port != 3002 || rolled.Active == live.Active || rolled.History[0].Ref != sha {
		t.Fatalf("rollback %+v", rolled)
	}
	if err = s.Unpublish(ctx, "t", "main"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Resolve(ctx, live.Label); err == nil {
		t.Fatal("served after unpublish")
	}
}
func TestPGDomain(t *testing.T) {
	s, _ := setup(t)
	ctx := t.Context()
	d, err := s.Deploy(ctx, "t", "main", Request{Public: true, Port: 3000})
	if err != nil {
		t.Fatal(err)
	}
	s.DNS = records{"wrong"}
	if _, err := s.setDomain(ctx, "t", "main", "shop.example.com"); !errors.Is(err, ErrDNS) {
		t.Fatal(err)
	}
	s.DNS = records{d.Label}
	for _, name := range []string{"evil.preview.test", "*.test", "127.0.0.1", "api.everstack.ai"} {
		if _, err := s.setDomain(ctx, "t", "main", name); !errors.Is(err, ErrDomain) {
			t.Fatal(name, err)
		}
	}
	if _, err := s.setDomain(ctx, "t", "main", "shop.example.com"); err != nil {
		t.Fatal(err)
	}
	if m, err := s.Resolve(ctx, "shop.example.com"); err != nil || m.SandboxID != "main" {
		t.Fatal(m, err)
	}
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_apps SET verified_until=now()-interval '1 day'`)
	if _, err := s.Resolve(ctx, "shop.example.com"); err == nil {
		t.Fatal("expired domain served")
	}
}
func TestPGScalingAndFailover(t *testing.T) {
	s, _ := setup(t)
	ctx := t.Context()
	req := deployment()
	req.Source.Pool = []string{"replica"}
	if _, err := s.Deploy(ctx, "t", "main", req); err != nil {
		t.Fatal(err)
	}
	d := cycle(t, s)
	release, err := s.Release(ctx, "t", "main", d.Active)
	if err != nil || strings.Join(release.Pool, ",") != "replica" || strings.Join(release.Machines, ",") != "main,replica" ||
		len(d.History) == 0 || strings.Join(d.History[0].Pool, ",") != "replica" {
		t.Fatalf("saved release placement: %+v %v", release, err)
	}
	pgscratch.MustExec(t, s.DB, `INSERT INTO sandbox_network_activity VALUES('t','main','in','3000',date_trunc('minute',now())-interval '1 minute',601)`)
	d = cycle(t, s)
	if len(d.Targets) != 2 || !d.Targets[1].Ready {
		t.Fatalf("did not scale out %+v", d)
	}
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET lifecycle_state='error' WHERE id='main'`)
	m, err := s.Resolve(ctx, d.Label)
	if err != nil || m.SandboxID != "replica" {
		t.Fatal(m, err)
	}
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET lifecycle_state='running' WHERE id='main'`, `DELETE FROM sandbox_network_activity`)
	if !cycle(t, s).Targets[1].Wanted {
		t.Fatal("ignored cooldown")
	}
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_apps SET last_scale=now()-interval '10 minutes'`)
	if cycle(t, s).Targets[1].Wanted {
		t.Fatal("did not scale in")
	}
	var goal string
	if err := s.DB.Get(&goal, `SELECT desired_state FROM sandbox_instances WHERE id='replica'`); err != nil || goal != "sleeping" {
		t.Fatal(err, goal)
	}
}

func TestPGProbeDuringBuild(t *testing.T) {
	s, g := setup(t)
	ctx := t.Context()
	req := deployment()
	if _, err := s.Deploy(ctx, "t", "main", req); err != nil {
		t.Fatal(err)
	}
	live := cycle(t, s)
	req.Port = 3001
	if _, err := s.Deploy(ctx, "t", "main", req); err != nil {
		t.Fatal(err)
	}
	j, err := s.claim(ctx)
	if err != nil {
		t.Fatal(err)
	}
	due := func() func() {
		t.Helper()
		pgscratch.MustExec(t, s.DB, `UPDATE sandbox_app_targets SET ready_until=now()+interval '1 second',next_probe=now()`)
		probe, err := s.nextProbe(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.nextProbe(ctx); err == nil {
			t.Error("double probe claim")
		}
		return probe
	}
	due()()
	var extended bool
	if err = s.DB.Get(&extended, `SELECT ready_until>now()+interval '30 seconds' FROM sandbox_app_targets`); err != nil || !extended {
		t.Fatal(err, extended)
	}
	if route, err := s.Resolve(ctx, live.Label); err != nil || route.Port != 3000 {
		t.Fatal(err, route)
	}
	stale := due()
	s.process(ctx, j)
	g.broken["main"] = true
	stale()
	if route, err := s.Resolve(ctx, live.Label); err != nil || route.Port != 3001 {
		t.Fatal(err, route)
	}
	if !strings.Contains(strings.Join(g.commands, " "), "systemctl stop evs-release-"+live.Active+".service") {
		t.Fatal("old unit left running")
	}
	due()()
	if _, err = s.Resolve(ctx, live.Label); err == nil {
		t.Fatal("dead target is still routed")
	}
}

func TestPGCanceledRelease(t *testing.T) {
	s, g := setup(t)
	ctx := t.Context()
	req := deployment()
	if _, err := s.Deploy(ctx, "t", "main", req); err != nil {
		t.Fatal(err)
	}
	j, err := s.claim(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Unpublish(ctx, "t", "main"); err != nil {
		t.Fatal(err)
	}
	s.process(ctx, j)
	if len(g.commands) > 0 {
		t.Fatal("canceled build launched")
	}
	if _, err := s.Resolve(ctx, j.Label); err == nil {
		t.Fatal("canceled release published")
	}
	if _, err = s.Deploy(ctx, "t", "main", req); err != nil {
		t.Fatal(err)
	}
	g.paused = true
	d := cycle(t, s)
	if d.Published || len(g.commands) > 0 || d.History[0].State != "failed" {
		t.Fatalf("paused release %+v", d)
	}
}

func TestPGPoolEligibility(t *testing.T) {
	s, g := setup(t)
	ctx := t.Context()
	req := deployment()
	req.Source.Pool = []string{"replica"}
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET persistent=true WHERE id='replica'`)
	if _, err := s.Deploy(ctx, "t", "main", req); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET persistent=false WHERE id='replica'`)
	if _, err := s.Deploy(ctx, "t", "main", req); err != nil {
		t.Fatal(err)
	}
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET agent_id='attached' WHERE id='replica'`)
	if d := cycle(t, s); d.Published || d.History[0].State != "failed" {
		t.Fatalf("assigned peer: %+v", d)
	} else if !strings.Contains(strings.Join(g.commands, " "), "systemctl stop evs-release-"+d.History[0].ID+".service") {
		t.Fatal("failed candidate did not release its port")
	}
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET agent_id=NULL WHERE id='replica'`)
	if _, err := s.Deploy(ctx, "t", "main", req); err != nil {
		t.Fatal(err)
	}
	d := cycle(t, s)
	if !d.Published || d.History[0].RPM != 600 || d.History[0].Minimum != 1 {
		t.Fatalf("release: %+v", d)
	}
	cycle(t, s)
	var state string
	if err := s.DB.Get(&state, `SELECT desired_state FROM sandbox_instances WHERE id='replica'`); err != nil || state != "sleeping" {
		t.Fatal(err, state)
	}
}

func TestPGScaleRequiresLiveReplicaAssignment(t *testing.T) {
	s, _ := setup(t)
	ctx := t.Context()
	req := deployment()
	req.Source.Pool = []string{"replica"}
	if _, err := s.Deploy(ctx, "t", "main", req); err != nil {
		t.Fatal(err)
	}
	cycle(t, s)
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_apps SET next_check=now()`)
	j, err := s.claim(ctx)
	if err != nil {
		t.Fatal(err)
	}
	repo := lifecycle.NewRepository(s.DB)
	peer := lifecycle.AppReplica{ID: "replica", Incarnation: j.Config.Machines[1].Incarnation, Tenant: "t", Release: j.Key, Lease: j.Lease}
	scale := func(state string, limit int) error {
		return repo.ScaleAppReplica(ctx, peer, state, limit, sandbox.SingleTenantScope("t"))
	}
	var assignedRun string
	if err := s.DB.Get(&assignedRun, `SELECT run_id FROM sandbox_app_targets WHERE sandbox_id='replica'`); err != nil || assignedRun != "" {
		t.Fatal("standby inherited a run", assignedRun, err)
	}
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET agent_id='claimed' WHERE id='replica'`)
	if err := scale(lifecycle.DesireSleeping, 0); !errors.Is(err, lifecycle.ErrNotFound) {
		t.Fatal("slept an agent's guest", err)
	}
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET agent_id=NULL, lifecycle_state='sleeping',desired_state='sleeping' WHERE id='replica'`)
	if err := scale(lifecycle.DesireRunning, 1); !errors.Is(err, sandbox.ErrConcurrentSandboxLimit) {
		t.Fatal("ignored slot limit", err)
	}
	if err := scale(lifecycle.DesireRunning, 2); err != nil {
		t.Fatal(err)
	}
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET lifecycle_state='sleeping',desired_state='sleeping' WHERE id='replica'`)
	if err := s.Unpublish(ctx, "t", "main"); err != nil {
		t.Fatal(err)
	}
	if err := scale(lifecycle.DesireRunning, sandbox.UnlimitedSandboxLimit); !errors.Is(err, lifecycle.ErrNotFound) {
		t.Fatal("woke a detached guest", err)
	}
	var goal string
	if err := s.DB.Get(&goal, `SELECT desired_state FROM sandbox_instances WHERE id='replica'`); err != nil || goal != "sleeping" {
		t.Fatal(goal, err)
	}
}
