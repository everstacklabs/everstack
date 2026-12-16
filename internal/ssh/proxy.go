package ssh

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/jmoiron/sqlx"
	"golang.org/x/crypto/ssh"
	"golang.org/x/time/rate"
)

// ProxyConfig holds configuration for the SSH proxy server.
type ProxyConfig struct {
	ListenAddr                string
	HostKeySigner             ssh.Signer
	KeyStore                  *KeyStore
	SandboxManager            *sandbox.SandboxManager
	AuthorizationDB           *sqlx.DB // nil on standalone self-hosted
	MaxSessionsPerSandbox     int
	ProductionRecheckInterval time.Duration
	ConnRatePerIP             int // connections per minute per IP
	// Traffic counts authenticated connections on the sandbox's Network
	// page. Nil disables counting.
	Traffic *sandbox.TrafficRecorder
}

// Proxy is a Go SSH server that routes connections to sandbox shells.
type Proxy struct {
	config        ProxyConfig
	sandboxLookup sandboxLookupResolver
	listener      net.Listener
	done          chan struct{}
	cancel        context.CancelFunc

	// Per-IP rate limiters
	rateMu     sync.Mutex
	rateLimits map[string]*rateLimitEntry

	// Per-sandbox session counts
	sessionMu     sync.Mutex
	sessionCounts map[string]int

	// Per-IP auth-failure tracker. When an IP racks up too many
	// failed pubkey handshakes in a short window we ban it for a
	// while — first-line defense against fingerprint enumeration /
	// credential probing now that the listener is public on :2222.
	banMu sync.Mutex
	bans  map[string]*banEntry

	// tenantActiveFn reports whether a tenant's instance may run compute.
	// Nil treats every tenant as active.
	tenantActiveFn atomic.Pointer[func(ctx context.Context, tenantID string) bool]
}

type sandboxLookupResolver interface {
	GetBySandboxIDOrNameInScope(string, sandbox.TenantInstanceScope) (*sandbox.Instance, bool)
	LookupInstanceByIDFromDBInScope(context.Context, string, sandbox.TenantInstanceScope) (*sandbox.Instance, error)
	GetBySandboxIDOrShortCodeInScope(string, sandbox.TenantInstanceScope) (*sandbox.Instance, bool)
	LookupInstanceByIDOrShortCodeFromDBInScope(context.Context, string, sandbox.TenantInstanceScope) (*sandbox.Instance, error)
	GetBySandboxNameInScope(string, sandbox.TenantInstanceScope) (*sandbox.Instance, bool)
	LookupInstanceByNameFromDBInScope(context.Context, string, sandbox.TenantInstanceScope) (*sandbox.Instance, error)
}

// errInstancePaused is returned from the auth callbacks when the sandbox's
// instance is paused. SSH never shows callback errors to the client; the text
// is for server logs.
var errInstancePaused = errors.New("auth failed: instance is paused (over plan instance limit or stopped); resume it to use SSH")

// SetTenantActiveFn installs the paused-instance gate. fn returns false when
// the tenant's instance is paused; SSH auth into its sandboxes is then
// refused. Passing nil treats every tenant as active. Safe for concurrent use.
func (p *Proxy) SetTenantActiveFn(fn func(ctx context.Context, tenantID string) bool) {
	if fn == nil {
		p.tenantActiveFn.Store(nil)
		return
	}
	p.tenantActiveFn.Store(&fn)
}

// pausedTenant returns the first of ids whose instance is paused.
func (p *Proxy) pausedTenant(ctx context.Context, ids ...string) (string, bool) {
	ptr := p.tenantActiveFn.Load()
	if ptr == nil {
		return "", false
	}
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		if !(*ptr)(ctx, id) {
			return id, true
		}
	}
	return "", false
}

type rateLimitEntry struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// banEntry tracks the rolling auth-failure history for one IP plus
// any active ban. Sliding window: each failure timestamps into a slice;
// the slice is trimmed to entries newer than `failureWindow`. When the
// trimmed length crosses `maxFailuresPerWindow`, `bannedUntil` extends
// from now() by `banDuration`.
type banEntry struct {
	failures    []time.Time
	bannedUntil time.Time
	// rejected counts connections refused at accept during the CURRENT ban.
	// Reset each time a ban is armed so the operator gets one line per ban
	// rather than one per probe.
	rejected int
}

// Ban policy. Tunable here (not config) because the right values fall
// out of "what does abuse traffic look like" rather than "what does
// the customer want" — same reason we hard-code the rate limit.
const (
	failureWindow        = 5 * time.Minute
	maxFailuresPerWindow = 5 // 5 bad keys in 5 min and the IP is hot
	banDuration          = 30 * time.Minute

	// Slow tier. The fast window only catches a scanner that hurries. A
	// probe pacing itself below 5-per-5-minutes never accumulates enough
	// history to trip it, because every failure older than failureWindow is
	// trimmed away before the threshold is checked. On eu-gra-1-prod one
	// source sent 1,649 failed handshakes over 14 hours — roughly one every
	// three minutes, comfortably under the fast threshold — and was never
	// banned once.
	//
	// The slow tier is deliberately more forgiving than a scaled-up fast
	// tier: one address can be a NAT with many legitimate users behind it,
	// so the threshold sits well above what a person fumbling their key
	// would produce, and the ban is short. A successful handshake still
	// clears all of it.
	slowFailureWindow        = 2 * time.Hour
	maxFailuresPerSlowWindow = 20
	slowBanDuration          = 2 * time.Hour
)

// NewProxy creates a new SSH proxy.
func NewProxy(config ProxyConfig) *Proxy {
	if config.ProductionRecheckInterval <= 0 {
		config.ProductionRecheckInterval = sandbox.ProductionRecheckInterval
	}
	if config.MaxSessionsPerSandbox == 0 {
		config.MaxSessionsPerSandbox = 5
	}
	if config.ConnRatePerIP == 0 {
		config.ConnRatePerIP = 10
	}

	p := &Proxy{
		config:        config,
		done:          make(chan struct{}),
		rateLimits:    make(map[string]*rateLimitEntry),
		sessionCounts: make(map[string]int),
		bans:          make(map[string]*banEntry),
	}
	if config.SandboxManager != nil {
		p.sandboxLookup = config.SandboxManager
	}
	return p
}

// isBanned returns true if `ip` is currently in the banned window.
// Lock-free hot path: take the mutex only inside.
func (p *Proxy) isBanned(ip string) bool {
	if ip == "" {
		return false
	}
	p.banMu.Lock()
	defer p.banMu.Unlock()
	entry, ok := p.bans[ip]
	if !ok {
		return false
	}
	return time.Now().Before(entry.bannedUntil)
}

// noteBannedRejection reports whether ip is currently banned and, if so, how
// many connections this ban has now refused at accept.
//
// A ban does not stop a scanner knocking; it only stops it getting a banner.
// Logging every refusal at Warn just moves the noise from the handshake path
// to the accept path, and a line describing the ban working is even less
// actionable than the failure that caused it. The caller announces the first
// refusal per ban and drops the rest to Debug.
func (p *Proxy) noteBannedRejection(ip string) (bool, int) {
	if ip == "" {
		return false, 0
	}
	p.banMu.Lock()
	defer p.banMu.Unlock()
	entry, ok := p.bans[ip]
	if !ok || !time.Now().Before(entry.bannedUntil) {
		return false, 0
	}
	entry.rejected++
	return true, entry.rejected
}

// recordAuthFailure records one failed handshake for an IP and arms a ban once
// either threshold trips. It returns how many failures that IP has produced
// inside the fast window, so the caller can log the first one loudly and the
// repeats quietly.
//
// History is trimmed to slowFailureWindow rather than failureWindow, and capped
// so a flood cannot grow the slice without bound. The cap is safe for the fast
// threshold too: if more than maxFailuresPerSlowWindow failures land inside
// failureWindow, the fast threshold is already met several times over.
func (p *Proxy) recordAuthFailure(ip string) int {
	if ip == "" {
		return 0
	}
	now := time.Now()

	p.banMu.Lock()
	defer p.banMu.Unlock()

	entry, ok := p.bans[ip]
	if !ok {
		entry = &banEntry{}
		p.bans[ip] = entry
	}
	entry.failures = appendFailure(entry.failures, now)

	recent := countFailuresSince(entry.failures, now.Add(-failureWindow))
	sustained := len(entry.failures)

	switch {
	case recent >= maxFailuresPerWindow && now.After(entry.bannedUntil):
		entry.bannedUntil = now.Add(banDuration)
		entry.rejected = 0
		logger.WithFields(
			"ip", ip,
			"failures", recent,
			"window_minutes", int(failureWindow.Minutes()),
			"ban_minutes", int(banDuration.Minutes()),
		).Warn("ssh proxy: banning IP for repeated auth failures")
	case sustained >= maxFailuresPerSlowWindow && now.After(entry.bannedUntil):
		entry.bannedUntil = now.Add(slowBanDuration)
		entry.rejected = 0
		logger.WithFields(
			"ip", ip,
			"failures", sustained,
			"window_minutes", int(slowFailureWindow.Minutes()),
			"ban_minutes", int(slowBanDuration.Minutes()),
		).Warn("ssh proxy: banning IP for sustained low-rate auth failures")
	}

	return recent
}

// appendFailure adds one timestamp, drops anything older than
// slowFailureWindow, and keeps at most maxFailuresPerSlowWindow entries so a
// single address cannot grow this slice without bound.
func appendFailure(failures []time.Time, now time.Time) []time.Time {
	cutoff := now.Add(-slowFailureWindow)
	keep := failures[:0]
	for _, t := range failures {
		if t.After(cutoff) {
			keep = append(keep, t)
		}
	}
	keep = append(keep, now)
	if overflow := len(keep) - maxFailuresPerSlowWindow; overflow > 0 {
		keep = keep[overflow:]
	}
	return keep
}

// countFailuresSince counts entries newer than cutoff.
func countFailuresSince(failures []time.Time, cutoff time.Time) int {
	n := 0
	for _, t := range failures {
		if t.After(cutoff) {
			n++
		}
	}
	return n
}

// recordAuthSuccess clears any soft state for an IP after a successful
// handshake — they proved they have a valid key, no point holding past
// failures against them.
func (p *Proxy) recordAuthSuccess(ip string) {
	if ip == "" {
		return
	}
	p.banMu.Lock()
	defer p.banMu.Unlock()
	delete(p.bans, ip)
}

// cleanupBans drops ban entries whose ban has fully expired AND whose
// failure history is empty. Bounded by the periodic cleanup loop. Trimming
// uses the slow window so a low-rate scanner's history survives long enough
// for the sustained threshold to see it.
func (p *Proxy) cleanupBans() {
	now := time.Now()
	cutoff := now.Add(-slowFailureWindow)
	p.banMu.Lock()
	defer p.banMu.Unlock()
	for ip, entry := range p.bans {
		// Trim stale failures.
		keep := entry.failures[:0]
		for _, t := range entry.failures {
			if t.After(cutoff) {
				keep = append(keep, t)
			}
		}
		entry.failures = keep
		if len(entry.failures) == 0 && now.After(entry.bannedUntil) {
			delete(p.bans, ip)
		}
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
	go p.cleanupBansLoop(ctx)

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

	// Banned IPs get cut at the TCP layer — don't even start TLS/SSH
	// negotiation. Saves cycles and denies the attacker any signal
	// (no auth-failed banner, no key-exchange detail) about which keys
	// might be valid in this tenant.
	if banned, rejections := p.noteBannedRejection(host); banned {
		if rejections <= 1 {
			logger.WithFields("ip", host).Warn("ssh proxy: banned IP rejected at accept")
		} else {
			logger.WithFields("ip", host, "rejections", rejections).Debug("ssh proxy: banned IP rejected at accept")
		}
		_ = netConn.Close()
		return
	}

	// Rate limit per IP
	if !p.allowConnection(host) {
		logger.WithFields("ip", host).Warn("ssh proxy: rate limited")
		_ = netConn.Close()
		return
	}

	// A host-key scan, TCP health probe, or "none" method discovery is not
	// a rejected credential. Counting those bans innocent clients behind the
	// same NAT before they have a chance to authenticate.
	credentialRejected := false
	sshConfig := &ssh.ServerConfig{
		PublicKeyCallback:           p.publicKeyCallback,
		KeyboardInteractiveCallback: p.keyboardInteractiveCallback,
		AuthLogCallback: func(_ ssh.ConnMetadata, method string, err error) {
			if method != "none" && err != nil {
				credentialRejected = true
			}
		},
	}
	sshConfig.AddHostKey(p.config.HostKeySigner)

	logger.WithFields("remote", remoteAddr).Debug("ssh proxy: starting handshake")

	serverConn, chans, reqs, err := ssh.NewServerConn(netConn, sshConfig)
	if err != nil {
		// Count rejected authentication methods, including clients that
		// disconnect after a rejection. Pre-auth transport failures never
		// enter the credential-failure budget; connection rate limits still
		// apply to all connections.
		if !credentialRejected {
			logger.WithFields("remote", remoteAddr, "error", err.Error()).Debug("ssh proxy: connection ended without rejected credentials")
			_ = netConn.Close()
			return
		}
		// Every unauthenticated probe from the internet reaches here. Logging
		// all of them at Warn is noise by construction: one source produced
		// 1,649 Warn lines in 14 hours on eu-gra-1-prod without a single one
		// being actionable. The first failure in a window still gets an
		// operator's attention; the repeats stay available at Debug.
		if failures := p.recordAuthFailure(host); failures <= 1 {
			logger.WithFields("remote", remoteAddr, "error", err.Error()).Warn("ssh proxy: handshake failed")
		} else {
			logger.WithFields(
				"remote", remoteAddr,
				"error", err.Error(),
				"failures_in_window", failures,
			).Debug("ssh proxy: handshake failed")
		}
		_ = netConn.Close()
		return
	}
	// Successful handshake — clear any prior ban state for this IP
	// (legitimate users sometimes typo a key name then fix it).
	p.recordAuthSuccess(host)
	defer serverConn.Close()

	// Discard global requests
	go ssh.DiscardRequests(reqs)

	// Use the resolved sandbox ID from auth (handles name-based login)
	sandboxID := serverConn.Permissions.Extensions["sandbox_id"]
	logger.WithFields("sandbox_id", sandboxID, "user", serverConn.User(), "remote", remoteAddr).Info("ssh proxy: authenticated")
	ext := serverConn.Permissions.Extensions
	credential := ext["key_id"]
	if credential == "" {
		credential = ext["token_id"]
	}
	ctx = sandbox.WithShellCaller(ctx, sandbox.ShellCaller{Transport: "ssh", UserID: ext["user_id"], CredentialID: credential, PeerIP: host})
	p.config.Traffic.RecordSSH(serverConn.Permissions.Extensions["sandbox_tenant_id"], sandboxID)

	var active *sync.Map
	if p.config.SandboxManager.ProductionEnabled(ext["instance_id"]) {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		active = &sync.Map{}
		go p.reviewConnection(ctx, serverConn, ext, active)
	}
	for newChannel := range chans {
		if newChannel.ChannelType() != "session" {
			_ = newChannel.Reject(ssh.UnknownChannelType, "only session channels are supported")
			continue
		}

		// A client can keep an authenticated connection idle and open another
		// session after placement. Recheck at channel admission as well.
		if p.checkChannel(ctx, ext) != nil {
			_ = newChannel.Reject(ssh.Prohibited, "auth failed")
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

		if active != nil {
			active.Store(channel, struct{}{})
		}
		go func() {
			defer p.releaseSession(sandboxID)
			if active != nil {
				defer active.Delete(channel)
			}
			p.handleSession(ctx, ext, channel, requests)
		}()
	}
}

// A connection context carries a shell identity but no entry decision.
// Only refresh credentials if the machine now requires one. Unplaced
// channels keep the original handshake grant and pay for one lookup.
func (p *Proxy) checkChannel(ctx context.Context, ext map[string]string) error {
	err := p.config.SandboxManager.CheckMachineWrite(projects.DenyProductionWrite(ctx), ext["instance_id"], ext["sandbox_id"], "")
	if !errors.Is(err, sandbox.ErrProductionForbidden) {
		return err
	}
	path := "ssh_user_key"
	if ext["token_id"] != "" {
		path = "ssh_temporary_token"
	}
	return p.checkShell(ctx, ext["user_id"], ext["instance_id"], ext["sandbox_id"], path, true)
}

// publicKeyCallback authenticates the SSH connection.
// Username can be a sandbox id, name, or short_code. Key must belong to
// a user with access.
func (p *Proxy) publicKeyCallback(connMeta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
	idOrName := connMeta.User()
	fingerprint := ssh.FingerprintSHA256(key)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if IsSandboxSSHTokenValue(idOrName) {
		p.logSSHAudit("ssh_token_username_rejected",
			"user", tokenLogPrefix(idOrName),
			"remote", connMeta.RemoteAddr().String(),
		).Warn("ssh audit: token username rejected")
		return nil, fmt.Errorf("auth failed")
	}

	keys, err := p.config.KeyStore.LookupKeysByFingerprint(ctx, fingerprint)
	if err != nil {
		logger.WithFields("user", idOrName, "fingerprint", fingerprint, "error", err.Error()).Warn("ssh auth: key lookup failed")
		return nil, fmt.Errorf("auth failed")
	}
	if len(keys) == 0 {
		logger.WithFields("user", idOrName, "fingerprint", fingerprint).Warn("ssh auth: key not found")
		return nil, fmt.Errorf("auth failed")
	}

	// Sandbox ids and short codes are globally unique. Resolve them across
	// every tenant candidate before considering display names, so key-row
	// creation order cannot change the destination.
	for i := range keys {
		sshKey := &keys[i]
		scope := sshKeyScope(sshKey)
		inst, lookupErr := p.lookupSandboxByIDOrShortCodeInScope(ctx, idOrName, scope)
		if lookupErr != nil {
			logger.WithFields("user", idOrName, "tenant_id", sshKey.TenantID, "error", lookupErr.Error()).Warn("ssh auth: sandbox identifier lookup failed")
			return nil, fmt.Errorf("auth failed")
		}
		if inst == nil {
			continue
		}
		return p.authorizePublicKeySandbox(ctx, idOrName, sshKey, scope, inst)
	}

	// Display names are tenant-local. They are safe only when exactly one
	// candidate tenant has a running sandbox with that name.
	nameMatches := make([]publicKeySandboxMatch, 0, 1)
	seenTenants := make(map[string]struct{}, len(keys))
	for i := range keys {
		sshKey := &keys[i]
		if _, seen := seenTenants[sshKey.TenantID]; seen {
			continue
		}
		seenTenants[sshKey.TenantID] = struct{}{}
		scope := sshKeyScope(sshKey)
		inst, lookupErr := p.lookupSandboxByNameInScope(ctx, idOrName, scope)
		if lookupErr != nil {
			logger.WithFields("user", idOrName, "tenant_id", sshKey.TenantID, "error", lookupErr.Error()).Warn("ssh auth: sandbox name lookup failed")
			return nil, fmt.Errorf("auth failed")
		}
		if !isSandboxRunningForSSH(inst) {
			continue
		}
		nameMatches = append(nameMatches, publicKeySandboxMatch{key: sshKey, scope: scope, instance: inst})
	}
	if len(nameMatches) > 1 {
		logger.WithFields("user", idOrName, "candidate_count", len(nameMatches)).Warn("ssh auth: sandbox name is ambiguous; connect with the sandbox id or short code")
		return nil, fmt.Errorf("auth failed: sandbox name is ambiguous; connect with the sandbox id or short code")
	}
	if len(nameMatches) == 1 {
		match := nameMatches[0]
		return p.authorizePublicKeySandbox(ctx, idOrName, match.key, match.scope, match.instance)
	}

	if pausedErr := p.pausedKeyCandidate(ctx, idOrName, keys); pausedErr != nil {
		return nil, pausedErr
	}
	logger.WithFields("user", idOrName, "fingerprint", fingerprint).Warn("ssh auth: no scoped sandbox access matched")
	return nil, fmt.Errorf("auth failed")
}

type publicKeySandboxMatch struct {
	key      *UserSSHKey
	scope    sandbox.TenantInstanceScope
	instance *sandbox.Instance
}

func sshKeyScope(key *UserSSHKey) sandbox.TenantInstanceScope {
	return sandbox.TenantInstanceScope{
		OrganizationID: key.TenantID,
		TenantID:       key.TenantID,
		InstanceID:     key.TenantID,
	}
}

func (p *Proxy) pausedKeyCandidate(ctx context.Context, idOrName string, keys []UserSSHKey) error {
	var pausedErr error
	for i := range keys {
		sshKey := &keys[i]
		if paused, ok := p.pausedTenant(ctx, sshKey.TenantID); ok {
			p.logSSHAudit("ssh_key_auth_denied",
				"user", idOrName,
				"tenant_id", paused,
				"ssh_user_id", sshKey.UserID,
				"key_id", sshKey.ID,
				"reason", "instance_paused",
			).Info("ssh audit: key auth denied; instance is paused")
			pausedErr = errInstancePaused
		}
	}
	return pausedErr
}

func (p *Proxy) authorizePublicKeySandbox(
	ctx context.Context,
	idOrName string,
	sshKey *UserSSHKey,
	scope sandbox.TenantInstanceScope,
	inst *sandbox.Instance,
) (*ssh.Permissions, error) {
	if retention.Enabled(contextkeys.WithTenantID(ctx, sshKey.TenantID)) {
		return nil, retention.ErrContentPersistence
	}
	if paused, ok := p.pausedTenant(ctx, sshKey.TenantID); ok {
		p.logSSHAudit("ssh_key_auth_denied",
			"user", idOrName,
			"tenant_id", paused,
			"ssh_user_id", sshKey.UserID,
			"key_id", sshKey.ID,
			"reason", "instance_paused",
		).Info("ssh audit: key auth denied; instance is paused")
		return nil, errInstancePaused
	}
	if !isSandboxRunningForSSH(inst) {
		logger.WithFields("user", idOrName, "sandbox_id", inst.ID, "status", inst.Status, "lifecycle", inst.LifecycleState).Warn("ssh auth: sandbox not running")
		return nil, fmt.Errorf("auth failed")
	}

	sandboxID := inst.ID
	tenantID := inst.Config.TenantID
	if tenantID == "" {
		tenantID = scope.SandboxTenantID()
	}
	if paused, ok := p.pausedTenant(ctx, tenantID); ok {
		p.logSSHAudit("ssh_key_auth_denied",
			"user", idOrName,
			"sandbox_id", sandboxID,
			"tenant_id", paused,
			"ssh_user_id", sshKey.UserID,
			"reason", "instance_paused",
		).Info("ssh audit: key auth denied; instance is paused")
		return nil, errInstancePaused
	}

	hasAccess, accessErr := p.config.KeyStore.CheckAccess(ctx, sandboxID, sshKey.UserID, tenantID)
	if accessErr != nil || !hasAccess {
		p.logSSHAudit("ssh_key_auth_denied",
			"user", idOrName,
			"sandbox_id", sandboxID,
			"tenant_id", tenantID,
			"ssh_user_id", sshKey.UserID,
			"has_access", hasAccess,
		).Warn("ssh audit: key auth denied")
		return nil, fmt.Errorf("auth failed")
	}

	// API-key principals have a separate grant model. Their historical
	// hash-derived aliases and stable IDs are not human user identities.
	// SSH has one answer for every refusal, outage included: "auth failed".
	entryInstanceID := inst.InstanceID
	if entryInstanceID == "" {
		entryInstanceID = tenantID
	}
	if !p.authorizedShell(ctx, sshKey.UserID, entryInstanceID, sandboxID, "ssh_user_key") {
		return nil, fmt.Errorf("auth failed")
	}
	go p.config.KeyStore.TouchKeyLastUsed(context.Background(), sshKey.ID)
	p.logSSHAudit("ssh_key_auth_succeeded",
		"user", idOrName,
		"sandbox_id", sandboxID,
		"tenant_id", tenantID,
		"ssh_user_id", sshKey.UserID,
		"key_id", sshKey.ID,
	).Info("ssh audit: key auth succeeded")

	return &ssh.Permissions{
		Extensions: map[string]string{
			"user_id":     sshKey.UserID,
			"instance_id": entryInstanceID,
			"key_id":      fmt.Sprint(sshKey.ID),
			"tenant_id":   tenantID,
			"sandbox_id":  sandboxID,
			// The tenant the sandbox row is stored under, which is what
			// its traffic is read back by.
			"sandbox_tenant_id": inst.Config.TenantID,
		},
	}, nil
}

func (p *Proxy) keyboardInteractiveCallback(connMeta ssh.ConnMetadata, challenge ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
	idOrName := connMeta.User()
	if !IsSandboxSSHTokenValue(idOrName) {
		answers, err := challenge(
			"Everstack temporary SSH token",
			"Paste the temporary SSH token generated for this sandbox.",
			[]string{"Token: "},
			[]bool{false},
		)
		if err != nil || len(answers) != 1 || strings.TrimSpace(answers[0]) == "" {
			p.logSSHAudit("ssh_token_prompt_failed",
				"user", idOrName,
				"remote", connMeta.RemoteAddr().String(),
			).Warn("ssh audit: token prompt failed")
			return nil, fmt.Errorf("auth failed")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return p.tokenPermissions(ctx, connMeta, strings.TrimSpace(answers[0]), idOrName)
	}
	p.logSSHAudit("ssh_token_username_rejected",
		"user", tokenLogPrefix(idOrName),
		"remote", connMeta.RemoteAddr().String(),
	).Warn("ssh audit: token username rejected")
	return nil, fmt.Errorf("auth failed")
}

func (p *Proxy) tokenPermissions(ctx context.Context, connMeta ssh.ConnMetadata, rawToken, idOrName string) (*ssh.Permissions, error) {
	token, err := p.config.KeyStore.LookupActiveSandboxSSHToken(ctx, rawToken)
	if err != nil {
		p.logSSHAudit("ssh_token_auth_failed",
			"token_prefix", tokenLogPrefix(rawToken),
			"user", idOrName,
			"remote", connMeta.RemoteAddr().String(),
			"reason", "lookup_failed",
			"error", err.Error(),
		).Warn("ssh audit: token auth failed")
		return nil, fmt.Errorf("auth failed")
	}

	scope := sandbox.SandboxScope{
		OrganizationID: token.OrganizationID,
		TenantID:       token.TenantID,
		InstanceID:     token.InstanceID,
		SandboxID:      token.SandboxID,
	}.Normalize()
	if !scope.Complete() {
		p.logSSHAudit("ssh_token_auth_failed",
			"sandbox_id", token.SandboxID,
			"token_id", token.ID,
			"token_prefix", token.TokenPrefix,
			"reason", "scope_incomplete",
		).Warn("ssh audit: token auth failed")
		return nil, fmt.Errorf("auth failed")
	}
	if paused, ok := p.pausedTenant(ctx, token.TenantID, token.InstanceID); ok {
		p.logSSHAudit("ssh_token_auth_failed",
			"sandbox_id", token.SandboxID,
			"tenant_id", paused,
			"token_id", token.ID,
			"token_prefix", token.TokenPrefix,
			"reason", "instance_paused",
		).Info("ssh audit: token auth denied; instance is paused")
		return nil, errInstancePaused
	}

	policyCtx := contextkeys.WithTenantID(ctx, scope.TenantID)
	policyCtx = contextkeys.WithRequestInstanceScope(policyCtx, contextkeys.RequestInstanceScope{OrganizationID: scope.OrganizationID, InstanceID: scope.InstanceID})
	if retention.Enabled(policyCtx) {
		return nil, retention.ErrContentPersistence
	}
	inst, lookupErr := p.lookupSandboxByIdentifierInScope(ctx, token.SandboxID, scope.TenantInstance())
	if lookupErr != nil || inst == nil {
		p.logSSHAudit("ssh_token_auth_failed",
			"sandbox_id", token.SandboxID,
			"token_id", token.ID,
			"token_prefix", token.TokenPrefix,
			"reason", "sandbox_not_found",
		).Warn("ssh audit: token auth failed")
		return nil, fmt.Errorf("auth failed")
	}
	if idOrName != "" {
		requested, requestedErr := p.lookupSandboxByIdentifierInScope(ctx, idOrName, scope.TenantInstance())
		if requestedErr != nil || requested == nil || requested.ID != token.SandboxID {
			p.logSSHAudit("ssh_token_auth_failed",
				"user", idOrName,
				"sandbox_id", token.SandboxID,
				"token_id", token.ID,
				"token_prefix", token.TokenPrefix,
				"reason", "username_scope_mismatch",
			).Warn("ssh audit: token auth failed")
			return nil, fmt.Errorf("auth failed")
		}
	}
	if !isSandboxRunningForSSH(inst) {
		p.logSSHAudit("ssh_token_auth_failed",
			"sandbox_id", inst.ID,
			"token_id", token.ID,
			"token_prefix", token.TokenPrefix,
			"status", inst.Status,
			"lifecycle", inst.LifecycleState,
			"reason", "sandbox_not_running",
		).Warn("ssh audit: token auth failed")
		return nil, fmt.Errorf("auth failed")
	}
	if !scope.MatchesInstance(inst) {
		p.logSSHAudit("ssh_token_auth_failed",
			"sandbox_id", inst.ID,
			"token_id", token.ID,
			"token_prefix", token.TokenPrefix,
			"reason", "sandbox_scope_mismatch",
		).Warn("ssh audit: token auth failed")
		return nil, fmt.Errorf("auth failed")
	}

	// Resolve the organization from the server's instance row, never from the
	// token's organization field. Recheck the human creator at every use.
	entryInstanceID := inst.InstanceID
	if entryInstanceID == "" {
		entryInstanceID = inst.Config.TenantID
	}
	if !p.authorizedShell(ctx, token.CreatedBy, entryInstanceID, inst.ID, "ssh_temporary_token") {
		return nil, fmt.Errorf("auth failed")
	}
	remoteIP, _, _ := net.SplitHostPort(connMeta.RemoteAddr().String())
	go p.config.KeyStore.TouchSandboxSSHToken(context.Background(), token.ID, remoteIP)
	p.logSSHAudit("ssh_token_auth_succeeded",
		"organization_id", token.OrganizationID,
		"tenant_id", token.TenantID,
		"instance_id", token.InstanceID,
		"sandbox_id", token.SandboxID,
		"token_id", token.ID,
		"token_prefix", token.TokenPrefix,
		"created_by", token.CreatedBy,
		"remote_ip", remoteIP,
	).Info("ssh audit: token auth succeeded")

	return &ssh.Permissions{
		Extensions: map[string]string{
			"auth_method":       "ssh_token",
			"token_id":          token.ID,
			"user_id":           token.CreatedBy,
			"organization_id":   token.OrganizationID,
			"tenant_id":         token.TenantID,
			"instance_id":       entryInstanceID,
			"sandbox_id":        token.SandboxID,
			"sandbox_tenant_id": inst.Config.TenantID,
		},
	}, nil
}

func isSandboxRunningForSSH(inst *sandbox.Instance) bool {
	if inst == nil {
		return false
	}
	if inst.LifecycleState != "" {
		return inst.LifecycleState == sandbox.LifecycleRunning
	}
	return inst.Status == sandbox.StatusRunning
}

func (p *Proxy) lookupSandboxByIdentifierInScope(ctx context.Context, idOrName string, scope sandbox.TenantInstanceScope) (*sandbox.Instance, error) {
	if p.sandboxLookup == nil {
		return nil, nil
	}
	if !scope.HasSandboxTenant() {
		return nil, fmt.Errorf("sandbox lookup is unavailable")
	}
	inst, ok := p.sandboxLookup.GetBySandboxIDOrNameInScope(idOrName, scope)
	if ok && inst != nil {
		return inst, nil
	}
	dbInst, dbErr := p.sandboxLookup.LookupInstanceByIDFromDBInScope(ctx, idOrName, scope)
	if dbErr != nil {
		if errors.Is(dbErr, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, dbErr
	}
	return dbInst, nil
}

func (p *Proxy) lookupSandboxByIDOrShortCodeInScope(ctx context.Context, identifier string, scope sandbox.TenantInstanceScope) (*sandbox.Instance, error) {
	if p.sandboxLookup == nil {
		return nil, nil
	}
	if !scope.HasSandboxTenant() {
		return nil, fmt.Errorf("sandbox lookup is unavailable")
	}
	inst, ok := p.sandboxLookup.GetBySandboxIDOrShortCodeInScope(identifier, scope)
	if ok && inst != nil {
		return inst, nil
	}
	dbInst, dbErr := p.sandboxLookup.LookupInstanceByIDOrShortCodeFromDBInScope(ctx, identifier, scope)
	if dbErr != nil {
		if errors.Is(dbErr, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, dbErr
	}
	return dbInst, nil
}

func (p *Proxy) lookupSandboxByNameInScope(ctx context.Context, name string, scope sandbox.TenantInstanceScope) (*sandbox.Instance, error) {
	if p.sandboxLookup == nil {
		return nil, nil
	}
	if !scope.HasSandboxTenant() {
		return nil, fmt.Errorf("sandbox lookup is unavailable")
	}
	inst, ok := p.sandboxLookup.GetBySandboxNameInScope(name, scope)
	if ok && inst != nil {
		return inst, nil
	}
	dbInst, dbErr := p.sandboxLookup.LookupInstanceByNameFromDBInScope(ctx, name, scope)
	if dbErr != nil {
		if errors.Is(dbErr, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, dbErr
	}
	return dbInst, nil
}

// Existing credentials must not grant new access to a protected machine.
// Require an affirmative write decision even in shadow mode. The ordinary
// entry policy still applies to every other machine.
func (p *Proxy) authorizedShell(ctx context.Context, user, instance, id, path string) bool {
	return p.checkShell(ctx, user, instance, id, path, false) == nil
}

func (p *Proxy) checkShell(ctx context.Context, user, instance, id, path string, protected bool) error {
	db := p.config.AuthorizationDB
	if protected && db == nil {
		// An SSH key authenticates the user, but only a live local policy
		// decision can authorize the production session on a standalone host.
		if entryaccess.Managed(ctx) || p.config.KeyStore == nil || p.config.KeyStore.db == nil {
			return sandbox.ErrProductionUnavailable
		}
		db = p.config.KeyStore.db
		ctx = entryaccess.ForRecheck(ctx)
	}
	d := p.config.KeyStore.EntryDecision(ctx, db, user, instance, path)
	if protected {
		verified, err := d.RequireVerified(ctx, instance)
		if errors.Is(err, entryaccess.ErrPolicyUnavailable) {
			return sandbox.ErrProductionUnavailable
		}
		if err != nil {
			return sandbox.ErrProductionForbidden
		}
		d = verified
	}
	if err := d.CheckPermission(path, "sandboxes.write"); err != nil {
		if errors.Is(err, entryaccess.ErrPolicyUnavailable) {
			return sandbox.ErrProductionUnavailable
		}
		return sandbox.ErrProductionForbidden
	}
	if err := p.config.SandboxManager.CheckMachineWrite(projects.WithLoginDecision(ctx, d), instance, id, ""); err != nil {
		if !protected && db == nil && errors.Is(err, sandbox.ErrProductionForbidden) {
			return p.checkShell(ctx, user, instance, id, path, true)
		}
		return err
	}
	verified, ok := d.AwaitVerified(ctx, instance)
	if (ok && verified.Perms.Has("sandboxes.write")) || p.config.SandboxManager.CanAccessMachine(ctx, instance, id) {
		return nil
	}
	return sandbox.ErrProductionForbidden
}

func (p *Proxy) logSSHAudit(event string, fields ...interface{}) *logger.Entry {
	return logger.WithFields(fields...).WithLogEvent(event)
}

func tokenLogPrefix(rawToken string) string {
	if len(rawToken) <= 12 {
		return rawToken
	}
	return rawToken[:12]
}

// handleSession handles an SSH session channel (shell request).
func (p *Proxy) handleSession(ctx context.Context, ext map[string]string, channel ssh.Channel, requests <-chan *ssh.Request) {
	defer channel.Close()
	sandboxID := ext["sandbox_id"]

	var shellStarted bool
	var shellSession *sandbox.ShellSession
	var termSize ptySize

	for req := range requests {
		switch req.Type {
		case "pty-req":
			// Remember the client's terminal size. The shell is opened
			// later, on the "shell" request, and is sized to it then.
			if size, ok := parsePtyReqSize(req.Payload); ok {
				termSize = size
				if shellSession != nil {
					resizeShell(shellSession, termSize)
				}
			}
			if req.WantReply {
				_ = req.Reply(true, nil)
			}

		case "window-change":
			if size, ok := parseWindowChangeSize(req.Payload); ok {
				termSize = size
				if shellSession != nil {
					resizeShell(shellSession, termSize)
				}
			}
			if req.WantReply {
				_ = req.Reply(true, nil)
			}

		case "shell":
			// Channel setup (including PTY allocation) can precede a
			// placement. Recheck before opening the actual guest shell.
			if shellStarted || p.checkChannel(ctx, ext) != nil {
				if req.WantReply {
					_ = req.Reply(false, nil)
				}
				continue
			}
			shellStarted = true

			// SSH sessions don't carry a known shell session ID — let
			// the backend create a fresh one. A future revision can
			// pipe a per-SSH-key session map so reconnects land back
			// in the same tmux session.
			sess, err := p.config.SandboxManager.ShellBySandboxID(ctx, sandboxID, sandbox.InteractiveShellCommand(), "")
			if err != nil {
				logger.WithFields("sandbox_id", sandboxID, "error", err.Error()).Warn("ssh proxy: failed to open shell")
				if req.WantReply {
					_ = req.Reply(false, nil)
				}
				return
			}
			shellSession = sess
			// The backend opens every shell at 80x24. Size it to the
			// client's terminal before the first bytes are piped, or
			// full-screen programs draw for 80x24 inside a larger window.
			resizeShell(shellSession, termSize)

			if req.WantReply {
				_ = req.Reply(true, nil)
			}

			// The shell runs beside this loop so window-change requests
			// keep reaching it. When the shell ends, pipeShell closes the
			// channel, which closes requests and ends the loop.
			go pipeShell(channel, sess.Conn, p.shellGoneCheck(ctx, sandboxID, sess.ShellSessionID), shellGonePollInterval)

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

// ptySize is a terminal size in character cells. The zero value means the
// client has not sent one.
type ptySize struct {
	rows, cols uint16
}

// parsePtyReqSize reads the terminal size from a "pty-req" payload
// (RFC 4254 section 6.2): string TERM, uint32 cols, uint32 rows, uint32
// width px, uint32 height px, string modes.
func parsePtyReqSize(payload []byte) (ptySize, bool) {
	var msg struct {
		Term     string
		Cols     uint32
		Rows     uint32
		WidthPx  uint32
		HeightPx uint32
		Modes    string
	}
	if err := ssh.Unmarshal(payload, &msg); err != nil {
		return ptySize{}, false
	}
	return toPtySize(msg.Rows, msg.Cols)
}

// parseWindowChangeSize reads the terminal size from a "window-change"
// payload (RFC 4254 section 6.7): uint32 cols, uint32 rows, uint32 width
// px, uint32 height px.
func parseWindowChangeSize(payload []byte) (ptySize, bool) {
	var msg struct {
		Cols     uint32
		Rows     uint32
		WidthPx  uint32
		HeightPx uint32
	}
	if err := ssh.Unmarshal(payload, &msg); err != nil {
		return ptySize{}, false
	}
	return toPtySize(msg.Rows, msg.Cols)
}

// toPtySize rejects a zero dimension (a client that does not know its
// size) and clamps the rest to what a PTY can hold.
func toPtySize(rows, cols uint32) (ptySize, bool) {
	if rows == 0 || cols == 0 {
		return ptySize{}, false
	}
	const maxCells = 0xffff
	if rows > maxCells {
		rows = maxCells
	}
	if cols > maxCells {
		cols = maxCells
	}
	return ptySize{rows: uint16(rows), cols: uint16(cols)}, true
}

// resizeShell applies size to the shell, if both are known.
func resizeShell(sess *sandbox.ShellSession, size ptySize) {
	if sess == nil || sess.Resize == nil || size.rows == 0 || size.cols == 0 {
		return
	}
	_ = sess.Resize(size.rows, size.cols)
}

// shellGonePollInterval is how often an SSH session checks that its tmux
// session still exists. See shellGoneCheck.
const shellGonePollInterval = 2 * time.Second

// pipeShell copies between the SSH channel and the sandbox shell until the
// shell's output ends, then reports an exit status and closes the channel so
// the client returns to its own prompt. A half-close is not enough: an
// OpenSSH client with a terminal never sends EOF on its side, so both copies
// would wait on each other forever.
//
// sessionGone, when set, is polled every poll interval. Guests from before
// the agent sent its exit frame promptly keep the stream open after the
// shell exits; once the shell's tmux session is gone, closing conn ends the
// output copy the same way a clean exit does.
func pipeShell(channel ssh.Channel, conn io.ReadWriteCloser, sessionGone func() bool, poll time.Duration) {
	outDone := make(chan struct{})
	go func() {
		_, _ = io.Copy(channel, conn)
		close(outDone)
	}()
	go func() {
		_, _ = io.Copy(conn, channel)
		_ = conn.Close()
	}()

	var tick <-chan time.Time
	if sessionGone != nil && poll > 0 {
		t := time.NewTicker(poll)
		defer t.Stop()
		tick = t.C
	}
	for {
		select {
		case <-outDone:
			_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
			_ = channel.Close()
			_ = conn.Close()
			return
		case <-tick:
			if sessionGone() {
				_ = conn.Close()
				tick = nil
			}
		}
	}
}

// shellGoneCheck returns a probe that reports whether the sandbox's tmux
// session for this SSH shell has ended, or nil when the backend has no
// persistent sessions to check. It reports gone only after it has seen the
// session listed at least once and a later listing succeeds without it, so a
// failed or racing listing never cuts off a live shell.
func (p *Proxy) shellGoneCheck(ctx context.Context, sandboxID, shellSessionID string) func() bool {
	if shellSessionID == "" || p.config.SandboxManager == nil {
		return nil
	}
	seen := false
	return func() bool {
		lctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		sessions, err := p.config.SandboxManager.ListShellSessions(lctx, sandboxID)
		if err != nil {
			return false
		}
		for _, s := range sessions {
			if s.ID == shellSessionID {
				seen = true
				return false
			}
		}
		return seen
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

// cleanupBansLoop drops expired ban + stale failure-history entries on
// a slow tick so the bans map doesn't grow unbounded under sustained
// probing.
func (p *Proxy) cleanupBansLoop(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.cleanupBans()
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

// Supervise the transport, including authenticated clients between channels.
// A peer with a full SSH output window must not delay revocation.
func (p *Proxy) reviewConnection(ctx context.Context, conn *ssh.ServerConn, ext map[string]string, active *sync.Map) {
	ticker := time.NewTicker(p.config.ProductionRecheckInterval)
	defer ticker.Stop()
	var review sandbox.ConnectionReview
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			refresh, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := p.checkChannel(refresh, ext)
			cancel()
			if review.Keep(err, sandbox.ErrProductionUnavailable) {
				continue
			}
			reason := "Production access required."
			if errors.Is(err, sandbox.ErrProductionUnavailable) {
				reason = "Could not verify production access."
			}
			deadline := time.AfterFunc(250*time.Millisecond, func() { _ = conn.Close() })
			active.Range(func(c, _ any) bool {
				_, _ = io.WriteString(c.(ssh.Channel).Stderr(), "\r\n"+reason+"\r\n")
				return true
			})
			deadline.Stop()
			_ = conn.Close()
			return
		}
	}
}
