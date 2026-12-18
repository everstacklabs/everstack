package appservices

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/dbinspect"
	"github.com/everstacklabs/everstack/internal/sandbox/dbwire"
)

var ErrBusy = errors.New("database connection limit reached")

// Counts are per gateway process and cover the whole connection, including
// setup, so they limit work before any Kubernetes, billing or SCRAM operation.
const (
	// Long-lived client tunnels. A database allows 8, so a pool of
	// up to 32 databases cannot overrun the process and lock other tenants out.
	maxTunnels, maxTenantTunnels, maxServiceTunnels = 256, 16, 8
	// Short read-only previews. Kept apart so open tunnels never block them.
	maxPreviews, maxTenantPreviews, maxServicePreviews = 64, 8, 4

	tunnelLifetime = time.Hour
	tunnelIdle     = 15 * time.Minute
)

// The tenant is part of the key. A database ID alone would let another
// tenant learn from the limit that the database exists.
type clientKey struct{ tenant, service string }

type clientLimits struct {
	mu      sync.Mutex
	total   int
	tenants map[string]int
	clients map[clientKey]int
}

func (l *clientLimits) reserve(tenant, id string, total, perTenant, perService int) (func(), error) {
	key := clientKey{tenant, id}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.total >= total || l.tenants[tenant] >= perTenant || l.clients[key] >= perService {
		return nil, ErrBusy
	}
	if l.tenants == nil {
		l.tenants = make(map[string]int)
		l.clients = make(map[clientKey]int)
	}
	l.total++
	l.tenants[tenant]++
	l.clients[key]++
	return sync.OnceFunc(func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.total--
		l.tenants[tenant]--
		l.clients[key]--
		if l.tenants[tenant] == 0 {
			delete(l.tenants, tenant)
		}
		if l.clients[key] == 0 {
			delete(l.clients, key)
		}
	}), nil
}

// idleConn ends a tunnel that carries no data in either direction. Each
// direction passes through exactly one Read or Write on the database side.
type idleConn struct {
	net.Conn
	timer *time.Timer
	idle  time.Duration
}

func (c idleConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if n > 0 {
		c.timer.Reset(c.idle)
	}
	return n, err
}

func (c idleConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	if n > 0 {
		c.timer.Reset(c.idle)
	}
	return n, err
}

func (m *Manager) clientDial(ctx context.Context, tenant, id, expected string) (Resource, net.Conn, error) {
	if !m.Active(ctx, tenant) {
		return Resource{}, nil, ErrUnavailable
	}
	var kind, sealed, uid string
	var ready bool
	err := m.DB.QueryRowxContext(ctx, `SELECT kind, credential, volume_uid, status='ready' AND purge_after IS NULL
 FROM sandbox_app_services WHERE tenant_id=$1 AND id=$2`, tenant, id).Scan(&kind, &sealed, &uid, &ready)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && expected != "" && kind != expected) {
		return Resource{}, nil, ErrNotFound
	}
	if err != nil {
		return Resource{}, nil, ErrUnavailable
	}
	if !ready || uid == "" || Variable(kind) == "" {
		return Resource{}, nil, ErrReference
	}
	r, err := m.open(tenant, id, kind, sealed)
	if err != nil {
		return Resource{}, nil, ErrUnavailable
	}
	r.VolumeUID = uid
	conn, err := m.Driver.Dial(ctx, r)
	if err != nil || conn == nil {
		return Resource{}, nil, ErrUnavailable
	}
	return r, conn, nil
}

func (m *Manager) Inspect(ctx context.Context, tenant, id string, req dbinspect.Request, policy *projects.Store) (dbinspect.Result, error) {
	if !m.Can(ctx, tenant, Connect) {
		return dbinspect.Result{}, ErrForbidden
	}
	release, err := m.previews.reserve(tenant, id, maxPreviews, maxTenantPreviews, maxServicePreviews)
	if err != nil {
		return dbinspect.Result{}, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := policy.CheckDatabase(ctx, tenant, id); err != nil {
		if errors.Is(err, projects.ErrForbidden) {
			return dbinspect.Result{}, ErrForbidden
		}
		return dbinspect.Result{}, ErrUnavailable
	}
	r, conn, err := m.clientDial(ctx, tenant, id, "")
	if err != nil {
		return dbinspect.Result{}, err
	}
	return dbinspect.Inspect(ctx, r.Kind, conn, r.Password, req)
}

// WithClient opens exactly the requested private database. The callback gets
// the authenticated protocol stream, never the long-lived password or address.
// A client must close its downstream stream on cancellation.
func (m *Manager) WithClient(ctx context.Context, tenant, id, kind string, relay func(context.Context, []byte, net.Conn)) error {
	login, ok := deviceauth.VerifiedLogin(ctx, tenant)
	if !ok || !m.Can(ctx, tenant, Connect) || m.CheckLogin == nil || Variable(kind) == "" {
		return ErrForbidden
	}
	release, err := m.tunnels.reserve(tenant, id, maxTunnels, maxTenantTunnels, maxServiceTunnels)
	if err != nil {
		return err
	}
	defer release()
	deadline := time.Now().Add(tunnelLifetime)
	if login.ExpiresAt.Before(deadline) {
		deadline = login.ExpiresAt
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	setup, finish := context.WithTimeout(ctx, 12*time.Second)
	defer finish()
	if err := m.CheckLogin(setup, tenant, id); err != nil {
		return err
	}
	r, conn, err := m.clientDial(setup, tenant, id, kind)
	if err != nil {
		return err
	}
	defer conn.Close()
	welcome, err := dbwire.Open(setup, kind, conn, r.Password)
	if err != nil || setup.Err() != nil {
		return ErrUnavailable
	}
	finish()
	// Re-read the claim after authentication. Retirement can race the dial.
	check := func() error {
		refresh, stop := context.WithTimeout(ctx, 4*time.Second)
		defer stop()
		if err := m.CheckLogin(refresh, tenant, id); err != nil {
			return err
		}
		if !m.Enabled(tenant) {
			return ErrForbidden
		}
		active, err := m.CheckAccess(refresh, tenant)
		if m.ProductionRecheckInterval > 0 && (err != nil || refresh.Err() != nil) {
			return ErrUnavailable
		}
		if err != nil || !active || refresh.Err() != nil {
			return ErrForbidden
		}
		var valid bool
		err = m.DB.GetContext(refresh, &valid, `SELECT true FROM sandbox_app_services WHERE tenant_id=$1
   AND id=$2 AND kind=$3 AND volume_uid=$4 AND status='ready' AND purge_after IS NULL`, tenant, id, kind, r.VolumeUID)
		if m.ProductionRecheckInterval > 0 && err != nil && !errors.Is(err, sql.ErrNoRows) {
			return ErrUnavailable
		}
		if err != nil || !valid || refresh.Err() != nil {
			return ErrForbidden
		}
		return nil
	}
	if err := check(); err != nil {
		return err
	}
	interval, ttl := 5*time.Second, 12*time.Second
	renew := func() bool { return check() == nil }
	if m.ProductionRecheckInterval > 0 {
		interval = m.ProductionRecheckInterval
		ttl = interval + 7*time.Second
		var revoke context.CancelCauseFunc
		ctx, revoke = context.WithCancelCause(ctx)
		defer revoke(nil)
		var review sandbox.ConnectionReview
		renew = func() bool {
			err := check()
			if review.Keep(err, ErrUnavailable) {
				return true
			}
			revoke(err)
			return false
		}
	}
	closeOnCancel := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer closeOnCancel()
	go superviseClient(ctx, cancel, renew, interval, ttl)
	idle := time.AfterFunc(tunnelIdle, cancel)
	defer idle.Stop()
	relay(ctx, welcome, idleConn{conn, idle, tunnelIdle})
	return nil
}

// The expiry timer is independent of the refresh loop, so even a blocked
// policy lookup cannot keep an existing client session alive.
func superviseClient(ctx context.Context, cancel context.CancelFunc, check func() bool, interval, ttl time.Duration) {
	expiry := time.AfterFunc(ttl, cancel)
	defer expiry.Stop()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !check() || ctx.Err() != nil || !expiry.Reset(ttl) {
				cancel()
				return
			}
		}
	}
}
