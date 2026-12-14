package worker

import (
	"context"
	"sync"
	"time"

	ch "github.com/everstacklabs/everstack/internal/channels"
	"github.com/redis/go-redis/v9"
)

type Supervisor struct {
	Redis          *redis.Client
	Group          string
	mu             sync.Mutex
	events         map[string]*eventWindow
	nextSweep      time.Time
	Socket         string
	StartupTimeout time.Duration
}

// Register installs only the process-backed factories on the HTTP gateway.
func (s *Supervisor) Register(manager *ch.ChannelManager) {
	for platform := range platforms {
		manager.RegisterFactory(platform, s.Factory)
	}
}

func (s *Supervisor) Factory(cfg ch.ConnectorConfig, h ch.MessageHandler) (ch.Connector, error) {
	c := &connector{binding: bind(s.Group, cfg), s: s, cfg: cfg, handler: h, status: ch.StatusDisconnected}
	provider, ok := platforms[cfg.Platform]
	if !ok {
		return nil, ch.ErrConnectorConfig
	}
	return provider.proxy(c), nil
}

type connector struct {
	binding binding
	s       *Supervisor
	cfg     ch.ConnectorConfig
	handler ch.MessageHandler
	action  ch.InteractionHandler
	mu      sync.RWMutex
	status  ch.ConnectorStatus
	peer    *pipe
	cancel  context.CancelFunc
	stopped bool
}

func (c *connector) SetInteractionHandler(h ch.InteractionHandler) { c.action = h }
func (c *connector) Platform() ch.Platform                         { return c.cfg.Platform }
func (c *connector) Status() ch.ConnectorStatus                    { c.mu.RLock(); defer c.mu.RUnlock(); return c.status }

func (c *connector) Stop(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopped = true
	if c.cancel != nil {
		c.cancel()
	}
	return nil
}

func (c *connector) Start(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c.mu.Lock()
	if c.stopped || c.cancel != nil {
		c.mu.Unlock()
		return context.Canceled
	}
	c.cancel = cancel
	c.status = ch.StatusConnecting
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.peer = nil
		c.status = ch.StatusError
		if ctx.Err() != nil {
			c.status = ch.StatusDisconnected
		}
	}()
	if c.s.Group != "" {
		return c.coordinate(ctx)
	}
	return c.run(ctx)
}

func (c *connector) run(ctx context.Context) error {
	conn, closeConn, err := c.s.open(ctx)
	if err != nil {
		return errUnavailable
	}
	defer closeConn()
	peer := newPipe(ctx, conn, conn, c.receive)
	defer peer.cancel()
	c.mu.Lock()
	c.peer = peer
	c.mu.Unlock()
	timeout := c.s.StartupTimeout
	if timeout == 0 {
		timeout = 20 * time.Second
	}
	startup, done := context.WithTimeout(ctx, timeout)
	defer done()
	if err := peer.call(startup, request{Op: opInit, Config: &c.cfg}).err(); err != nil {
		return err
	}
	checkCtx := startup
	for {
		check, stop := context.WithTimeout(checkCtx, 3*time.Second)
		r := peer.call(check, request{Op: opStatus})
		stop()
		if err := r.err(); err != nil {
			return err
		}
		delay := 100 * time.Millisecond
		if r.Status == ch.StatusConnected {
			checkCtx = ctx
			delay = time.Second
			c.mu.Lock()
			c.status = ch.StatusConnected
			c.mu.Unlock()
		} else if c.Status() == ch.StatusConnected {
			return errUnavailable
		}
		select {
		case <-peer.ctx.Done():
			return errUnavailable
		case <-checkCtx.Done():
			return checkCtx.Err()
		case <-time.After(delay):
		}
	}
}

func (c *connector) receive(ctx context.Context, q request) result {
	// Trust the connection's binding, never a provider's tenant/agent fields.
	switch {
	case q.Op == opMessage && q.In != nil && c.handler != nil:
		m := *q.In
		m.TenantID, m.ChannelConfigID, m.AgentID, m.TrooperID = c.cfg.TenantID, c.cfg.ID, c.cfg.AgentID, ""
		m.Platform, m.SessionMode = c.cfg.Platform, c.cfg.SessionMode
		if ok, err := c.allow(ctx, eventKey("message", m.PlatformChannelRef, m.EventID)); !ok {
			return failure(err)
		}
		return failure(c.handler(ctx, m))
	case q.Op == opAction && q.Action != nil && c.action != nil:
		a := *q.Action
		a.TenantID, a.Platform, a.ChannelConfigID = c.cfg.TenantID, c.cfg.Platform, c.cfg.ID
		if ok, err := c.allow(ctx, eventKey("action", a.PlatformChannelRef, a.EventID)); !ok {
			return failure(err)
		}
		return failure(c.action(ctx, a))
	}
	return failure(errUnavailable)
}

func eventKey(kind, room, id string) string {
	if id == "" {
		return ""
	}
	return kind + "\x00" + room + "\x00" + id
}

func (c *connector) call(ctx context.Context, q request) result {
	ctx, done := context.WithTimeout(ctx, callTimeout)
	defer done()
	c.mu.RLock()
	remote := c.peer == nil && !c.stopped && c.status == ch.StatusConnected
	c.mu.RUnlock()
	if remote {
		return c.forward(ctx, q)
	}
	return c.local(ctx, q)
}
func (c *connector) local(ctx context.Context, q request) result {
	if ok, err := c.allow(ctx, ""); !ok {
		return failure(err)
	}
	c.mu.RLock()
	p := c.peer
	c.mu.RUnlock()
	if p == nil {
		return failure(errUnavailable)
	}
	// A caller with a short deadline must not disconnect a healthy bot.
	start := time.Now()
	r := p.call(ctx, q)
	if ctx.Err() == context.DeadlineExceeded && time.Since(start) >= callTimeout-time.Second {
		p.cancel()
	}
	return r
}

func (c *connector) Send(ctx context.Context, room, thread string, m ch.OutboundMessage) (string, error) {
	r := c.call(ctx, request{Op: opSend, Room: room, Thread: thread, Out: &m})
	return r.Ref, r.err()
}
func (c *connector) SendTyping(ctx context.Context, room string) error {
	return c.call(ctx, request{Op: opTyping, Room: room}).err()
}
func (c *connector) EditMessage(ctx context.Context, room, ref string, m ch.OutboundMessage) error {
	return c.call(ctx, request{Op: opEdit, Room: room, Ref: ref, Out: &m}).err()
}

type listingProxy struct{ *connector }

func (c *listingProxy) ListPlatformChannels(ctx context.Context) ([]ch.PlatformChannel, error) {
	r := c.call(ctx, request{Op: opList})
	return r.Channels, r.err()
}

type slackProxy struct{ *listingProxy }

func (c *slackProxy) FetchHistory(room, thread string, limit int) ([]ch.ContextMessage, error) {
	r := c.call(context.Background(), request{Op: opHistory, Room: room, Thread: thread, Limit: limit})
	return r.History, r.err()
}
