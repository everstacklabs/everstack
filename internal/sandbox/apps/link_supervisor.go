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
	// A primary and seven replicas can overlap a full replacement pool.
	maxInstanceLinks = 16
)

type linkSession struct {
	ctx    context.Context
	cancel context.CancelFunc
	expiry *time.Timer
	done   chan struct{}
}

func (l *linkSession) stop() { l.expiry.Stop(); l.cancel() }

type linkCheck struct {
	ctx    context.Context
	cancel context.CancelFunc
	done   chan time.Time
}

type linkSupervisor struct {
	s        *Service
	sessions map[linkGrant]*linkSession
	checks   map[string]*linkCheck
	starts   *rate.Limiter
	next     int
	budget   streamBudget
}

// A single elected gateway owns connections, independently of the workers
// building releases. Losing leadership or the membership query cancels all
// streams. Access decisions and expiry are independent for each instance.
func (s *Service) superviseLinks(ctx context.Context) {
	if !s.VariablesEnabled() || !s.Databases.Configured() ||
		(s.CanaryTenant != "" && s.CanaryTenant != s.Databases.Tenant) {
		return
	}
	sup := linkSupervisor{
		s: s, sessions: make(map[linkGrant]*linkSession), checks: make(map[string]*linkCheck),
		starts: rate.NewLimiter(4, 8), budget: streamBudget{singleInstance: !s.Databases.AllInstances},
	}
	var lead *sqlx.Conn
	defer func() { sup.stop(); releaseLead(lead, linkLock) }()
	ticker := time.NewTicker(linkRefresh)
	defer ticker.Stop()
	for ctx.Err() == nil {
		previous := lead
		lead = s.keepLead(ctx, lead, linkLock)
		if previous != nil && previous != lead {
			sup.stop()
		}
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
	for _, check := range sup.checks {
		check.cancel()
	}
	for _, session := range sup.sessions {
		session.stop()
	}
}

// Collect the last check and start the next without blocking the leader.
// A missing result leaves the previous expiry in place. A zero deadline
// revokes access. Measure expiry from the decision, never from when the
// supervisor gets around to consuming it. Keep canceled checks until they
// finish so an unresponsive backend cannot accumulate goroutines.
func (sup *linkSupervisor) checkAccess(parent context.Context, tenants map[string]bool) map[string]time.Time {
	deadlines := make(map[string]time.Time, len(tenants))
	for tenant, check := range sup.checks {
		if !tenants[tenant] {
			check.cancel()
		}
		select {
		case expiry := <-check.done:
			if check.ctx.Err() != nil {
				expiry = time.Time{}
			}
			deadlines[tenant] = expiry
			check.cancel()
			delete(sup.checks, tenant)
		default:
			if check.ctx.Err() != nil {
				deadlines[tenant] = time.Time{}
			}
		}
	}
	for tenant := range tenants {
		if sup.checks[tenant] != nil || len(sup.checks) >= maxLinks {
			continue
		}
		ctx, cancel := context.WithTimeout(parent, 4*time.Second)
		check := &linkCheck{ctx: ctx, cancel: cancel, done: make(chan time.Time, 1)}
		sup.checks[tenant] = check
		go func() {
			var expiry time.Time
			if sup.s.Databases.Active(ctx, tenant) {
				expiry = time.Now().Add(linkExpiry)
			}
			check.done <- expiry
		}()
	}
	return deadlines
}

// Only the elected supervisor can enumerate multiple instances. Requiring
// the explicit flag keeps an empty canary from selecting every grant.
const supervisedLinks = eligibleLinks + ` AND (g.tenant_id=$1 OR ($2 AND $1::text=''))
 AND (a.label NOT LIKE 'worker-%' OR a.tenant_id=ANY($4::text[]))
 ORDER BY row_number() OVER (PARTITION BY g.tenant_id ORDER BY
 (a.active_release=g.release_id) DESC NULLS LAST,g.release_id,g.sandbox_id),g.tenant_id LIMIT $3`

func (sup *linkSupervisor) refresh(parent context.Context, lead *sqlx.Conn) bool {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	var grants []linkGrant
	m := sup.s.Databases
	// Fetch membership from the same physical connection holding the lock.
	if err := lead.SelectContext(ctx, &grants, supervisedLinks, m.Tenant, m.AllInstances, maxLinks, sup.s.hostingInstances()); err != nil || ctx.Err() != nil {
		return false
	}
	wanted := make(map[linkGrant]bool, len(grants))
	tenants := make(map[string]bool)
	for _, g := range grants {
		wanted[g] = true
		tenants[g.Tenant] = true
	}
	deadlines := sup.checkAccess(parent, tenants)
	counts := make(map[string]int)
	for g, session := range sup.sessions {
		select {
		case <-session.done:
			session.stop()
			delete(sup.sessions, g)
			continue
		default:
		}
		// Count canceled workers until they exit, including a stalled dial.
		counts[g.Tenant]++
		if !wanted[g] || session.ctx.Err() != nil {
			session.stop()
			continue
		}
		if expiry, checked := deadlines[g.Tenant]; checked && (expiry.IsZero() || !session.expiry.Reset(time.Until(expiry))) {
			session.stop()
		}
	}
	// Rotate retries so repeated failures at the front cannot consume all
	// start tokens. The query interleaves instances and favors live targets.
	for offset := range grants {
		i := (sup.next + offset) % len(grants)
		g := grants[i]
		ttl := time.Until(deadlines[g.Tenant])
		if ttl <= 0 || sup.sessions[g] != nil || (m.AllInstances && counts[g.Tenant] >= maxInstanceLinks) {
			continue
		}
		if len(sup.sessions) >= maxLinks || !sup.starts.Allow() {
			sup.next = i
			break
		}
		lifetime, stop := context.WithCancel(parent)
		session := &linkSession{ctx: lifetime, cancel: stop, expiry: time.AfterFunc(ttl, stop), done: make(chan struct{})}
		sup.sessions[g] = session
		counts[g.Tenant]++
		go sup.attach(session, g)
	}
	return parent.Err() == nil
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
	defer close(session.done)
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
		if ref.ID == "" || !sup.budget.take(ref.Tenant, ref.ID) {
			return nil, appservices.ErrUnavailable
		}
		release := func() { sup.budget.release(ref.Tenant, ref.ID) }
		if !sup.s.validGrant(ctx, g) {
			release()
			return nil, appservices.ErrUnavailable
		}
		db, err := sup.s.Databases.Dial(ctx, ref)
		if err != nil {
			release()
			return nil, appservices.ErrUnavailable
		}
		return &limitedStream{Conn: db, release: release}, nil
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

// Count pending dials too. In a shared pool one instance can consume at
// most half the stream capacity and half the admission rate across all
// of its services. The transport also limits each session at both ends.
type streamBudget struct {
	mu             sync.Mutex
	singleInstance bool
	active         int
	instances      map[string]*instanceStreams
	attempts       *rate.Limiter
}

type instanceStreams struct {
	active   int
	services map[string]int
	attempts *rate.Limiter
}

func (b *streamBudget) take(tenant, id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if tenant == "" || id == "" || b.active >= 128 {
		return false
	}
	if b.instances == nil {
		b.instances = make(map[string]*instanceStreams)
	}
	if b.attempts == nil {
		b.attempts = rate.NewLimiter(24, 48)
	}
	instance := b.instances[tenant]
	if instance == nil {
		// Keep rate history across disconnects, but bound it across churn.
		if len(b.instances) >= maxLinks {
			for key, old := range b.instances {
				if old.active == 0 && old.attempts.Tokens() >= float64(old.attempts.Burst()) {
					delete(b.instances, key)
				}
			}
			if len(b.instances) >= maxLinks {
				return false
			}
		}
		instance = &instanceStreams{services: make(map[string]int), attempts: rate.NewLimiter(12, 24)}
		b.instances[tenant] = instance
	}
	if instance.services[id] >= 48 || (!b.singleInstance && (instance.active >= 64 || !instance.attempts.Allow())) || !b.attempts.Allow() {
		return false
	}
	instance.services[id]++
	instance.active++
	b.active++
	return true
}

func (b *streamBudget) release(tenant, id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.active--
	instance := b.instances[tenant]
	instance.active--
	instance.services[id]--
	if instance.services[id] == 0 {
		delete(instance.services, id)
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
