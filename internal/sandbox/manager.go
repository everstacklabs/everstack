package sandbox

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/github"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/jmoiron/sqlx"
	"golang.org/x/sync/semaphore"
)

// SandboxManager is a process-level registry mapping sessions to sandbox instances.
// Analogous to runtime.SessionManager for agents.
type SandboxManager struct {
	backend            Backend
	globalConfig       GlobalSandboxConfig
	instances          map[string]*Instance // sessionID → Instance
	instancesBySandbox map[string]*Instance // sandboxID → Instance
	mu                 sync.RWMutex
	reaper             *Reaper
	db                 *sqlx.DB // optional; when set, instances are persisted to the DB
	retentionResolver  RetentionResolver
	maxPortsPerSandbox int // max exposed ports per sandbox; 0 = unlimited
	lazyGitClone       bool
	lazyGitClonePct    int
	repoLocksMu        sync.Mutex
	repoLocks          map[string]*sync.Mutex

	// Buffered event writer (replaces per-call goroutines).
	eventCh     chan eventEnvelope
	eventCancel context.CancelFunc
	eventDone   chan struct{}

	// GitHub App client for git operations (clone repos). Set via SetGitHubApp().
	githubApp *github.App

	// createSem limits concurrent sandbox creations to prevent system overload.
	createSem *semaphore.Weighted
}

// NewManager creates a new SandboxManager with the given backend and global config.
func NewManager(backend Backend, config GlobalSandboxConfig) *SandboxManager {
	maxCreates := config.MaxConcurrentCreates
	if maxCreates <= 0 {
		maxCreates = 5
	}
	m := &SandboxManager{
		backend:            backend,
		globalConfig:       config,
		instances:          make(map[string]*Instance),
		instancesBySandbox: make(map[string]*Instance),
		lazyGitClone:       envBool("EVS_SANDBOX_GIT_LAZY_CLONE", true),
		lazyGitClonePct:    envPercent("EVS_SANDBOX_GIT_LAZY_CLONE_PERCENT", 100),
		repoLocks:          make(map[string]*sync.Mutex),
		eventCh:            make(chan eventEnvelope, 256),
		createSem:          semaphore.NewWeighted(int64(maxCreates)),
	}

	m.restoreInstances()

	m.reaper = NewReaper(m, 60*time.Second)
	m.startEventWriter()

	logger.WithFields(
		"backend", backend.Name(),
		"max_sandboxes", config.MaxSandboxes,
		"lazy_git_clone", m.lazyGitClone,
		"lazy_git_clone_pct", m.lazyGitClonePct,
	).
		Info("sandbox_manager: started")

	return m
}

// SetDB sets the database connection for persisting sandbox instance records.
// Also syncs any previously restored in-memory instances to the DB and
// proactively recreates keep-warm sandboxes that may have been lost.
func (m *SandboxManager) SetDB(db *sqlx.DB) {
	m.db = db
	m.hydrateRestoredInstanceMetadataFromDB()

	// Persist any instances that were restored from Docker labels before DB was set.
	m.mu.RLock()
	instances := make([]*Instance, 0, len(m.instances))
	for _, inst := range m.instances {
		instances = append(instances, inst)
	}
	m.mu.RUnlock()

	for _, inst := range instances {
		m.persistInstance(inst)
	}

	// Close all "active" port mappings from previous process — no in-memory
	// TCP proxies exist for them after a restart. They'll be re-created when
	// the agent calls sandbox_expose_port again.
	m.closeStalePortMappings()

	// Warm-on-boot: proactively recreate keep-warm sandboxes in the background.
	go m.warmKeepAliveSandboxes()
}

// warmKeepAliveSandboxes queries the DB for sandboxes with active webhook/cron
// triggers and ensures they are running. For Docker containers that survived
// restart, it just sets the KeepWarm flag. For lost containers/VMs, it
// recreates them in the background bounded by the creation semaphore.
func (m *SandboxManager) warmKeepAliveSandboxes() {
	if m.db == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	type triggerRow struct {
		ID        string          `db:"id"`
		SessionID string          `db:"session_id"`
		TenantID  string          `db:"tenant_id"`
		Config    json.RawMessage `db:"config"`
	}

	const q = `
		SELECT DISTINCT si.id, si.session_id, si.tenant_id, si.config
		FROM sandbox_instances si
		WHERE si.lifecycle_state IN ('running', 'stopped')
		  AND (
			EXISTS (SELECT 1 FROM sandbox_webhooks w WHERE w.sandbox_id = si.id AND w.enabled AND w.auto_recreate)
			OR EXISTS (SELECT 1 FROM sandbox_crons c WHERE c.sandbox_id = si.id AND c.enabled AND c.auto_recreate)
		  )`

	var rows []triggerRow
	if err := m.db.SelectContext(ctx, &rows, q); err != nil {
		logger.WithFields("error", err.Error()).
			Warn("sandbox_manager: warm-on-boot query failed")
		return
	}

	if len(rows) == 0 {
		return
	}

	var needRecreate []triggerRow
	m.mu.Lock()
	for _, r := range rows {
		if inst, ok := m.instancesBySandbox[r.ID]; ok {
			// Container survived restart — just mark as keep-warm
			inst.KeepWarm = true
		} else {
			needRecreate = append(needRecreate, r)
		}
	}
	m.mu.Unlock()

	if len(needRecreate) == 0 {
		logger.WithFields("marked_warm", len(rows)).
			Info("sandbox_manager: warm-on-boot complete (all containers survived)")
		return
	}

	logger.WithFields("need_recreate", len(needRecreate), "survived", len(rows)-len(needRecreate)).
		Info("sandbox_manager: warm-on-boot recreating lost keep-warm sandboxes")

	for _, r := range needRecreate {
		r := r
		go func() {
			recreateCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()

			inst, err := m.GetOrRecreate(recreateCtx, r.SessionID, r.TenantID, r.Config)
			if err != nil {
				logger.WithFields("sandbox_id", r.ID, "session_id", r.SessionID, "error", err.Error()).
					Warn("sandbox_manager: warm-on-boot failed to recreate sandbox")
				return
			}
			logger.WithFields("sandbox_id", inst.ID, "session_id", r.SessionID).
				Info("sandbox_manager: warm-on-boot recreated sandbox")
		}()
	}
}

// hydrateRestoredInstanceMetadataFromDB fills missing in-memory metadata for
// backend-restored instances (for example Docker labels from older versions may
// not include sandbox name). This runs once when DB is wired.
func (m *SandboxManager) hydrateRestoredInstanceMetadataFromDB() {
	if m.db == nil {
		return
	}

	type row struct {
		Name             string     `db:"name"`
		LastUsedAt       *time.Time `db:"last_used_at"`
		IdleRetentionSec int        `db:"idle_retention_secs"`
		KeepWarm         bool       `db:"keep_warm"`
	}

	const q = `
		SELECT COALESCE(name, '') AS name, last_used_at, COALESCE(idle_retention_secs, 0) AS idle_retention_secs, COALESCE(keep_warm, false) AS keep_warm
		FROM sandbox_instances
		WHERE id = $1`

	m.mu.Lock()
	defer m.mu.Unlock()

	for _, inst := range m.instances {
		if inst == nil || inst.ID == "" {
			continue
		}

		var r row
		queryCtx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
		err := m.db.GetContext(queryCtx, &r, q, inst.ID)
		cancel()
		if err != nil {
			continue
		}

		if strings.TrimSpace(inst.Name) == "" && strings.TrimSpace(inst.Config.Name) != "" {
			inst.Name = strings.TrimSpace(inst.Config.Name)
		}
		if strings.TrimSpace(inst.Name) == "" && strings.TrimSpace(r.Name) != "" {
			inst.Name = strings.TrimSpace(r.Name)
		}
		if strings.TrimSpace(inst.Config.Name) == "" && strings.TrimSpace(inst.Name) != "" {
			inst.Config.Name = inst.Name
		}
		if inst.LastUsedAt.IsZero() && r.LastUsedAt != nil {
			inst.LastUsedAt = *r.LastUsedAt
		}
		if inst.IdleRetentionSecs == 0 && r.IdleRetentionSec > 0 {
			inst.IdleRetentionSecs = r.IdleRetentionSec
		}
		if r.KeepWarm {
			inst.KeepWarm = true
		}
	}
}

// SetRetentionResolver sets the resolver used to determine idle retention
// duration per tenant. When nil the global default is used.
func (m *SandboxManager) SetRetentionResolver(r RetentionResolver) {
	m.retentionResolver = r
}

// restoreInstances discovers existing sandbox instances from the backend
// and repopulates the instances map. Called once during startup before the
// reaper begins, so expired restored instances get cleaned up on the first sweep.
func (m *SandboxManager) restoreInstances() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	instances, err := m.backend.List(ctx)
	if err != nil {
		logger.WithFields("error", err.Error()).
			Warn("sandbox_manager: failed to restore instances from backend")
		return
	}

	for _, inst := range instances {
		sessionID := inst.Config.SessionID
		if sessionID == "" {
			continue
		}
		if strings.TrimSpace(inst.Name) == "" && strings.TrimSpace(inst.Config.Name) != "" {
			inst.Name = strings.TrimSpace(inst.Config.Name)
		}
		if strings.TrimSpace(inst.Config.Name) == "" && strings.TrimSpace(inst.Name) != "" {
			inst.Config.Name = inst.Name
		}
		m.instances[sessionID] = inst
		m.instancesBySandbox[inst.ID] = inst
	}

	if len(instances) > 0 {
		logger.WithFields("count", len(m.instances)).
			Info("sandbox_manager: restored sandbox instances from previous run")
	}
}

// GetOrCreate returns an existing sandbox for the session, or creates a new one.
func (m *SandboxManager) GetOrCreate(ctx context.Context, sessionID, tenantID string, config SandboxConfig) (*Instance, error) {
	m.mu.RLock()
	inst, ok := m.instances[sessionID]
	m.mu.RUnlock()

	if ok && inst.Status == StatusRunning {
		// If config now requires a git repo but the running sandbox lacks one,
		// tear down the old sandbox so we can recreate with the repo mounted.
		needsGitUpgrade := config.GitRepoURL != "" && config.GitInstallationID > 0 &&
			inst.Config.RepoHostPath == "" && !m.lazyGitCloneEnabledForSession(sessionID)
		// If network mode or allowed hosts changed, recreate so the new
		// network policy takes effect (e.g. deny → whitelist/allow).
		needsNetworkUpgrade := networkConfigChanged(inst, config)
		if !needsGitUpgrade && !needsNetworkUpgrade {
			m.touchLastUsed(sessionID)
			return inst, nil
		}
		if needsNetworkUpgrade {
			logger.WithFields("session_id", sessionID, "sandbox_id", inst.ID,
				"old_network_mode", string(inst.Config.NetworkMode), "new_network_mode", config.NetworkMode).
				Info("sandbox_manager: recreating sandbox for network mode change")
		}
		if needsGitUpgrade {
			logger.WithFields("session_id", sessionID, "sandbox_id", inst.ID, "requested_repo", config.GitRepoURL).
				Info("sandbox_manager: recreating sandbox to mount git repo")
		}
		// Fall through to acquire write lock and recreate
	}

	m.mu.Lock()
	// NOTE: Lock is released manually (not deferred) because we drop it before
	// the expensive backend.Create call. All early-return paths below must
	// explicitly call m.mu.Unlock().

	// Double-check after acquiring write lock
	if inst, ok := m.instances[sessionID]; ok && inst.Status == StatusRunning {
		needsGitUpgrade := config.GitRepoURL != "" && config.GitInstallationID > 0 &&
			inst.Config.RepoHostPath == "" && !m.lazyGitCloneEnabledForSession(sessionID)
		needsNetworkUpgrade := networkConfigChanged(inst, config)
		if !needsGitUpgrade && !needsNetworkUpgrade {
			inst.LastUsedAt = time.Now()
			m.mu.Unlock()
			return inst, nil
		}
	}

	// Clean up any existing entry for this session (stale or being upgraded)
	// so we don't leak map slots, and destroy the old container if it still exists.
	if old, ok := m.instances[sessionID]; ok {
		delete(m.instances, sessionID)
		delete(m.instancesBySandbox, old.ID)
		go func() {
			cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = m.backend.Destroy(cleanCtx, old.ID)
			m.markDestroyed(old.ID, nil)
		}()
	}

	// Check global sandbox limit
	if len(m.instances) >= m.globalConfig.MaxSandboxes {
		m.mu.Unlock()
		return nil, fmt.Errorf("sandbox limit reached (%d)", m.globalConfig.MaxSandboxes)
	}

	// Clamp config to global limits
	config = m.clampToGlobalLimits(config)

	// Resolve image
	image := config.Image
	if image == "" {
		image = m.globalConfig.DefaultImage
	}

	// Validate image against allowlist
	if len(m.globalConfig.AllowedImages) > 0 {
		allowed := false
		for _, img := range m.globalConfig.AllowedImages {
			if img == image {
				allowed = true
				break
			}
		}
		if !allowed {
			m.mu.Unlock()
			return nil, fmt.Errorf("image %q is not in the allowed images list", image)
		}
	}

	sandboxID := fmt.Sprintf("sbx_%s", sessionID)

	// Auto-generate a friendly name if none was provided.
	if config.Name == "" {
		existing := make(map[string]struct{}, len(m.instancesBySandbox))
		for _, inst := range m.instancesBySandbox {
			if inst.Name != "" {
				existing[inst.Name] = struct{}{}
			}
		}
		config.Name = GenerateUniqueName(existing)
	}

	instanceConfig := InstanceConfig{
		Image:             image,
		CPULimit:          config.CPULimit,
		MemoryMB:          config.MemoryMB,
		DiskMB:            config.DiskMB,
		TimeoutSeconds:    config.TimeoutSeconds,
		NetworkMode:       NetworkMode(config.NetworkMode),
		AllowedHosts:      config.AllowedHosts,
		EnvVars:           config.EnvVars,
		WorkDir:           "/workspace",
		TenantID:          tenantID,
		SessionID:         sessionID,
		Name:              config.Name,
		DNSServers:        m.globalConfig.DNSServers,
		GitRepoURL:        config.GitRepoURL,
		GitBranch:         config.GitBranch,
		GitInstallationID: config.GitInstallationID,
		SSHEnabled:        config.SSHEnabled,
	}

	// Git import: clone repo to host-side directory before container creation.
	if config.GitRepoURL != "" && config.GitInstallationID <= 0 {
		m.mu.Unlock()
		return nil, fmt.Errorf("git_installation_id is required when git_repo_url is set")
	}
	if config.GitRepoURL != "" && m.backend.Name() != "docker" {
		m.mu.Unlock()
		return nil, ErrUnsupportedBackend
	}
	if config.GitRepoURL == "" {
		logger.WithFields("session_id", sessionID, "sandbox_id", sandboxID).
			Debug("sandbox_manager: no git_repo_url configured, skipping git clone")
	}
	lazyGitForSession := m.lazyGitCloneEnabledForSession(sessionID)
	if config.GitRepoURL != "" && config.GitInstallationID > 0 {
		if lazyGitForSession {
			m.recordEvent(sandboxID, sessionID, tenantID, EventGitCloneDeferred, "Git clone deferred until repository access", map[string]interface{}{
				"repo":           config.GitRepoURL,
				"branch":         config.GitBranch,
				"clone_strategy": "lazy_on_demand",
			}, nil, "")
		} else {
			m.recordEvent(sandboxID, sessionID, tenantID, EventGitCloneStart, "Cloning git repository", map[string]interface{}{
				"repo":           config.GitRepoURL,
				"branch":         config.GitBranch,
				"clone_strategy": "eager_provision",
			}, nil, "")

			cloneStart := time.Now()
			repoHostPath, commitSHA, repoSizeBytes, cloneErr := m.cloneRepo(ctx, sandboxID, tenantID, config)
			cloneDurationMs := time.Since(cloneStart).Milliseconds()
			if cloneErr != nil {
				m.mu.Unlock()
				m.recordEvent(sandboxID, sessionID, tenantID, EventGitCloneFail, "Git clone failed", map[string]interface{}{
					"error":             cloneErr.Error(),
					"clone_duration_ms": cloneDurationMs,
					"clone_strategy":    "eager_provision",
				}, &cloneDurationMs, cloneErr.Error())
				return nil, fmt.Errorf("git clone failed: %w", cloneErr)
			}
			instanceConfig.RepoHostPath = repoHostPath
			instanceConfig.GitCommitSHA = commitSHA
			m.recordEvent(sandboxID, sessionID, tenantID, EventGitClone, "Git clone completed", map[string]interface{}{
				"commit_sha":         commitSHA,
				"repo":               config.GitRepoURL,
				"branch":             config.GitBranch,
				"repo_size_bytes":    repoSizeBytes,
				"clone_duration_ms":  cloneDurationMs,
				"clone_strategy":     "eager_provision",
				"triggered_by_phase": "sandbox_create",
			}, &cloneDurationMs, "")
		}
	}

	// Reserve a slot with a pending placeholder so we can release the write lock
	// before the expensive backend.Create call.
	placeholder := &Instance{
		ID:             sandboxID,
		Status:         StatusPending,
		LifecycleState: "pending",
		Config:         instanceConfig,
		CreatedAt:      time.Now(),
	}
	m.instances[sessionID] = placeholder
	m.instancesBySandbox[sandboxID] = placeholder
	m.mu.Unlock()

	// Acquire creation semaphore to limit concurrent backend.Create calls.
	if err := m.createSem.Acquire(ctx, 1); err != nil {
		m.mu.Lock()
		if cur, ok := m.instances[sessionID]; ok && cur == placeholder {
			delete(m.instances, sessionID)
			delete(m.instancesBySandbox, sandboxID)
		}
		m.mu.Unlock()
		return nil, fmt.Errorf("sandbox creation cancelled: %w", err)
	}

	m.recordEvent(sandboxID, sessionID, tenantID, EventCreated, "Creating sandbox", map[string]interface{}{"image": image}, nil, "")

	createStart := time.Now()
	inst, err := m.backend.Create(ctx, sandboxID, instanceConfig)
	m.createSem.Release(1)

	if err != nil {
		m.mu.Lock()
		if cur, ok := m.instances[sessionID]; ok && cur == placeholder {
			delete(m.instances, sessionID)
			delete(m.instancesBySandbox, sandboxID)
		}
		m.mu.Unlock()
		m.recordEvent(sandboxID, sessionID, tenantID, EventError, "Failed to create sandbox", map[string]interface{}{"error": err.Error()}, nil, err.Error())
		return nil, fmt.Errorf("failed to create sandbox: %w", err)
	}

	now := time.Now()
	createDuration := now.Sub(createStart).Milliseconds()
	inst.LastUsedAt = now
	inst.Name = config.Name
	inst.IdleRetentionSecs = m.resolveRetention(tenantID, config.IdleRetentionSeconds)
	inst.LifecycleState = "running"
	inst.GitRepoURL = instanceConfig.GitRepoURL
	inst.GitBranch = instanceConfig.GitBranch
	inst.GitCommitSHA = instanceConfig.GitCommitSHA
	inst.KeepWarm = config.KeepWarm

	// Re-acquire lock to replace the placeholder with the real instance.
	m.mu.Lock()
	m.instances[sessionID] = inst
	m.instancesBySandbox[inst.ID] = inst
	m.mu.Unlock()

	m.persistInstance(inst)

	m.recordEvent(sandboxID, sessionID, tenantID, EventReady, "Sandbox ready", map[string]interface{}{"image": image, "backend": inst.Backend}, &createDuration, "")

	logger.WithFields("session_id", sessionID, "sandbox_id", sandboxID, "image", image).
		Info("sandbox_manager: created sandbox")

	return inst, nil
}

// RepoCloneResult contains metadata about a completed git clone operation.
type RepoCloneResult struct {
	Cloned     bool
	DurationMs int64
	SizeBytes  int64
	Strategy   string
}

// EnsureRepoReady guarantees that a session sandbox with a configured git source
// has a cloned repo mounted at /repo. When lazy clone is enabled this performs
// clone + in-place container recreation on demand.
func (m *SandboxManager) EnsureRepoReady(ctx context.Context, sessionID string) (*Instance, *RepoCloneResult, error) {
	if sessionID == "" {
		return nil, nil, fmt.Errorf("session_id is required")
	}

	lock := m.repoLock(sessionID)
	lock.Lock()
	defer lock.Unlock()

	m.mu.RLock()
	inst, ok := m.instances[sessionID]
	m.mu.RUnlock()
	if !ok {
		return nil, nil, fmt.Errorf("no sandbox for session %s", sessionID)
	}
	if strings.TrimSpace(inst.Config.GitRepoURL) == "" || inst.Config.GitInstallationID <= 0 {
		return inst, nil, nil
	}
	if inst.Config.RepoHostPath != "" {
		return inst, nil, nil
	}
	if m.backend.Name() != "docker" {
		return nil, nil, ErrUnsupportedBackend
	}

	sandboxID := inst.ID
	tenantID := inst.Config.TenantID
	cloneConfig := SandboxConfig{
		GitRepoURL:        inst.Config.GitRepoURL,
		GitBranch:         inst.Config.GitBranch,
		GitInstallationID: inst.Config.GitInstallationID,
	}

	m.recordEvent(sandboxID, sessionID, tenantID, EventGitCloneStart, "Cloning git repository", map[string]interface{}{
		"repo":               cloneConfig.GitRepoURL,
		"branch":             cloneConfig.GitBranch,
		"clone_strategy":     "lazy_on_demand",
		"triggered_by_phase": "repo_access",
	}, nil, "")

	cloneStart := time.Now()
	repoHostPath, commitSHA, repoSizeBytes, cloneErr := m.cloneRepo(ctx, sandboxID, tenantID, cloneConfig)
	cloneDurationMs := time.Since(cloneStart).Milliseconds()
	if cloneErr != nil {
		m.recordEvent(sandboxID, sessionID, tenantID, EventGitCloneFail, "Git clone failed", map[string]interface{}{
			"error":              cloneErr.Error(),
			"clone_duration_ms":  cloneDurationMs,
			"clone_strategy":     "lazy_on_demand",
			"triggered_by_phase": "repo_access",
		}, &cloneDurationMs, cloneErr.Error())
		return nil, nil, fmt.Errorf("git clone failed: %w", cloneErr)
	}

	oldInst := *inst

	// Signal callers that the sandbox is being reprovisioned with the repo mount.
	m.mu.Lock()
	inst.LifecycleState = LifecycleRepoProvisioning
	m.mu.Unlock()

	if destroyErr := m.backend.Destroy(ctx, oldInst.ID); destroyErr != nil {
		m.mu.Lock()
		inst.LifecycleState = LifecycleFailed
		m.mu.Unlock()
		return nil, nil, fmt.Errorf("failed to recreate sandbox with repo mount: %w", destroyErr)
	}
	m.closeAllPortMappings(oldInst.ID)

	recreateConfig := oldInst.Config
	recreateConfig.RepoHostPath = repoHostPath
	recreateConfig.GitCommitSHA = commitSHA

	recreated, recreateErr := m.backend.Create(ctx, oldInst.ID, recreateConfig)
	if recreateErr != nil {
		m.mu.Lock()
		if cur, ok := m.instances[sessionID]; ok && cur.ID == oldInst.ID {
			cur.LifecycleState = LifecycleFailed
			delete(m.instances, sessionID)
			delete(m.instancesBySandbox, oldInst.ID)
		}
		m.mu.Unlock()
		return nil, nil, fmt.Errorf("failed to recreate sandbox after git clone: %w", recreateErr)
	}

	now := time.Now()
	recreated.CreatedAt = oldInst.CreatedAt
	recreated.ExpiresAt = oldInst.ExpiresAt
	recreated.LastUsedAt = now
	recreated.Name = oldInst.Name
	recreated.IdleRetentionSecs = oldInst.IdleRetentionSecs
	recreated.LifecycleState = LifecycleRunning
	recreated.GitRepoURL = recreateConfig.GitRepoURL
	recreated.GitBranch = recreateConfig.GitBranch
	recreated.GitCommitSHA = commitSHA

	m.mu.Lock()
	m.instances[sessionID] = recreated
	m.instancesBySandbox[recreated.ID] = recreated
	m.mu.Unlock()
	m.persistInstance(recreated)

	m.recordEvent(sandboxID, sessionID, tenantID, EventGitClone, "Git clone completed", map[string]interface{}{
		"commit_sha":         commitSHA,
		"repo":               cloneConfig.GitRepoURL,
		"branch":             cloneConfig.GitBranch,
		"repo_size_bytes":    repoSizeBytes,
		"clone_duration_ms":  cloneDurationMs,
		"clone_strategy":     "lazy_on_demand",
		"triggered_by_phase": "repo_access",
	}, &cloneDurationMs, "")

	return recreated, &RepoCloneResult{
		Cloned:     true,
		DurationMs: cloneDurationMs,
		SizeBytes:  repoSizeBytes,
		Strategy:   "lazy_on_demand",
	}, nil
}

func (m *SandboxManager) lazyGitCloneEnabledForSession(sessionID string) bool {
	if !m.lazyGitClone {
		return false
	}
	if m.lazyGitClonePct >= 100 {
		return true
	}
	if m.lazyGitClonePct <= 0 || sessionID == "" {
		return false
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(sessionID))
	bucket := int(h.Sum32() % 100)
	return bucket < m.lazyGitClonePct
}

// repoLock returns the per-session mutex for serialising repo provisioning.
// Locks are never individually deleted — they are bounded by session count and
// cleaned up in bulk via clearRepoLocks on manager shutdown. Deleting individual
// entries would race with concurrent goroutines that already hold a reference.
func (m *SandboxManager) repoLock(sessionID string) *sync.Mutex {
	m.repoLocksMu.Lock()
	defer m.repoLocksMu.Unlock()
	if lock, ok := m.repoLocks[sessionID]; ok {
		return lock
	}
	lock := &sync.Mutex{}
	m.repoLocks[sessionID] = lock
	return lock
}

func (m *SandboxManager) clearRepoLocks() {
	m.repoLocksMu.Lock()
	m.repoLocks = make(map[string]*sync.Mutex)
	m.repoLocksMu.Unlock()
}

// Exec runs a command in the sandbox associated with the given session.
func (m *SandboxManager) Exec(ctx context.Context, sessionID string, req ExecRequest) (*ExecResult, error) {
	m.mu.RLock()
	inst, ok := m.instances[sessionID]
	m.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("no sandbox for session %s", sessionID)
	}

	cmdStr := strings.Join(req.Command, " ")
	m.recordEvent(inst.ID, sessionID, inst.Config.TenantID, EventExecStart, "Executing command", map[string]interface{}{"command": cmdStr}, nil, "")

	defer m.touchLastUsed(sessionID)
	start := time.Now()
	result, err := m.backend.Exec(ctx, inst.ID, req)

	durationMs := time.Since(start).Milliseconds()
	if err != nil {
		m.recordEvent(inst.ID, sessionID, inst.Config.TenantID, EventExecDone, "Execution failed", map[string]interface{}{"command": cmdStr, "error": err.Error()}, &durationMs, err.Error())
		return nil, err
	}

	m.recordEvent(inst.ID, sessionID, inst.Config.TenantID, EventExecDone, "Execution completed", map[string]interface{}{
		"command":   cmdStr,
		"exit_code": result.ExitCode,
		"timed_out": result.TimedOut,
	}, &durationMs, "")

	return result, nil
}

// WriteFile writes content to a file in the session's sandbox.
func (m *SandboxManager) WriteFile(ctx context.Context, sessionID, path string, content []byte) error {
	m.mu.RLock()
	inst, ok := m.instances[sessionID]
	m.mu.RUnlock()

	if !ok {
		return fmt.Errorf("no sandbox for session %s", sessionID)
	}

	defer m.touchLastUsed(sessionID)
	err := m.backend.WriteFile(ctx, inst.ID, path, content)
	if err == nil {
		m.recordEvent(inst.ID, sessionID, inst.Config.TenantID, EventFileWrite, "File written", map[string]interface{}{"path": path, "size": len(content)}, nil, "")
	}
	return err
}

// ReadFile reads content from a file in the session's sandbox.
func (m *SandboxManager) ReadFile(ctx context.Context, sessionID, path string) ([]byte, error) {
	m.mu.RLock()
	inst, ok := m.instances[sessionID]
	m.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("no sandbox for session %s", sessionID)
	}

	defer m.touchLastUsed(sessionID)
	data, err := m.backend.ReadFile(ctx, inst.ID, path)
	if err == nil {
		m.recordEvent(inst.ID, sessionID, inst.Config.TenantID, EventFileRead, "File read", map[string]interface{}{"path": path}, nil, "")
	}
	return data, err
}

// ListFiles lists directory contents in the session's sandbox.
func (m *SandboxManager) ListFiles(ctx context.Context, sessionID, path string) ([]FileInfo, error) {
	m.mu.RLock()
	inst, ok := m.instances[sessionID]
	m.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("no sandbox for session %s", sessionID)
	}

	defer m.touchLastUsed(sessionID)
	return m.backend.ListFiles(ctx, inst.ID, path)
}

// SearchFiles recursively searches for files matching a query under the given root path.
// It uses `find` via Exec so it works on all backends without interface changes.
func (m *SandboxManager) SearchFiles(ctx context.Context, sessionID, rootPath, query string, limit int) ([]FileInfo, error) {
	m.mu.RLock()
	inst, ok := m.instances[sessionID]
	m.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("no sandbox for session %s", sessionID)
	}

	if limit <= 0 || limit > 100 {
		limit = 50
	}

	defer m.touchLastUsed(sessionID)

	result, err := m.backend.Exec(ctx, inst.ID, ExecRequest{
		Command: []string{
			"find", rootPath,
			"-not", "-path", "*/node_modules/*",
			"-not", "-path", "*/.git/*",
			"-not", "-path", "*/__pycache__/*",
			"-not", "-path", "*/vendor/*",
			"-not", "-path", "*/.next/*",
			"-not", "-path", "*/dist/*",
			"-iname", "*" + query + "*",
			"-printf", "%y %s %p\\n",
		},
		Timeout: 10 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("search files failed: %w", err)
	}

	var files []FileInfo
	for _, line := range strings.Split(strings.TrimSpace(result.Stdout), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, " ", 3)
		if len(parts) != 3 {
			continue
		}
		fileType := parts[0]
		filePath := parts[2]
		var size int64
		fmt.Sscanf(parts[1], "%d", &size)
		files = append(files, FileInfo{
			Name:  filepath.Base(filePath),
			Path:  filePath,
			Size:  size,
			IsDir: fileType == "d",
		})
		if len(files) >= limit {
			break
		}
	}

	return files, nil
}

// Destroy tears down the sandbox for the given session.
func (m *SandboxManager) Destroy(ctx context.Context, sessionID string) error {
	m.mu.Lock()
	inst, ok := m.instances[sessionID]
	if !ok {
		m.mu.Unlock()
		return nil // No sandbox to destroy
	}
	delete(m.instances, sessionID)
	delete(m.instancesBySandbox, inst.ID)
	m.mu.Unlock()

	m.recordEvent(inst.ID, sessionID, inst.Config.TenantID, EventDestroyStart, "Destroying sandbox", map[string]interface{}{"reason": "manual"}, nil, "")

	logger.WithFields("session_id", sessionID, "sandbox_id", inst.ID).
		Info("sandbox_manager: destroying sandbox")

	meteredAt := time.Now()
	shouldMeter := inst.Status == StatusRunning

	err := m.backend.Destroy(ctx, inst.ID)

	if shouldMeter {
		m.recordUsageForInstance(ctx, inst, EventDestroyed, "manual", meteredAt)
	}

	m.markDestroyed(inst.ID, err)
	m.closeAllPortMappings(inst.ID)
	m.disableCronsWebhooks(inst.ID)

	errStr := ""
	if err != nil {
		errStr = err.Error()
	}
	m.recordEvent(inst.ID, sessionID, inst.Config.TenantID, EventDestroyed, "Sandbox destroyed", map[string]interface{}{"reason": "manual"}, nil, errStr)

	return err
}

// DestroyAll tears down all active sandboxes. Called during graceful shutdown.
func (m *SandboxManager) DestroyAll(ctx context.Context) error {
	m.mu.Lock()
	instances := make([]*Instance, 0, len(m.instances))
	for _, inst := range m.instances {
		instances = append(instances, inst)
	}
	m.instances = make(map[string]*Instance)
	m.instancesBySandbox = make(map[string]*Instance)
	m.mu.Unlock()
	m.clearRepoLocks()

	// Stop event writer first so buffered events drain before shutdown.
	m.stopEventWriter()

	if m.reaper != nil {
		m.reaper.Stop()
	}

	var lastErr error
	for _, inst := range instances {
		if err := m.backend.Destroy(ctx, inst.ID); err != nil {
			logger.WithFields("sandbox_id", inst.ID, "error", err.Error()).
				Warn("sandbox_manager: failed to destroy sandbox during shutdown")
			lastErr = err
		}
	}

	logger.WithFields("destroyed", len(instances)).Info("sandbox_manager: shutdown complete")
	return lastErr
}

// touchLastUsed updates the in-memory LastUsedAt timestamp for a session.
// The actual DB flush happens periodically via flushLastUsedTimestamps.
func (m *SandboxManager) touchLastUsed(sessionID string) {
	m.mu.Lock()
	if inst, ok := m.instances[sessionID]; ok {
		inst.LastUsedAt = time.Now()
	}
	m.mu.Unlock()
}

// networkConfigChanged returns true when the requested sandbox config has a
// different network mode or allowed-hosts list than the running instance,
// meaning the sandbox must be recreated for the change to take effect.
func networkConfigChanged(inst *Instance, config SandboxConfig) bool {
	if string(inst.Config.NetworkMode) != config.NetworkMode {
		return true
	}
	// Compare allowed hosts (order-insensitive).
	oldHosts := inst.Config.AllowedHosts
	newHosts := config.AllowedHosts
	if len(oldHosts) != len(newHosts) {
		return true
	}
	oldSet := make(map[string]struct{}, len(oldHosts))
	for _, h := range oldHosts {
		oldSet[h] = struct{}{}
	}
	for _, h := range newHosts {
		if _, ok := oldSet[h]; !ok {
			return true
		}
	}
	return false
}

// resolveRetention determines the idle retention in seconds for a new sandbox.
// Priority: per-agent config override > plan-tier resolver > global default.
// A return value of 0 means no expiration (sandbox lives until manually destroyed).
// configOverride: -1 = no expiration, >0 = specific seconds, 0 = use plan tier / default.
func (m *SandboxManager) resolveRetention(tenantID string, configOverride int) int {
	if configOverride == -1 {
		// Explicit no-expiration requested by the user.
		return 0
	}
	if configOverride > 0 {
		return m.clampRetention(configOverride)
	}
	if m.retentionResolver != nil && tenantID != "" {
		d := m.retentionResolver.ResolveIdleRetention(tenantID)
		if d == 0 {
			// Explicit no-expiration for this plan tier.
			return 0
		}
		if d > 0 {
			return m.clampRetention(int(d.Seconds()))
		}
	}
	return m.clampRetention(m.globalConfig.DefaultIdleRetentionSecs)
}

// clampRetention caps retention at the configured maximum.
// A value of 0 is treated as no expiration and passed through unchanged.
func (m *SandboxManager) clampRetention(secs int) int {
	if secs == 0 {
		return 0
	}
	max := m.globalConfig.MaxIdleRetentionSecs
	if max > 0 && secs > max {
		return max
	}
	if secs < 0 {
		return m.globalConfig.DefaultIdleRetentionSecs
	}
	return secs
}

// flushLastUsedTimestamps batch-updates last_used_at in the database for all
// active instances. Called periodically by the reaper (every 60s) so individual
// operations never hit the DB for timestamp updates.
func (m *SandboxManager) flushLastUsedTimestamps() {
	if m.db == nil {
		return
	}

	m.mu.RLock()
	type entry struct {
		id         string
		lastUsedAt time.Time
	}
	entries := make([]entry, 0, len(m.instances))
	for _, inst := range m.instances {
		if !inst.LastUsedAt.IsZero() {
			entries = append(entries, entry{id: inst.ID, lastUsedAt: inst.LastUsedAt})
		}
	}
	m.mu.RUnlock()

	if len(entries) == 0 {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	const q = `UPDATE sandbox_instances SET last_used_at = $1 WHERE id = $2 AND status = 'running'`
	for _, e := range entries {
		if _, err := m.db.ExecContext(ctx, q, e.lastUsedAt, e.id); err != nil {
			logger.WithFields("sandbox_id", e.id, "error", err.Error()).
				Debug("sandbox_manager: failed to flush last_used_at")
		}
	}
}

// ClampToGlobalLimits enforces global resource caps on a per-agent sandbox config.
func (m *SandboxManager) ClampToGlobalLimits(config SandboxConfig) SandboxConfig {
	return m.clampToGlobalLimits(config)
}

func (m *SandboxManager) clampToGlobalLimits(config SandboxConfig) SandboxConfig {
	if m.globalConfig.MaxCPU > 0 && config.CPULimit > m.globalConfig.MaxCPU {
		config.CPULimit = m.globalConfig.MaxCPU
	}
	if m.globalConfig.MaxMemoryMB > 0 && config.MemoryMB > m.globalConfig.MaxMemoryMB {
		config.MemoryMB = m.globalConfig.MaxMemoryMB
	}
	if m.globalConfig.MaxDiskMB > 0 && config.DiskMB > m.globalConfig.MaxDiskMB {
		config.DiskMB = m.globalConfig.MaxDiskMB
	}
	if m.globalConfig.MaxTimeoutSecs > 0 && config.TimeoutSeconds > m.globalConfig.MaxTimeoutSecs {
		config.TimeoutSeconds = m.globalConfig.MaxTimeoutSecs
	}
	return config
}

// GlobalConfig returns the global sandbox configuration.
func (m *SandboxManager) GlobalConfig() GlobalSandboxConfig {
	return m.globalConfig
}

// Healthy checks whether the underlying backend is operational.
func (m *SandboxManager) Healthy(ctx context.Context) error {
	return m.backend.Healthy(ctx)
}

// BackendName returns the name of the underlying backend.
func (m *SandboxManager) BackendName() string {
	return m.backend.Name()
}

// ListInstances returns a snapshot of all active sandbox instances.
func (m *SandboxManager) ListInstances() []*Instance {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]*Instance, 0, len(m.instances))
	for _, inst := range m.instances {
		out = append(out, inst)
	}
	return out
}

// GetInstance returns the sandbox instance for a session, if any.
func (m *SandboxManager) GetInstance(sessionID string) (*Instance, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	inst, ok := m.instances[sessionID]
	return inst, ok
}

// Logs returns a log stream for the sandbox in the given session.
func (m *SandboxManager) Logs(ctx context.Context, sessionID string, opts LogsOptions) (io.ReadCloser, error) {
	m.mu.RLock()
	inst, ok := m.instances[sessionID]
	m.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("no sandbox for session %s", sessionID)
	}

	defer m.touchLastUsed(sessionID)
	return m.backend.Logs(ctx, inst.ID, opts)
}

// Stats returns a resource usage snapshot for the sandbox in the given session.
func (m *SandboxManager) Stats(ctx context.Context, sessionID string) (*ContainerStats, error) {
	m.mu.RLock()
	inst, ok := m.instances[sessionID]
	m.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("no sandbox for session %s", sessionID)
	}

	defer m.touchLastUsed(sessionID)
	return m.backend.Stats(ctx, inst.ID)
}

// Shell opens an interactive shell for the sandbox in the given session.
func (m *SandboxManager) Shell(ctx context.Context, sessionID string, cmd []string) (*ShellSession, error) {
	m.mu.RLock()
	inst, ok := m.instances[sessionID]
	m.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("no sandbox for session %s", sessionID)
	}

	m.recordEvent(inst.ID, sessionID, inst.Config.TenantID, EventShellOpen, "Shell session opened", nil, nil, "")

	defer m.touchLastUsed(sessionID)
	return m.backend.Shell(ctx, inst.ID, cmd)
}

// ShellBySandboxID opens an interactive shell using the sandbox ID (not session ID).
func (m *SandboxManager) ShellBySandboxID(ctx context.Context, sandboxID string, cmd []string) (*ShellSession, error) {
	inst, ok := m.GetBySandboxID(sandboxID)
	if !ok {
		return nil, fmt.Errorf("no sandbox with id %s", sandboxID)
	}

	m.recordEvent(inst.ID, inst.Config.SessionID, inst.Config.TenantID, EventShellOpen, "Shell session opened (SSH)", nil, nil, "")

	return m.backend.Shell(ctx, sandboxID, cmd)
}

// persistInstance upserts the sandbox instance record into the database.
// Errors are logged but not returned — DB persistence is best-effort so
// that the in-memory + Docker-label path always works as a fallback.
func (m *SandboxManager) persistInstance(inst *Instance) {
	if m.db == nil {
		return
	}

	configJSON, err := json.Marshal(inst.Config)
	if err != nil {
		configJSON = []byte("{}")
	}

	var expiresAt *time.Time
	if !inst.ExpiresAt.IsZero() {
		expiresAt = &inst.ExpiresAt
	}

	var lastUsedAt *time.Time
	if !inst.LastUsedAt.IsZero() {
		lastUsedAt = &inst.LastUsedAt
	}

	const q = `
		INSERT INTO sandbox_instances
			(id, session_id, tenant_id, backend, container_id, image, status, config, created_at, expires_at, last_used_at, idle_retention_secs, name,
			 git_repo_url, git_branch, git_commit_sha, git_installation_id, keep_warm)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13,
		        $14, $15, $16, $17, $18)
		ON CONFLICT (id) DO UPDATE SET
			status              = EXCLUDED.status,
			container_id        = EXCLUDED.container_id,
			expires_at          = EXCLUDED.expires_at,
			last_used_at        = EXCLUDED.last_used_at,
			idle_retention_secs = EXCLUDED.idle_retention_secs,
			name                = CASE
				WHEN EXCLUDED.name <> '' THEN EXCLUDED.name
				ELSE sandbox_instances.name
			END,
			git_repo_url        = EXCLUDED.git_repo_url,
			git_branch          = EXCLUDED.git_branch,
			git_commit_sha      = EXCLUDED.git_commit_sha,
			git_installation_id = EXCLUDED.git_installation_id,
			keep_warm           = EXCLUDED.keep_warm`

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := m.db.ExecContext(ctx, q,
		inst.ID,
		inst.Config.SessionID,
		inst.Config.TenantID,
		inst.Backend,
		inst.ContainerID,
		inst.Config.Image,
		string(inst.Status),
		configJSON,
		inst.CreatedAt,
		expiresAt,
		lastUsedAt,
		inst.IdleRetentionSecs,
		preferredSandboxName(inst),
		nullableString(strings.TrimSpace(inst.Config.GitRepoURL)),
		nullableString(strings.TrimSpace(inst.Config.GitBranch)),
		nullableString(strings.TrimSpace(inst.Config.GitCommitSHA)),
		nullableInt64(inst.Config.GitInstallationID),
		inst.KeepWarm,
	); err != nil {
		logger.WithFields("sandbox_id", inst.ID, "error", err.Error()).
			Warn("sandbox_manager: failed to persist instance to DB")
	}
}

func preferredSandboxName(inst *Instance) string {
	if inst == nil {
		return ""
	}
	if name := strings.TrimSpace(inst.Name); name != "" {
		return name
	}
	return strings.TrimSpace(inst.Config.Name)
}

// markDestroyed updates the DB record for a destroyed sandbox.
func (m *SandboxManager) markDestroyed(sandboxID string, destroyErr error) {
	m.markDestroyedWithReason(sandboxID, destroyErr, "manual")
}

// markDestroyedWithReason updates the DB record for a destroyed sandbox with a specific reason.
// Valid reasons: "manual", "expired", "error", "system".
func (m *SandboxManager) markDestroyedWithReason(sandboxID string, destroyErr error, reason string) {
	if m.db == nil {
		return
	}

	status := "stopped"
	var errStr *string
	if destroyErr != nil {
		status = "failed"
		s := destroyErr.Error()
		errStr = &s
	}

	const q = `
		UPDATE sandbox_instances
		SET status = $1, destroyed_at = NOW(), error = $2, destroy_reason = $3
		WHERE id = $4`

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := m.db.ExecContext(ctx, q, status, errStr, reason, sandboxID); err != nil {
		logger.WithFields("sandbox_id", sandboxID, "error", err.Error()).
			Warn("sandbox_manager: failed to mark instance destroyed in DB")
	}
}

// DestroyWithReason tears down the sandbox and records the destroy reason.
func (m *SandboxManager) DestroyWithReason(ctx context.Context, sessionID, reason string) error {
	m.mu.Lock()
	inst, ok := m.instances[sessionID]
	if !ok {
		m.mu.Unlock()
		return nil
	}
	delete(m.instances, sessionID)
	delete(m.instancesBySandbox, inst.ID)
	m.mu.Unlock()

	m.recordEvent(inst.ID, sessionID, inst.Config.TenantID, EventDestroyStart, "Destroying sandbox", map[string]interface{}{"reason": reason}, nil, "")

	logger.WithFields("session_id", sessionID, "sandbox_id", inst.ID, "reason", reason).
		Info("sandbox_manager: destroying sandbox")

	meteredAt := time.Now()
	shouldMeter := inst.Status == StatusRunning

	err := m.backend.Destroy(ctx, inst.ID)

	if shouldMeter {
		m.recordUsageForInstance(ctx, inst, EventDestroyed, reason, meteredAt)
	}

	m.markDestroyedWithReason(inst.ID, err, reason)
	m.closeAllPortMappings(inst.ID)
	m.disableCronsWebhooks(inst.ID)

	errStr := ""
	if err != nil {
		errStr = err.Error()
	}
	m.recordEvent(inst.ID, sessionID, inst.Config.TenantID, EventDestroyed, "Sandbox destroyed", map[string]interface{}{"reason": reason}, nil, errStr)

	return err
}

// GetInstanceConfig retrieves the stored config for a sandbox instance by sandbox ID.
// Used for recreating expired sandboxes with the same configuration.
func (m *SandboxManager) GetInstanceConfig(ctx context.Context, sandboxID string) (*InstanceConfig, string, error) {
	if m.db == nil {
		return nil, "", fmt.Errorf("database not available")
	}

	var row struct {
		Config []byte `db:"config"`
		Image  string `db:"image"`
	}
	const q = `SELECT config, image FROM sandbox_instances WHERE id = $1`
	if err := m.db.GetContext(ctx, &row, q, sandboxID); err != nil {
		return nil, "", fmt.Errorf("sandbox instance not found: %w", err)
	}

	var cfg InstanceConfig
	if err := json.Unmarshal(row.Config, &cfg); err != nil {
		return nil, "", fmt.Errorf("failed to parse instance config: %w", err)
	}

	// Ensure image is populated (may be stored separately)
	if cfg.Image == "" {
		cfg.Image = row.Image
	}

	return &cfg, cfg.SessionID, nil
}

// AggregateStats collects resource usage stats from all running instances and
// returns the sum. Instances that fail to report stats are silently skipped.
func (m *SandboxManager) AggregateStats(ctx context.Context) *ContainerStats {
	m.mu.RLock()
	var running []*Instance
	for _, inst := range m.instances {
		if inst.Status == StatusRunning {
			running = append(running, inst)
		}
	}
	m.mu.RUnlock()

	agg := &ContainerStats{}
	for _, inst := range running {
		stats, err := m.backend.Stats(ctx, inst.ID)
		if err != nil {
			continue
		}
		agg.CPUPercent += stats.CPUPercent
		agg.MemoryUsage += stats.MemoryUsage
		agg.MemoryLimit += stats.MemoryLimit
		agg.NetworkRxBytes += stats.NetworkRxBytes
		agg.NetworkTxBytes += stats.NetworkTxBytes
		agg.BlockRead += stats.BlockRead
		agg.BlockWrite += stats.BlockWrite
		agg.PIDs += stats.PIDs
	}
	if agg.MemoryLimit > 0 {
		agg.MemoryPercent = float64(agg.MemoryUsage) / float64(agg.MemoryLimit) * 100
	}
	return agg
}

// GetExpiredInstances returns instances whose idle time has exceeded their
// retention period. For instances with IdleRetentionSecs set, expiry is
// calculated as LastUsedAt + IdleRetentionSecs. Instances with
// IdleRetentionSecs == 0 never expire (pro/enterprise plans). Legacy
// instances without idle retention fall back to the fixed ExpiresAt timestamp.
//
// Keep-warm sandboxes (KeepWarm=true) use DefaultKeepWarmIdleSecs as their
// idle timeout and are skipped entirely when they still have active triggers.
func (m *SandboxManager) GetExpiredInstances() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	now := time.Now()
	var expired []string
	for sessionID, inst := range m.instances {
		// Lifecycle-aware expiry: only running sandboxes should be considered for
		// idle-stop pass. Stopped/reviving/terminating instances are handled by
		// dedicated lifecycle sweeps.
		if inst.LifecycleState != "" && inst.LifecycleState != LifecycleRunning {
			continue
		}
		if inst.Status != StatusRunning {
			continue
		}

		// Keep-warm sandboxes get a longer idle window and are skipped when
		// active triggers still exist.
		if inst.KeepWarm {
			keepWarmSecs := m.globalConfig.DefaultKeepWarmIdleSecs
			if keepWarmSecs <= 0 {
				keepWarmSecs = 300
			}
			if !inst.LastUsedAt.IsZero() {
				deadline := inst.LastUsedAt.Add(time.Duration(keepWarmSecs) * time.Second)
				if now.Before(deadline) {
					continue // still within keep-warm window
				}
			}
			// Past keep-warm window — check if triggers are still active
			if m.hasActiveTriggers(inst.ID) {
				continue // triggers exist, keep alive
			}
			expired = append(expired, sessionID)
			continue
		}

		if inst.IdleRetentionSecs == 0 {
			// No expiration — sandbox lives until manually destroyed.
			continue
		}
		if inst.IdleRetentionSecs > 0 && !inst.LastUsedAt.IsZero() {
			deadline := inst.LastUsedAt.Add(time.Duration(inst.IdleRetentionSecs) * time.Second)
			if now.After(deadline) {
				expired = append(expired, sessionID)
			}
		} else if !inst.ExpiresAt.IsZero() && now.After(inst.ExpiresAt) {
			// Legacy fallback for instances created before idle retention
			expired = append(expired, sessionID)
		}
	}
	return expired
}

// hasActiveTriggers returns true when the sandbox has at least one enabled
// webhook or cron with auto_recreate. Uses a single batched DB query.
// Called under m.mu.RLock, so must not acquire the write lock.
func (m *SandboxManager) hasActiveTriggers(sandboxID string) bool {
	if m.db == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var count int
	const q = `
		SELECT COUNT(*) FROM (
			SELECT 1 FROM sandbox_webhooks
			WHERE sandbox_id = $1 AND enabled = true AND auto_recreate = true
			UNION ALL
			SELECT 1 FROM sandbox_crons
			WHERE sandbox_id = $1 AND enabled = true AND auto_recreate = true
		) t`
	if err := m.db.GetContext(ctx, &count, q, sandboxID); err != nil {
		return false
	}
	return count > 0
}

// ============================================================================
// Port Exposure
// ============================================================================

// ExposePort exposes a container port to external traffic via subdomain routing.
// Only works when the sandbox's network mode is "allow" or "whitelist".
func (m *SandboxManager) ExposePort(ctx context.Context, sessionID string, port int, protocol string) (*PortMapping, error) {
	m.mu.RLock()
	inst, ok := m.instances[sessionID]
	m.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("no sandbox for session %s", sessionID)
	}

	if inst.Config.NetworkMode == NetworkDeny {
		return nil, fmt.Errorf("port exposure requires network_mode 'allow' or 'whitelist', got 'deny'")
	}

	if m.maxPortsPerSandbox > 0 {
		active := m.countActivePorts(inst.ID)
		if active >= m.maxPortsPerSandbox {
			return nil, fmt.Errorf("maximum of %d exposed ports per sandbox reached", m.maxPortsPerSandbox)
		}
	}

	exposer, ok := m.backend.(PortExposer)
	if !ok {
		return nil, fmt.Errorf("backend %s does not support port exposure", m.backend.Name())
	}

	if protocol == "" {
		protocol = "tcp"
	}

	hostPort, err := exposer.ExposePort(ctx, inst.ID, port, protocol)
	if err != nil {
		return nil, fmt.Errorf("failed to expose port: %w", err)
	}

	// Generate DNS-safe subdomain: sbx-{sessionID}-{port}
	subdomain := fmt.Sprintf("sbx-%s-%d", strings.ReplaceAll(sessionID, "_", "-"), port)

	backendTarget := fmt.Sprintf("localhost:%d", hostPort)
	if targeter, ok := m.backend.(BackendTargeter); ok {
		if target, err := targeter.BackendTarget(ctx, inst.ID, port); err == nil {
			backendTarget = target
		} else {
			logger.WithFields("sandbox_id", inst.ID, "port", port, "error", err.Error()).
				Warn("sandbox_manager: BackendTargeter failed, falling back to localhost")
		}
	}

	mapping := &PortMapping{
		SandboxID:     inst.ID,
		SessionID:     sessionID,
		TenantID:      inst.Config.TenantID,
		Port:          port,
		Protocol:      protocol,
		Subdomain:     subdomain,
		HostPort:      hostPort,
		BackendTarget: backendTarget,
		Status:        "active",
	}

	// Persist to DB
	m.persistPortMapping(mapping)

	m.recordEvent(inst.ID, sessionID, inst.Config.TenantID, EventPortExpose, fmt.Sprintf("Port %d exposed", port), map[string]interface{}{
		"port":      port,
		"protocol":  protocol,
		"subdomain": subdomain,
		"host_port": hostPort,
	}, nil, "")

	defer m.touchLastUsed(sessionID)
	return mapping, nil
}

// UnexposePort closes an exposed port mapping.
func (m *SandboxManager) UnexposePort(ctx context.Context, sessionID string, port int) error {
	m.mu.RLock()
	inst, ok := m.instances[sessionID]
	m.mu.RUnlock()

	if !ok {
		return fmt.Errorf("no sandbox for session %s", sessionID)
	}

	exposer, ok := m.backend.(PortExposer)
	if !ok {
		return fmt.Errorf("backend %s does not support port exposure", m.backend.Name())
	}

	if err := exposer.UnexposePort(ctx, inst.ID, port); err != nil {
		return fmt.Errorf("failed to unexpose port: %w", err)
	}

	m.closePortMapping(inst.ID, port)

	m.recordEvent(inst.ID, sessionID, inst.Config.TenantID, EventPortUnexpose, fmt.Sprintf("Port %d unexposed", port), map[string]interface{}{"port": port}, nil, "")

	defer m.touchLastUsed(sessionID)
	return nil
}

// ListExposedPorts returns active port mappings for a session's sandbox.
func (m *SandboxManager) ListExposedPorts(ctx context.Context, sessionID string) ([]PortMapping, error) {
	m.mu.RLock()
	inst, ok := m.instances[sessionID]
	m.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("no sandbox for session %s", sessionID)
	}

	if m.db == nil {
		return nil, nil
	}

	var mappings []PortMapping
	const q = `SELECT * FROM sandbox_ports WHERE sandbox_id = $1 AND status = 'active' ORDER BY port`
	if err := m.db.SelectContext(ctx, &mappings, q, inst.ID); err != nil {
		return nil, fmt.Errorf("failed to list port mappings: %w", err)
	}

	return mappings, nil
}

// persistPortMapping upserts a port mapping to the database.
func (m *SandboxManager) persistPortMapping(mapping *PortMapping) {
	if m.db == nil {
		return
	}

	const q = `
		INSERT INTO sandbox_ports
			(sandbox_id, session_id, tenant_id, port, protocol, subdomain, host_port, backend_target, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (sandbox_id, port) DO UPDATE SET
			status = 'active', host_port = EXCLUDED.host_port, backend_target = EXCLUDED.backend_target, closed_at = NULL`

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := m.db.ExecContext(ctx, q,
		mapping.SandboxID, mapping.SessionID, mapping.TenantID,
		mapping.Port, mapping.Protocol, mapping.Subdomain,
		mapping.HostPort, mapping.BackendTarget, mapping.Status,
	); err != nil {
		logger.WithFields("sandbox_id", mapping.SandboxID, "port", mapping.Port, "error", err.Error()).
			Debug("sandbox_manager: failed to persist port mapping")
	}
}

// closePortMapping marks a port mapping as closed in the database.
func (m *SandboxManager) closePortMapping(sandboxID string, port int) {
	if m.db == nil {
		return
	}

	const q = `UPDATE sandbox_ports SET status = 'closed', closed_at = NOW() WHERE sandbox_id = $1 AND port = $2`

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := m.db.ExecContext(ctx, q, sandboxID, port); err != nil {
		logger.WithFields("sandbox_id", sandboxID, "port", port, "error", err.Error()).
			Debug("sandbox_manager: failed to close port mapping")
	}
}

// closeAllPortMappings marks all active port mappings for a sandbox as closed.
// Called during sandbox destruction.
func (m *SandboxManager) closeAllPortMappings(sandboxID string) {
	if m.db == nil {
		return
	}

	const q = `UPDATE sandbox_ports SET status = 'closed', closed_at = NOW() WHERE sandbox_id = $1 AND status = 'active'`

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := m.db.ExecContext(ctx, q, sandboxID); err != nil {
		logger.WithFields("sandbox_id", sandboxID, "error", err.Error()).
			Debug("sandbox_manager: failed to close all port mappings")
	}
}

// closeStalePortMappings marks all "active" port mappings as closed on startup.
// After a server restart no in-memory TCP proxies exist, so any mapping still
// marked active in the DB is stale and would cause proxy errors.
func (m *SandboxManager) closeStalePortMappings() {
	if m.db == nil {
		return
	}

	const q = `UPDATE sandbox_ports SET status = 'closed', closed_at = NOW() WHERE status = 'active'`

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	result, err := m.db.ExecContext(ctx, q)
	if err != nil {
		logger.WithFields("error", err.Error()).
			Debug("sandbox_manager: failed to close stale port mappings")
		return
	}
	if n, _ := result.RowsAffected(); n > 0 {
		logger.WithFields("count", n).
			Info("sandbox_manager: closed stale port mappings from previous process")
	}
}

// disableCronsWebhooks disables crons and webhooks for a destroyed sandbox,
// except those with auto_recreate enabled (they remain active to recreate the sandbox).
func (m *SandboxManager) disableCronsWebhooks(sandboxID string) {
	if m.db == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	const cronQ = `UPDATE sandbox_crons SET enabled = false, updated_at = NOW() WHERE sandbox_id = $1 AND enabled = true AND auto_recreate = false`
	if _, err := m.db.ExecContext(ctx, cronQ, sandboxID); err != nil {
		logger.WithFields("sandbox_id", sandboxID, "error", err.Error()).
			Debug("sandbox_manager: failed to disable crons on destroy")
	}

	const webhookQ = `UPDATE sandbox_webhooks SET enabled = false, updated_at = NOW() WHERE sandbox_id = $1 AND enabled = true AND auto_recreate = false`
	if _, err := m.db.ExecContext(ctx, webhookQ, sandboxID); err != nil {
		logger.WithFields("sandbox_id", sandboxID, "error", err.Error()).
			Debug("sandbox_manager: failed to disable webhooks on destroy")
	}
}

// countActivePorts returns the number of active port mappings for a sandbox.
func (m *SandboxManager) countActivePorts(sandboxID string) int {
	if m.db == nil {
		return 0
	}

	var count int
	const q = `SELECT COUNT(*) FROM sandbox_ports WHERE sandbox_id = $1 AND status = 'active'`

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := m.db.GetContext(ctx, &count, q, sandboxID); err != nil {
		return 0
	}
	return count
}

// DetectListeningPorts returns ports currently listening inside the sandbox.
// Only works with backends that implement the PortDetector interface.
func (m *SandboxManager) DetectListeningPorts(ctx context.Context, sessionID string) ([]ListeningPort, error) {
	m.mu.RLock()
	inst, ok := m.instances[sessionID]
	m.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("no sandbox for session %s", sessionID)
	}

	detector, ok := m.backend.(PortDetector)
	if !ok {
		return nil, fmt.Errorf("backend %s does not support port detection", m.backend.Name())
	}

	return detector.DetectListeningPorts(ctx, inst.ID)
}

// LookupPortMapping looks up an active port mapping by subdomain.
// Used by the reverse proxy to route incoming requests.
func (m *SandboxManager) LookupPortMapping(ctx context.Context, subdomain string) (*PortMapping, error) {
	if m.db == nil {
		return nil, fmt.Errorf("database not available")
	}

	var mapping PortMapping
	const q = `SELECT * FROM sandbox_ports WHERE subdomain = $1 AND status = 'active'`
	if err := m.db.GetContext(ctx, &mapping, q, subdomain); err != nil {
		return nil, fmt.Errorf("port mapping not found for subdomain %s: %w", subdomain, err)
	}
	return &mapping, nil
}

// ============================================================================
// Auto-Recreate (for crons/webhooks)
// ============================================================================

// GetOrRecreate returns a running sandbox or recreates it from saved config.
// Used by cron scheduler and webhook router for auto_recreate mode.
// Sandboxes created through this path are automatically marked as keep-warm
// since they are bound to active triggers.
func (m *SandboxManager) GetOrRecreate(ctx context.Context, sessionID, tenantID string, savedConfig json.RawMessage) (*Instance, error) {
	m.mu.RLock()
	inst, ok := m.instances[sessionID]
	m.mu.RUnlock()

	if ok && inst.Status == StatusRunning {
		// Ensure keep-warm flag is set on already-running sandboxes that are
		// being accessed through trigger auto-recreate path.
		if !inst.KeepWarm {
			m.mu.Lock()
			inst.KeepWarm = true
			m.mu.Unlock()
		}
		m.touchLastUsed(sessionID)
		return inst, nil
	}

	// Parse saved config and recreate
	var cfg InstanceConfig
	if err := json.Unmarshal(savedConfig, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse saved sandbox config: %w", err)
	}

	sandboxCfg := SandboxConfig{
		Enabled:           true,
		Image:             cfg.Image,
		CPULimit:          cfg.CPULimit,
		MemoryMB:          cfg.MemoryMB,
		DiskMB:            cfg.DiskMB,
		TimeoutSeconds:    cfg.TimeoutSeconds,
		NetworkMode:       string(cfg.NetworkMode),
		AllowedHosts:      cfg.AllowedHosts,
		EnvVars:           cfg.EnvVars,
		GitRepoURL:        cfg.GitRepoURL,
		GitBranch:         cfg.GitBranch,
		GitInstallationID: cfg.GitInstallationID,
		KeepWarm:          true, // auto-recreate sandboxes are always keep-warm
	}

	return m.GetOrCreate(ctx, sessionID, tenantID, sandboxCfg)
}

// DB returns the database connection, allowing subsystems (scheduler, webhook)
// to query trigger-related tables.
func (m *SandboxManager) DB() *sqlx.DB {
	return m.db
}

// SetMaxPortsPerSandbox sets the maximum number of exposed ports per sandbox.
func (m *SandboxManager) SetMaxPortsPerSandbox(max int) {
	m.maxPortsPerSandbox = max
}

func nullableString(v string) interface{} {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	return v
}

func nullableInt64(v int64) interface{} {
	if v <= 0 {
		return nil
	}
	return v
}
