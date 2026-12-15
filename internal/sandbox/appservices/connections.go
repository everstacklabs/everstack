package appservices

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/sandbox/dbinspect"
	"github.com/everstacklabs/everstack/internal/sandbox/dbwire"
)

var ErrBusy = errors.New("database connection limit reached")

type clientLimits struct {
	mu                sync.Mutex
	total             int
	tenants, services map[string]int
}

func (l *clientLimits) reserve(tenant, id string) (func(), error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.total >= 64 || l.tenants[tenant] >= 16 || l.services[id] >= 8 {
		return nil, ErrBusy
	}
	if l.tenants == nil {
		l.tenants = make(map[string]int)
		l.services = make(map[string]int)
	}
	l.total++
	l.tenants[tenant]++
	l.services[id]++
	return sync.OnceFunc(func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.total--
		l.tenants[tenant]--
		l.services[id]--
		if l.tenants[tenant] == 0 {
			delete(l.tenants, tenant)
		}
		if l.services[id] == 0 {
			delete(l.services, id)
		}
	}), nil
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

func (m *Manager) Inspect(ctx context.Context, tenant, id string, req dbinspect.Request) (dbinspect.Result, error) {
	if !m.Can(ctx, tenant, Connect) {
		return dbinspect.Result{}, ErrForbidden
	}
	release, err := m.clients.reserve(tenant, id)
	if err != nil {
		return dbinspect.Result{}, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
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
	release, err := m.clients.reserve(tenant, id)
	if err != nil {
		return err
	}
	defer release()
	deadline := time.Now().Add(time.Hour)
	if login.ExpiresAt.Before(deadline) {
		deadline = login.ExpiresAt
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	setup, finish := context.WithTimeout(ctx, 12*time.Second)
	defer finish()
	if !m.CheckLogin(setup, tenant) {
		return ErrForbidden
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
	check := func() bool {
		refresh, stop := context.WithTimeout(ctx, 4*time.Second)
		defer stop()
		if !m.CheckLogin(refresh, tenant) || !m.Active(refresh, tenant) {
			return false
		}
		var valid bool
		err := m.DB.GetContext(refresh, &valid, `SELECT true FROM sandbox_app_services WHERE tenant_id=$1
   AND id=$2 AND kind=$3 AND volume_uid=$4 AND status='ready' AND purge_after IS NULL`, tenant, id, kind, r.VolumeUID)
		return err == nil && valid && refresh.Err() == nil
	}
	if !check() {
		return ErrForbidden
	}
	closeOnCancel := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer closeOnCancel()
	go superviseClient(ctx, cancel, check, 5*time.Second, 12*time.Second)
	relay(ctx, welcome, conn)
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
