package ssh

import (
	"context"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/time/rate"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

// ProxyConfig holds configuration for the SSH proxy server.
type ProxyConfig struct {
	ListenAddr          string
	HostKeySigner       ssh.Signer
	KeyStore            *KeyStore
	SandboxManager      *sandbox.SandboxManager
	MaxSessionsPerSandbox int
	ConnRatePerIP       int // connections per minute per IP
}

// Proxy is a Go SSH server that routes connections to sandbox shells.
type Proxy struct {
	config   ProxyConfig
	listener net.Listener
	done     chan struct{}
	cancel   context.CancelFunc

	// Per-IP rate limiters
	rateMu     sync.Mutex
	rateLimits map[string]*rateLimitEntry

	// Per-sandbox session counts
	sessionMu     sync.Mutex
	sessionCounts map[string]int
}

type rateLimitEntry struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// NewProxy creates a new SSH proxy.
func NewProxy(config ProxyConfig) *Proxy {
	if config.MaxSessionsPerSandbox == 0 {
		config.MaxSessionsPerSandbox = 5
	}
	if config.ConnRatePerIP == 0 {
		config.ConnRatePerIP = 10
	}

	return &Proxy{
		config:        config,
		done:          make(chan struct{}),
		rateLimits:    make(map[string]*rateLimitEntry),
		sessionCounts: make(map[string]int),
	}
}

// Start begins listening for SSH connections.
func (p *Proxy) Start() error {
	var err error
	p.listener, err = net.Listen("tcp", p.config.ListenAddr)
	if err != nil {
		return fmt.Errorf("ssh proxy: failed to listen on %s: %w", p.config.ListenAddr, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel

	// Periodic rate limiter cleanup
	go p.cleanupRateLimiters(ctx)

	logger.WithFields("addr", p.config.ListenAddr).Info("ssh proxy: listening")

	go func() {
		defer close(p.done)
		logger.Info("ssh proxy: accept loop running (v2)")
		for {
			conn, acceptErr := p.listener.Accept()
			if acceptErr != nil {
				select {
				case <-ctx.Done():
					return
				default:
					logger.WithFields("error", acceptErr.Error()).Warn("ssh proxy: accept error")
					continue
				}
			}
			logger.WithFields("remote", conn.RemoteAddr().String()).Info("ssh proxy: accepted TCP connection")
			go p.handleConnection(ctx, conn)
		}
	}()

	return nil
}

// Stop shuts down the SSH proxy.
func (p *Proxy) Stop() {
	if p.cancel != nil {
		p.cancel()
	}
	if p.listener != nil {
		_ = p.listener.Close()
	}
	<-p.done
	logger.Info("ssh proxy: stopped")
}

// Fingerprint returns the SSH host key fingerprint.
func (p *Proxy) Fingerprint() string {
	return ssh.FingerprintSHA256(p.config.HostKeySigner.PublicKey())
}

// ─── Connection Handling ────────────────────────────────────────────────

func (p *Proxy) handleConnection(ctx context.Context, netConn net.Conn) {
	remoteAddr := netConn.RemoteAddr().String()
	host, _, _ := net.SplitHostPort(remoteAddr)

	logger.WithFields("remote", remoteAddr).Info("ssh proxy: new connection")

	// Rate limit per IP
	if !p.allowConnection(host) {
		logger.WithFields("ip", host).Warn("ssh proxy: rate limited")
		_ = netConn.Close()
		return
	}

	sshConfig := &ssh.ServerConfig{
		PublicKeyCallback: p.publicKeyCallback,
	}
	sshConfig.AddHostKey(p.config.HostKeySigner)

	logger.WithFields("remote", remoteAddr).Debug("ssh proxy: starting handshake")

	serverConn, chans, reqs, err := ssh.NewServerConn(netConn, sshConfig)
	if err != nil {
		logger.WithFields("remote", remoteAddr, "error", err.Error()).Warn("ssh proxy: handshake failed")
		_ = netConn.Close()
		return
	}
	defer serverConn.Close()

	// Discard global requests
	go ssh.DiscardRequests(reqs)

	// Use the resolved sandbox ID from auth (handles name-based login)
	sandboxID := serverConn.Permissions.Extensions["sandbox_id"]
	logger.WithFields("sandbox_id", sandboxID, "user", serverConn.User(), "remote", remoteAddr).Info("ssh proxy: authenticated")

	for newChannel := range chans {
		if newChannel.ChannelType() != "session" {
			_ = newChannel.Reject(ssh.UnknownChannelType, "only session channels are supported")
			continue
		}

		// Check session limit
		if !p.acquireSession(sandboxID) {
			_ = newChannel.Reject(ssh.ResourceShortage, "too many sessions for this sandbox")
			continue
		}

		channel, requests, acceptErr := newChannel.Accept()
		if acceptErr != nil {
			p.releaseSession(sandboxID)
			continue
		}

		go func() {
			defer p.releaseSession(sandboxID)
			p.handleSession(ctx, sandboxID, channel, requests)
		}()
	}
}

// publicKeyCallback authenticates the SSH connection.
// Username can be a sandbox id, name, or short_code. Key must belong to
// a user with access.
func (p *Proxy) publicKeyCallback(connMeta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
	idOrName := connMeta.User()
	fingerprint := ssh.FingerprintSHA256(key)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Look up sandbox by id or name in the in-memory cache, then fall
	// back to the DB so short_code-based lookups (and post-restart
	// caches that haven't repopulated yet) still resolve. The DB query
	// matches id, name, OR short_code in a single LIKE-free index hit.
	inst, ok := p.config.SandboxManager.GetBySandboxIDOrName(idOrName)
	if !ok {
		dbInst, dbErr := p.config.SandboxManager.LookupInstanceByIDFromDB(ctx, idOrName)
		if dbErr != nil {
			logger.WithFields("user", idOrName).Warn("ssh auth: sandbox not found")
			return nil, fmt.Errorf("auth failed")
		}
		inst = dbInst
	}

	if inst.LifecycleState != "" && inst.LifecycleState != sandbox.LifecycleRunning {
		logger.WithFields("user", idOrName, "sandbox_id", inst.ID, "lifecycle", inst.LifecycleState).Warn("ssh auth: sandbox not running")
		return nil, fmt.Errorf("auth failed")
	}

	sandboxID := inst.ID
	tenantID := inst.Config.TenantID

	// Find key by fingerprint within tenant
	sshKey, err := p.config.KeyStore.LookupKeyByFingerprint(ctx, tenantID, fingerprint)
	if err != nil {
		logger.WithFields("user", idOrName, "sandbox_id", sandboxID, "fingerprint", fingerprint, "error", err.Error()).Warn("ssh auth: key lookup failed")
		return nil, fmt.Errorf("auth failed")
	}

	// Check ACL
	hasAccess, err := p.config.KeyStore.CheckAccess(ctx, sandboxID, sshKey.UserID, tenantID)
	if err != nil || !hasAccess {
		logger.WithFields("user", idOrName, "sandbox_id", sandboxID, "user_id", sshKey.UserID, "has_access", hasAccess).Warn("ssh auth: access denied")
		return nil, fmt.Errorf("auth failed")
	}

	// Update last used
	go p.config.KeyStore.TouchKeyLastUsed(context.Background(), sshKey.ID)

	return &ssh.Permissions{
		Extensions: map[string]string{
			"user_id":    sshKey.UserID,
			"tenant_id":  tenantID,
			"sandbox_id": sandboxID,
		},
	}, nil
}

// handleSession handles an SSH session channel (shell request).
func (p *Proxy) handleSession(ctx context.Context, sandboxID string, channel ssh.Channel, requests <-chan *ssh.Request) {
	defer channel.Close()

	var shellStarted bool
	var shellSession *sandbox.ShellSession

	for req := range requests {
		switch req.Type {
		case "pty-req":
			// Accept PTY request — dimensions are handled on shell request
			if req.WantReply {
				_ = req.Reply(true, nil)
			}

		case "window-change":
			if shellSession != nil && shellSession.Resize != nil && len(req.Payload) >= 8 {
				cols := uint16(req.Payload[0])<<8 | uint16(req.Payload[1])
				rows := uint16(req.Payload[2])<<8 | uint16(req.Payload[3])
				_ = shellSession.Resize(rows, cols)
			}
			if req.WantReply {
				_ = req.Reply(true, nil)
			}

		case "shell":
			if shellStarted {
				if req.WantReply {
					_ = req.Reply(false, nil)
				}
				continue
			}
			shellStarted = true

			sess, err := p.config.SandboxManager.ShellBySandboxID(ctx, sandboxID, []string{"/bin/sh"})
			if err != nil {
				logger.WithFields("sandbox_id", sandboxID, "error", err.Error()).Warn("ssh proxy: failed to open shell")
				if req.WantReply {
					_ = req.Reply(false, nil)
				}
				return
			}
			shellSession = sess

			if req.WantReply {
				_ = req.Reply(true, nil)
			}

			// Bidirectional I/O proxy
			var wg sync.WaitGroup
			wg.Add(2)

			go func() {
				defer wg.Done()
				_, _ = io.Copy(channel, sess.Conn)
				_ = channel.CloseWrite()
			}()

			go func() {
				defer wg.Done()
				_, _ = io.Copy(sess.Conn, channel)
				_ = sess.Conn.Close()
			}()

			wg.Wait()
			return

		case "env":
			// Ignore env requests
			if req.WantReply {
				_ = req.Reply(true, nil)
			}

		default:
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
		}
	}
}

// ─── Rate Limiting ──────────────────────────────────────────────────────

func (p *Proxy) allowConnection(ip string) bool {
	p.rateMu.Lock()
	defer p.rateMu.Unlock()

	entry, ok := p.rateLimits[ip]
	if !ok {
		// tokens per second = ConnRatePerIP / 60, burst = ConnRatePerIP
		r := rate.Limit(float64(p.config.ConnRatePerIP) / 60.0)
		entry = &rateLimitEntry{
			limiter:  rate.NewLimiter(r, p.config.ConnRatePerIP),
			lastSeen: time.Now(),
		}
		p.rateLimits[ip] = entry
	}
	entry.lastSeen = time.Now()
	return entry.limiter.Allow()
}

func (p *Proxy) cleanupRateLimiters(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.rateMu.Lock()
			cutoff := time.Now().Add(-10 * time.Minute)
			for ip, entry := range p.rateLimits {
				if entry.lastSeen.Before(cutoff) {
					delete(p.rateLimits, ip)
				}
			}
			p.rateMu.Unlock()
		}
	}
}

// ─── Session Counting ───────────────────────────────────────────────────

func (p *Proxy) acquireSession(sandboxID string) bool {
	p.sessionMu.Lock()
	defer p.sessionMu.Unlock()

	count := p.sessionCounts[sandboxID]
	if count >= p.config.MaxSessionsPerSandbox {
		return false
	}
	p.sessionCounts[sandboxID] = count + 1
	return true
}

func (p *Proxy) releaseSession(sandboxID string) {
	p.sessionMu.Lock()
	defer p.sessionMu.Unlock()

	count := p.sessionCounts[sandboxID]
	if count <= 1 {
		delete(p.sessionCounts, sandboxID)
	} else {
		p.sessionCounts[sandboxID] = count - 1
	}
}
