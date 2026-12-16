//go:build appservicequalification

package apps

import (
	"context"
	"net"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices/kube"
	"github.com/everstacklabs/everstack/internal/sandbox/servicelink"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// In-cluster Linux qualification. A local TCP pair stands in for vsock,
// with a simulated VM, systemd and platform admission. The release link,
// controller, policies, workloads, clients and volumes are real.
type clusterGuest struct {
	*guest
	boot atomic.Value
}

func (v *clusterGuest) InstallReleaseEnvironment(_ context.Context, target sandbox.ReleaseTarget, env []byte) error {
	if target.OwnerRunID != v.boot.Load() || target.TenantID != "t" {
		return sandbox.ErrReleaseTarget
	}
	path := target.SandboxID + ":/run/evs-releases/" + target.ReleaseID + ".env"
	if len(env) == 0 {
		delete(v.files, path)
		delete(v.units, target.SandboxID+"/evs-release-"+target.ReleaseID+".service")
	} else {
		v.files[path] = string(env)
	}
	return nil
}

func (v *clusterGuest) DialReleaseLink(ctx context.Context, t sandbox.ReleaseTarget, config []byte) (net.Conn, error) {
	if t.OwnerRunID != v.boot.Load() || t.TenantID != "t" {
		return nil, sandbox.ErrReleaseTarget
	}
	a, b, err := pair(ctx)
	if err != nil {
		return nil, err
	}
	go servicelink.ServeGuest(b, t.ReleaseID, config)
	return a, nil
}

func TestClusterReleaseLink(t *testing.T) {
	if os.Getenv("EVS_TEST_APP_SERVICE_E2E") != "1" {
		t.Skip("disposable in-cluster fixture only")
	}
	ns, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/namespace")
	require.NoError(t, err)
	require.Equal(t, "evs-qual-gateway", string(ns))
	cfg, err := rest.InClusterConfig()
	require.NoError(t, err)
	cfg.QPS, cfg.Burst = 35, 50
	client, err := kubernetes.NewForConfig(cfg)
	require.NoError(t, err)
	driver, err := kube.New(client, kube.Config{Namespace: "evs-qual-databases", GatewayNamespace: string(ns), StorageClass: "evs-qual-static", StorageGiB: 1, PostgresImage: "pgvector/pgvector:pg16", RedisImage: "redis:7-alpine"})
	require.NoError(t, err)
	storage, err := driver.StaticPool("evs-qual-db", 3)
	require.NoError(t, err)
	s, g := variableService(t)
	g.files = map[string]string{}
	vm := &clusterGuest{guest: g}
	vm.boot.Store("backend-main")
	s.Transport = vm
	var live atomic.Bool
	live.Store(true)
	m := &appservices.Manager{DB: s.DB, Cipher: s.Cipher, Driver: driver, AllInstances: true, Limit: 2, PoolLimit: 3, StorageGiB: 1, HasStorage: storage,
		Authorize:   func(context.Context, string, appservices.Action) bool { return true },
		CheckAccess: func(_ context.Context, tenant string) (bool, error) { return tenant == "peer" || live.Load(), nil }}
	s.Databases = m
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); m.Run(ctx) }()
	defer func() { cancel(); <-done }()
	startSupervisor(t, s)
	pg, err := m.Create(ctx, "t", "database", appservices.Postgres)
	require.NoError(t, err)
	rd, err := m.Create(ctx, "t", "cache", appservices.Redis)
	require.NoError(t, err)
	wait := func(status string) {
		t.Helper()
		pgscratch.MustExec(t, s.DB, `UPDATE sandbox_app_services SET next_check=now()`)
		require.Eventually(t, func() bool {
			rows, err := m.List(ctx, "t")
			if err != nil {
				return false
			}
			if status == "" {
				return len(rows) == 0
			}
			return len(rows) == 2 && rows[0].Status == status && rows[1].Status == status
		}, 3*time.Minute, time.Second)
	}
	wait("ready")
	req := deployment()
	req.Variables = &VariablePatch{Set: []VariableInput{serviceVariable(pg.Kind, pg.ID), serviceVariable(rd.Kind, rd.ID)}}
	d, err := s.Deploy(ctx, "t", "main", req)
	require.NoError(t, err)
	release := cycle(t, s)
	require.Equal(t, d.Pending, release.Active, release.History[0].Detail)
	key := uuid.NewString()
	connect := func() (*pgx.Conn, *redis.Client) {
		t.Helper()
		env := map[string]string{}
		for _, line := range strings.Split(g.files["main:/run/evs-releases/"+release.Active+".env"], "\n") {
			name, value, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			env[name], err = strconv.Unquote(value)
			require.NoError(t, err)
		}
		for _, name := range []string{"DATABASE_URL", "REDIS_URL"} {
			if !strings.Contains(env[name], "@"+servicelink.Loopback(release.Active)+":") {
				t.Fatal("missing private URL", name)
			}
		}
		db, err := pgx.Connect(ctx, env["DATABASE_URL"])
		if err != nil {
			t.Fatal("could not connect to private Postgres")
		}
		opt, err := redis.ParseURL(env["REDIS_URL"])
		if err != nil {
			t.Fatal("invalid Redis reference")
		}
		opt.MaxRetries = -1
		return db, redis.NewClient(opt)
	}
	db, cache := connect()
	_, err = db.Exec(ctx, "CREATE TABLE sentinel (key text)")
	require.NoError(t, err)
	_, err = db.Exec(ctx, "INSERT INTO sentinel VALUES ($1)", key)
	require.NoError(t, err)
	require.NoError(t, cache.Set(ctx, "sentinel", key, 0).Err())
	t.Log("Both engines accepted a write through the release link")
	if os.Getenv("EVS_TEST_APP_SERVICE_POLICY") == "1" {
		// The local qualification script attempts both endpoints from a
		// separate pod without the gateway label. Keep the services running
		// and prove the authorized connections still work after that test.
		require.NoError(t, os.WriteFile("/tmp/database-policy-ready", nil, 0600))
		require.Eventually(t, func() bool {
			_, err := os.Stat("/tmp/database-policy-checked")
			return err == nil
		}, 90*time.Second, 200*time.Millisecond)
		require.NoError(t, db.Ping(ctx))
		require.NoError(t, cache.Ping(ctx).Err())
		t.Log("Both authorized connections survived the NetworkPolicy check")
	}
	require.ErrorIs(t, m.Retire(ctx, "t", pg.ID, "database", nil), appservices.ErrLinked)
	peer, err := m.Create(ctx, "peer", "database", appservices.Redis)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		rows, err := m.List(ctx, "peer")
		return err == nil && len(rows) == 1 && rows[0].ID == peer.ID && rows[0].Status == "ready"
	}, 90*time.Second, time.Second)
	_, err = m.Create(ctx, "peer", "other", appservices.Postgres)
	require.ErrorIs(t, err, appservices.ErrPoolFull)
	require.ErrorIs(t, m.Retire(ctx, "peer", pg.ID, pg.Name, nil), appservices.ErrNotFound)
	require.ErrorIs(t, m.Retire(ctx, "t", peer.ID, peer.Name, nil), appservices.ErrNotFound)
	require.NoError(t, db.Ping(ctx))
	require.NoError(t, cache.Ping(ctx).Err())
	live.Store(false)
	wait("suspended")
	peerRows, err := m.List(ctx, "peer")
	require.NoError(t, err)
	require.Len(t, peerRows, 1)
	require.Equal(t, "ready", peerRows[0].Status)
	require.NoError(t, m.Retire(ctx, "peer", peer.ID, peer.Name, nil))
	t.Log("Independent owners, same name, shared capacity and scoped suspension verified")
	require.Error(t, db.Ping(ctx))
	require.Error(t, cache.Ping(ctx).Err())
	db.Close(ctx)
	cache.Close()
	vm.boot.Store("new-boot")
	clear(g.units)
	clear(g.files)
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET workspace_run_id='replacement', config=config||'{"owner_run_id":"new-boot"}' WHERE id='main'`)
	live.Store(true)
	wait("ready")
	restored := cycle(t, s)
	require.Equal(t, release.Active, restored.Active)
	db, cache = connect()
	verifyData := func() {
		t.Helper()
		var got string
		require.NoError(t, db.QueryRow(ctx, "SELECT key FROM sentinel").Scan(&got))
		require.Equal(t, key, got)
		val, err := cache.Get(ctx, "sentinel").Result()
		require.NoError(t, err)
		require.Equal(t, key, val)
	}
	verifyData()
	t.Log("Postgres and Redis retained both sentinels after pod recreation and replacement guest boot")
	retire := func() {
		t.Helper()
		require.NoError(t, s.Unpublish(ctx, "t", "main"))
		require.Eventually(t, func() bool { return db.Ping(ctx) != nil && cache.Ping(ctx).Err() != nil }, 6*time.Second, 200*time.Millisecond)
		db.Close(ctx)
		cache.Close()
		state, err := s.Variables(ctx, "t", "main")
		require.NoError(t, err)
		require.NoError(t, s.DetachServices(ctx, "t", "main", VariablePatch{Version: state.Version, Remove: []string{"DATABASE_URL", "REDIS_URL"}}))
		require.NoError(t, m.Retire(ctx, "t", pg.ID, pg.Name, nil))
		require.NoError(t, m.Retire(ctx, "t", rd.ID, rd.Name, nil))
		wait("retained")
	}
	retire()
	require.NoError(t, m.Restore(ctx, "t", pg.ID))
	require.NoError(t, m.Restore(ctx, "t", rd.ID))
	wait("ready")
	state, err := s.Variables(ctx, "t", "main")
	require.NoError(t, err)
	req.Variables.Version = state.Version
	relinked, err := s.Deploy(ctx, "t", "main", req)
	require.NoError(t, err)
	release = cycle(t, s)
	require.Equal(t, relinked.Pending, release.Active)
	require.NotEqual(t, d.Pending, release.Active)
	db, cache = connect()
	verifyData()
	t.Log("Both sentinels survived deletion, restore and linking a new release")
	retire()
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_app_services SET purge_after=now()-interval '1 second'`)
	wait("")
	require.Eventually(t, func() bool {
		rows, err := m.List(ctx, "peer")
		return err == nil && len(rows) == 0 && m.PoolStatus(ctx, "peer") == "full"
	}, time.Minute, time.Second)
	_, err = m.Create(ctx, "peer", "new-db", appservices.Postgres)
	require.ErrorIs(t, err, appservices.ErrPoolFull, "released media cannot be recycled by the gateway")
	t.Log("Expired services were purged")
}
