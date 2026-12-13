package apps

import (
	"context"
	"net"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/everstacklabs/everstack/internal/sandbox/servicelink"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"golang.org/x/time/rate"
)

const (
	linkLock    = "sandbox_app_service_links"
	linkRefresh = time.Second
	linkExpiry  = 8 * time.Second
	maxLinks    = 64
)

type linkSession struct {
	ctx    context.Context
	cancel context.CancelFunc
	expiry *time.Timer
}

func (l *linkSession) stop() { l.expiry.Stop(); l.cancel() }

type linkSupervisor struct {
	s        *Service
	sessions map[linkGrant]*linkSession
	starts   *rate.Limiter
	budget   streamBudget
}

// A single elected gateway owns connections, independently of the workers
// building releases. Losing the advisory lock or failing a refresh cancels
// every stream. A separate timer expires even if the refresh itself hangs.
func (s *Service) superviseLinks(ctx context.Context) {
	if !s.VariablesEnabled() || s.Databases == nil || !s.Databases.Enabled(s.Databases.Tenant) {
		return
	}
	sup := linkSupervisor{s: s, sessions: make(map[linkGrant]*linkSession), starts: rate.NewLimiter(4, 8)}
	var lead *sqlx.Conn
	defer func() { sup.stop(); releaseLead(lead, linkLock) }()
	ticker := time.NewTicker(linkRefresh)
	defer ticker.Stop()
	for ctx.Err() == nil {
		lead = s.keepLead(ctx, lead, linkLock)
		if lead == nil || !sup.refresh(ctx, lead) {
			sup.stop()
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (sup *linkSupervisor) stop() {
	for g, session := range sup.sessions {
		session.stop()
		delete(sup.sessions, g)
	}
}

func (sup *linkSupervisor) refresh(parent context.Context, lead *sqlx.Conn) bool {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	var grants []linkGrant
	tenant := sup.s.Databases.Tenant
	// Fetch membership from the same physical connection holding the lock.
	if err := lead.SelectContext(ctx, &grants, authorizedLinks+` ORDER BY (a.active_release=g.release_id) DESC NULLS LAST,g.release_id,g.sandbox_id`, tenant); err != nil {
		return false
	}
	if len(grants) == 0 || !sup.s.Databases.Active(ctx, tenant) {
		return false
	}
	wanted := make(map[linkGrant]bool, len(grants))
	for _, g := range grants {
		wanted[g] = true
	}
	for g, session := range sup.sessions {
		if !wanted[g] || session.ctx.Err() != nil || !session.expiry.Reset(linkExpiry) {
			session.stop()
			delete(sup.sessions, g)
		}
	}
	for _, g := range grants {
		if ctx.Err() != nil {
			return false
		}
		session := sup.sessions[g]
		if session == nil {
			if len(sup.sessions) >= maxLinks || !sup.starts.Allow() {
				continue
			}
			lifetime, stop := context.WithCancel(parent)
			session = &linkSession{ctx: lifetime, cancel: stop, expiry: time.AfterFunc(linkExpiry, stop)}
			sup.sessions[g] = session
			go sup.attach(session, g)
		}
	}
	return ctx.Err() == nil
}

func (sup *linkSupervisor) markReady(ctx context.Context, g linkGrant, token string) error {
	result, err := sup.s.DB.ExecContext(ctx, `UPDATE sandbox_app_link_targets SET ready_until=clock_timestamp()+interval '5 seconds', session_id=$6
 WHERE tenant_id=$1 AND release_id=$2 AND sandbox_id=$3 AND workspace_run_id=$4 AND owner_run_id=$5
 AND incarnation=$7 AND backend_tenant=$8`,
		g.Tenant, g.Release, g.Sandbox, g.Run, g.OwnerRun, token, g.Incarnation, g.BackendTenant)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return appservices.ErrUnavailable
	}
	return nil
}

func (sup *linkSupervisor) attach(session *linkSession, g linkGrant) {
	defer session.cancel()
	gw, config, err := servicelink.New(g.identity(), servicelink.Engines{Postgres: g.Postgres != "", Redis: g.Redis != ""})
	if err != nil {
		return
	}
	conn, err := sup.s.Transport.DialReleaseLink(session.ctx, g.target(), config)
	if err != nil {
		return
	}
	token := uuid.NewString()
	_ = gw.Serve(session.ctx, conn, func(ctx context.Context, kind string) (net.Conn, error) {
		ref := g.reference(kind)
		if ref.ID == "" || !sup.budget.take(ref.ID) {
			return nil, appservices.ErrUnavailable
		}
		if !sup.s.validGrant(ctx, g) {
			sup.budget.release(ref.ID)
			return nil, appservices.ErrUnavailable
		}
		db, err := sup.s.Databases.Dial(ctx, ref)
		if err != nil {
			sup.budget.release(ref.ID)
			return nil, appservices.ErrUnavailable
		}
		return &limitedStream{Conn: db, release: func() { sup.budget.release(ref.ID) }}, nil
	}, func() error {
		ctx, cancel := context.WithTimeout(session.ctx, 3*time.Second)
		defer cancel()
		if !sup.s.validGrant(ctx, g) {
			return appservices.ErrUnavailable
		}
		return sup.markReady(ctx, g, token)
	})
	session.cancel()
	// A delayed disconnect must not clear a replacement's heartbeat.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(session.ctx), 2*time.Second)
	defer cancel()
	_, _ = sup.s.DB.ExecContext(cleanup, `UPDATE sandbox_app_link_targets SET session_id=NULL,ready_until=NULL
 WHERE tenant_id=$1 AND release_id=$2 AND sandbox_id=$3 AND session_id=$4`, g.Tenant, g.Release, g.Sandbox, token)
}

// A canary is confined to one instance. Per-session limits also apply at
// both ends, including during handshakes and before a DB dial completes.
type streamBudget struct {
	mu       sync.Mutex
	active   int
	services map[string]int
	attempts *rate.Limiter
}

func (b *streamBudget) take(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.services == nil {
		b.services = map[string]int{}
		b.attempts = rate.NewLimiter(24, 48)
	}
	if b.active >= 128 || b.services[id] >= 48 || !b.attempts.Allow() {
		return false
	}
	b.services[id]++
	b.active++
	return true
}
func (b *streamBudget) release(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.active--
	b.services[id]--
	if b.services[id] == 0 {
		delete(b.services, id)
	}
}

type limitedStream struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *limitedStream) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)
	return err
}
