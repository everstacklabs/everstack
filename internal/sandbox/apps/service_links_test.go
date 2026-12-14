package apps

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/everstacklabs/everstack/internal/sandbox/servicelink"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
	"golang.org/x/time/rate"
)

type serviceDriver struct {
	appservices.Driver
	dials       atomic.Int32
	unavailable atomic.Bool
}

func (d *serviceDriver) Dial(_ context.Context, r appservices.Resource) (net.Conn, error) {
	if r.Tenant != "t" || len(r.Password) != 64 || r.VolumeUID != "uid-"+r.ID || d.unavailable.Load() {
		return nil, errors.New("unexpected resource")
	}
	d.dials.Add(1)
	a, b := net.Pipe()
	go func() { defer b.Close(); _, _ = io.Copy(b, b) }()
	return a, nil
}

func serviceVariable(kind, id string) VariableInput {
	secret := true
	return VariableInput{Name: appservices.Variable(kind), ServiceID: id, Secret: &secret}
}

func withServices(t *testing.T) (*Service, *guest, *serviceDriver, appservices.Info, appservices.Info) {
	t.Helper()
	s, g := variableService(t)
	d := &serviceDriver{}
	s.Databases = &appservices.Manager{DB: s.DB, Cipher: s.Cipher, Driver: d, Tenant: "t", Limit: 4, StorageGiB: 1,
		Authorize:   func(context.Context, string, appservices.Action) bool { return true },
		CheckAccess: func(context.Context, string) (bool, error) { return true, nil }}
	pg, err := s.Databases.Create(t.Context(), "t", "primary", appservices.Postgres)
	require.NoError(t, err)
	rd, err := s.Databases.Create(t.Context(), "t", "sessions", appservices.Redis)
	require.NoError(t, err)
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_app_services SET status='ready',volume_uid='uid-'||id`)
	return s, g, d, pg, rd
}

func TestPGLinkedVariablesAndUnpublishedDetach(t *testing.T) {
	s, _, _, pg, rd := withServices(t)
	ctx := t.Context()
	req := deployment()
	req.Variables = &VariablePatch{}
	for _, v := range []VariableInput{
		{Name: "DATABASE_URL", ServiceID: pg.ID}, {Name: "OTHER", ServiceID: pg.ID, Secret: boolPtr(true)},
		{Name: "DATABASE_URL", ServiceID: pg.ID, Secret: boolPtr(false)},
		{Name: "REDIS_URL", ServiceID: rd.ID, Secret: boolPtr(true), Value: new(string)},
		serviceVariable(appservices.Postgres, "invalid"),
	} {
		p := &VariablePatch{Set: []VariableInput{v}}
		require.ErrorIs(t, p.validate(), ErrVariables)
	}
	req.Variables.Set = []VariableInput{serviceVariable(appservices.Postgres, rd.ID)}
	_, err := s.Deploy(ctx, "t", "main", req)
	require.ErrorIs(t, err, appservices.ErrReference)
	req.Variables.Set = []VariableInput{serviceVariable(appservices.Postgres, pg.ID), serviceVariable(appservices.Redis, rd.ID)}
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_app_services SET status='provisioning' WHERE kind='redis'`)
	_, err = s.Deploy(ctx, "t", "main", req)
	require.ErrorIs(t, err, appservices.ErrReference)
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_app_services SET status='ready',volume_uid='uid-'||id`)
	d, err := s.Deploy(ctx, "t", "main", req)
	require.NoError(t, err)
	state, err := s.Variables(ctx, "t", "main")
	require.NoError(t, err)
	require.Len(t, state.Variables, 2)
	require.Equal(t, pg.ID, state.Variables[0].ServiceID)
	require.Nil(t, state.Variables[0].Value)
	require.True(t, state.Variables[0].Secret)
	require.Equal(t, rd.ID, state.Variables[1].ServiceID)
	env, err := s.releaseEnvironment(ctx, "t", d.Label, state.Version, d.Pending)
	require.NoError(t, err)
	require.Contains(t, env[0].Value, "postgresql://app:")
	require.Contains(t, env[1].Value, "redis://app:")
	require.Contains(t, env[1].Value, servicelink.Loopback(d.Pending)+":6379")
	require.NotContains(t, env.redactor()(env[1].Value), env[1].Value)
	var spec string
	require.NoError(t, s.DB.Get(&spec, `SELECT spec::text FROM sandbox_app_releases WHERE id=$1`, d.Pending))
	require.NotContains(t, spec, pg.ID)
	require.NotContains(t, spec, "postgresql:")
	require.ErrorIs(t, s.Databases.Retire(ctx, "t", pg.ID, pg.Name), appservices.ErrLinked)
	patch := VariablePatch{Version: state.Version, Remove: []string{"DATABASE_URL", "REDIS_URL"}}
	require.ErrorIs(t, s.DetachServices(ctx, "t", "main", patch), ErrChanged)
	require.NoError(t, s.Unpublish(ctx, "t", "main"))
	require.ErrorIs(t, s.Databases.Retire(ctx, "t", pg.ID, pg.Name), appservices.ErrLinked)
	authorize := s.Databases.Authorize
	s.Databases.Authorize = func(context.Context, string, appservices.Action) bool { return false }
	req.Variables = &VariablePatch{Version: state.Version}
	_, err = s.Deploy(ctx, "t", "main", req)
	require.ErrorIs(t, err, appservices.ErrForbidden)
	require.ErrorIs(t, s.DetachServices(ctx, "t", "main", patch), appservices.ErrForbidden)
	s.Databases.Authorize = authorize
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_app_services SET status='suspended'`)
	patch.Remove = []string{"DATABASE_URL"}
	require.NoError(t, s.DetachServices(ctx, "t", "main", patch))
	require.ErrorIs(t, s.DetachServices(ctx, "t", "main", patch), ErrVariablesChanged)
	require.NoError(t, s.Databases.Retire(ctx, "t", pg.ID, pg.Name))
	require.ErrorIs(t, s.Databases.Retire(ctx, "t", rd.ID, rd.Name), appservices.ErrLinked)
	state, err = s.Variables(ctx, "t", "main")
	require.NoError(t, err)
	require.NoError(t, s.DetachServices(ctx, "t", "main", VariablePatch{Version: state.Version, Remove: []string{"REDIS_URL"}}))
	require.NoError(t, s.Databases.Retire(ctx, "t", rd.ID, rd.Name))
}

func boolPtr(v bool) *bool { return &v }

// A portable VM double uses a TCP socket pair for vsock and exposes the
// authenticated SSH session directly. Real guest listener binding is also
// exercised in the opt-in Linux/k3s qualification.
type linkVM struct {
	*guest
	mu    sync.Mutex
	links map[string]ssh.Conn
}

func pair(ctx context.Context) (net.Conn, net.Conn, error) {
	var config net.ListenConfig
	l, err := config.Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, nil, err
	}
	defer l.Close()
	a, err := new(net.Dialer).DialContext(ctx, "tcp4", l.Addr().String())
	if err != nil {
		return nil, nil, err
	}
	b, err := l.Accept()
	if err != nil {
		a.Close()
		return nil, nil, err
	}
	return a, b, nil
}

func (v *linkVM) DialReleaseLink(ctx context.Context, target sandbox.ReleaseTarget, raw []byte) (net.Conn, error) {
	var conf struct{ GuestSeed []byte }
	if json.Unmarshal(raw, &conf) != nil || len(conf.GuestSeed) != 32 || target.TenantID != "t" || target.OwnerRunID != "backend-"+target.SandboxID {
		return nil, sandbox.ErrReleaseTarget
	}
	a, b, err := pair(ctx)
	if err != nil {
		return nil, err
	}
	go func() {
		defer b.Close()
		key, _ := ssh.NewSignerFromKey(ed25519.NewKeyFromSeed(conf.GuestSeed))
		config := &ssh.ServerConfig{NoClientAuth: true}
		config.AddHostKey(key)
		session, channels, requests, err := ssh.NewServerConn(b, config)
		if err != nil {
			return
		}
		go func() {
			for ch := range channels {
				_ = ch.Reject(ssh.Prohibited, "no")
			}
		}()
		v.mu.Lock()
		v.links[target.SandboxID+"/"+target.ReleaseID] = session
		v.mu.Unlock()
		for req := range requests {
			_ = req.Reply(req.Type == "ready@everstack", nil)
		}
	}()
	return a, nil
}
func (v *linkVM) link(id, release string) ssh.Conn {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.links[id+"/"+release]
}

func startSupervisor(t *testing.T, s *Service) context.CancelFunc {
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); s.superviseLinks(ctx) }()
	stop := func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("supervisor did not exit")
		}
	}
	t.Cleanup(stop)
	return stop
}

func openDatabase(t *testing.T, session ssh.Conn, kind string) ssh.Channel {
	t.Helper()
	require.NotNil(t, session)
	stream, requests, err := session.OpenChannel(kind, nil)
	require.NoError(t, err)
	go ssh.DiscardRequests(requests)
	t.Cleanup(func() { _ = stream.Close() })
	_, err = io.WriteString(stream, "ping")
	require.NoError(t, err)
	data := make([]byte, 4)
	_, err = io.ReadFull(stream, data)
	require.NoError(t, err)
	require.Equal(t, "ping", string(data))
	return stream
}

func expectRevoked(t *testing.T, ch ssh.Channel) {
	t.Helper()
	done := make(chan error, 1)
	go func() { _, err := ch.Read(make([]byte, 1)); done <- err }()
	select {
	case err := <-done:
		require.Error(t, err)
	case <-time.After(4 * time.Second):
		t.Fatal("stale database stream")
	}
}

func TestPGServiceLinkPromotionRecoveryAndUnpublish(t *testing.T) {
	s, g, driver, pg, _ := withServices(t)
	ctx := t.Context()
	vm := &linkVM{guest: g, links: map[string]ssh.Conn{}}
	s.Transport = vm
	stop := startSupervisor(t, s)
	req := deployment()
	req.Source.Pool = []string{"replica"}
	req.Source.Minimum = 2
	req.Variables = &VariablePatch{Set: []VariableInput{serviceVariable(appservices.Postgres, pg.ID)}}
	d, err := s.Deploy(ctx, "t", "main", req)
	require.NoError(t, err)
	live := cycle(t, s)
	require.Equal(t, d.Pending, live.Active, live.History[0].Detail)
	stream := openDatabase(t, vm.link("main", d.Pending), appservices.Postgres)
	_, _, err = vm.link("main", d.Pending).OpenChannel("redis", nil)
	require.Error(t, err)
	require.Equal(t, int32(2), driver.dials.Load(), "one promotion probe and one application connection")
	cycle(t, s)
	replica := openDatabase(t, vm.link("replica", d.Pending), appservices.Postgres)
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET workspace_run_id='next' WHERE id='replica'`)
	expectRevoked(t, replica)
	clear(g.units)
	cycle(t, s)
	replacement := openDatabase(t, vm.link("replica", d.Pending), appservices.Postgres)
	stop()
	expectRevoked(t, stream)
	expectRevoked(t, replacement)
	prior := vm.link("main", d.Pending)
	startSupervisor(t, s)
	require.Eventually(t, func() bool { return vm.link("main", d.Pending) != prior }, 4*time.Second, 50*time.Millisecond)
	stream = openDatabase(t, vm.link("main", d.Pending), appservices.Postgres)
	require.NoError(t, s.Unpublish(ctx, "t", "main"))
	expectRevoked(t, stream)
	require.Empty(t, g.files)
	require.Empty(t, g.units)
	require.ErrorIs(t, s.Databases.Retire(ctx, "t", pg.ID, pg.Name), appservices.ErrLinked)
}

func TestPGServiceLinkRefusesStaleIdentities(t *testing.T) {
	s, g, _, pg, _ := withServices(t)
	ctx := t.Context()
	vm := &linkVM{guest: g, links: map[string]ssh.Conn{}}
	s.Transport = vm
	startSupervisor(t, s)
	req := deployment()
	req.Variables = &VariablePatch{Set: []VariableInput{serviceVariable(appservices.Postgres, pg.ID)}}
	d, err := s.Deploy(ctx, "t", "main", req)
	require.NoError(t, err)
	live := cycle(t, s)
	require.Equal(t, d.Pending, live.Active)
	var grant linkGrant
	require.NoError(t, s.DB.GetContext(ctx, &grant, authorizedLinks, "t"))
	require.True(t, s.validGrant(ctx, grant))
	for _, update := range []string{
		`UPDATE sandbox_app_link_targets SET owner_run_id='stale'`,
		`UPDATE sandbox_app_link_targets SET workspace_run_id='stale'`,
		`UPDATE sandbox_app_runtime_units SET cleanup=true`,
		`UPDATE sandbox_instances SET workspace_incarnation='reused'`,
		`UPDATE sandbox_instances SET instance_id='other'`,
		`UPDATE sandbox_instances SET tenant_id='other',instance_id='t'`,
		`UPDATE sandbox_instances SET config=config||'{"network_mode":"deny"}'`,
		`UPDATE sandbox_app_targets SET run_id=''`,
		`UPDATE sandbox_app_targets SET wanted=false`,
		`UPDATE sandbox_apps SET published=false`,
		`UPDATE sandbox_app_services SET status='suspended'`,
	} {
		tx, err := s.DB.BeginTxx(ctx, nil)
		require.NoError(t, err)
		_, err = tx.ExecContext(ctx, update)
		require.NoError(t, err)
		var grants []linkGrant
		require.NoError(t, tx.SelectContext(ctx, &grants, authorizedLinks, "t"))
		require.Empty(t, grants, update)
		require.NoError(t, tx.Rollback())
	}
	other := grant
	other.Tenant = "x"
	require.False(t, s.validGrant(ctx, other))
	stream := openDatabase(t, vm.link("main", live.Active), appservices.Postgres)
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET config=config||'{"owner_run_id":"different"}'`)
	expectRevoked(t, stream)
}

func TestPGServiceLinkExpiresDuringStalledAuthorization(t *testing.T) {
	s, g, _, pg, _ := withServices(t)
	vm := &linkVM{guest: g, links: map[string]ssh.Conn{}}
	s.Transport = vm
	var stall atomic.Bool
	var once sync.Once
	blocked, resume := make(chan struct{}), make(chan struct{})
	s.Databases.CheckAccess = func(context.Context, string) (bool, error) {
		if stall.Load() {
			once.Do(func() { close(blocked) })
			// Simulate a backend which does not honor its deadline. The link
			// must close independently of both the refresh and the heartbeat.
			<-resume
		}
		return true, nil
	}
	startSupervisor(t, s)
	defer close(resume)
	req := deployment()
	req.Variables = &VariablePatch{Set: []VariableInput{serviceVariable(appservices.Postgres, pg.ID)}}
	d, err := s.Deploy(t.Context(), "t", "main", req)
	require.NoError(t, err)
	require.Equal(t, d.Pending, cycle(t, s).Active)
	stream := openDatabase(t, vm.link("main", d.Pending), appservices.Postgres)
	stall.Store(true)
	select {
	case <-blocked:
	case <-time.After(4 * time.Second):
		t.Fatal("authorization refresh never ran")
	}
	done := make(chan error, 1)
	go func() { _, err := stream.Read(make([]byte, 1)); done <- err }()
	select {
	case err := <-done:
		require.Error(t, err)
	case <-time.After(linkExpiry + 2*time.Second):
		t.Fatal("established database connection outlived the grant")
	}
}

func TestStreamBudgetAndExpiry(t *testing.T) {
	var b streamBudget
	b.attempts = rate.NewLimiter(rate.Inf, 1000)
	b.services = map[string]int{}
	for range 48 {
		require.True(t, b.take("a"))
	}
	require.False(t, b.take("a"))
	for range 48 {
		require.True(t, b.take("b"))
	}
	for range 32 {
		require.True(t, b.take("c"))
	}
	require.False(t, b.take("d"))
	b.release("b")
	require.True(t, b.take("d"))
	ctx, cancel := context.WithCancel(t.Context())
	sess := &linkSession{ctx: ctx, cancel: cancel, expiry: time.AfterFunc(15*time.Millisecond, cancel)}
	defer sess.stop()
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("no independent expiry")
	}
}

func TestPGPromotionRechecksPrivateLinkAfterHTTPReadiness(t *testing.T) {
	s, g, driver, pg, _ := withServices(t)
	ctx := t.Context()
	vm := &linkVM{guest: g, links: map[string]ssh.Conn{}}
	s.Transport = vm
	req := deployment()
	_, err := s.Deploy(ctx, "t", "main", req)
	require.NoError(t, err)
	prior := cycle(t, s)
	require.NotEmpty(t, prior.Active)
	req.Port++
	req.Variables = &VariablePatch{Set: []VariableInput{serviceVariable(appservices.Postgres, pg.ID)}}
	_, err = s.Deploy(ctx, "t", "main", req)
	require.NoError(t, err)
	j, err := s.claim(ctx)
	require.NoError(t, err)
	run, err := s.currentRun(ctx, j, j.Config.Machines[0])
	require.NoError(t, err)
	stop := startSupervisor(t, s)
	require.Empty(t, s.launch(ctx, &j, j.ID))
	require.True(t, s.releaseHealthy(ctx, j, j.ID))
	stillLive := func() {
		t.Helper()
		next, err := s.Status(ctx, "t", "main")
		require.NoError(t, err)
		require.Equal(t, prior.Active, next.Active)
		require.Equal(t, j.Key, next.Pending)
	}
	driver.unavailable.Store(true)
	require.ErrorIs(t, s.promote(ctx, j, run), appservices.ErrUnavailable)
	stillLive()
	driver.unavailable.Store(false)
	stop()
	require.Eventually(t, func() bool {
		var current bool
		err := s.DB.Get(&current, `SELECT ready_until IS NOT NULL FROM sandbox_app_link_targets`)
		return err == nil && !current
	}, 3*time.Second, 25*time.Millisecond)
	for _, update := range []string{
		`UPDATE sandbox_app_link_targets SET ready_until=now()-interval '1 second',session_id='stale'`,
		`UPDATE sandbox_app_link_targets SET ready_until=now()+interval '1 minute',session_id='test',owner_run_id='wrong'`,
		`UPDATE sandbox_app_link_targets SET owner_run_id='backend-main'; UPDATE sandbox_app_services SET status='suspended'`,
		`UPDATE sandbox_app_services SET status='ready'; DELETE FROM sandbox_app_link_targets`,
	} {
		pgscratch.MustExec(t, s.DB, update)
		require.ErrorIs(t, s.promote(ctx, j, run), appservices.ErrUnavailable, update)
		stillLive()
	}
}

func TestPGLinkReservationIncludesQueuedAndStandbyReplicas(t *testing.T) {
	s, _, _, pg, _ := withServices(t)
	ctx := t.Context()
	req := deployment()
	req.Source.Pool = []string{"replica"}
	req.Variables = &VariablePatch{Set: []VariableInput{serviceVariable(appservices.Postgres, pg.ID)}}
	_, err := s.Deploy(ctx, "t", "main", req)
	require.NoError(t, err)
	check := func(tenant string, slots int, want error) {
		t.Helper()
		tx, err := s.DB.BeginTxx(ctx, nil)
		require.NoError(t, err)
		defer tx.Rollback()
		require.ErrorIs(t, reserveLinks(ctx, tx, tenant, slots), want)
	}
	check("other", maxLinks, nil)
	check("t", maxLinks-1, ErrLinkCapacity)
	check("t", maxLinks-2, nil)
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_apps SET active_release=pending_release,pending_release=NULL,published=true`)
	check("t", maxLinks-1, ErrLinkCapacity)
	require.NoError(t, s.Unpublish(ctx, "t", "main"))
	check("t", maxLinks, nil)
}
