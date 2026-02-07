package sandbox

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// SandboxManager is a process-level registry mapping sessions to sandbox instances.
// Analogous to runtime.SessionManager for agents.
type SandboxManager struct {
	backend            Backend
	globalConfig       GlobalSandboxConfig
	instances          map[string]*Instance // sessionID → Instance
	mu                 sync.RWMutex
	reaper             *Reaper
	db                 *sqlx.DB // optional; when set, instances are persisted to the DB
	retentionResolver  RetentionResolver
}

// NewManager creates a new SandboxManager with the given backend and global config.
func NewManager(backend Backend, config GlobalSandboxConfig) *SandboxManager {
	m := &SandboxManager{
		backend:      backend,
		globalConfig: config,
		instances:    make(map[string]*Instance),
	}

	m.restoreInstances()

	m.reaper = NewReaper(m, 60*time.Second)

	logger.WithFields("backend", backend.Name(), "max_sandboxes", config.MaxSandboxes).
		Info("sandbox_manager: started")

	return m
}

// SetDB sets the database connection for persisting sandbox instance records.
// Also syncs any previously restored in-memory instances to the DB.
func (m *SandboxManager) SetDB(db *sqlx.DB) {
	m.db = db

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
		m.instances[sessionID] = inst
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
		m.touchLastUsed(sessionID)
		return inst, nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	// Double-check after acquiring write lock
	if inst, ok := m.instances[sessionID]; ok && inst.Status == StatusRunning {
		inst.LastUsedAt = time.Now()
		return inst, nil
	}

	// Clean up any stale (non-running) entry for this session so we don't
	// leak map slots, and destroy the old container if it still exists.
	if old, ok := m.instances[sessionID]; ok {
		delete(m.instances, sessionID)
		go func() {
			cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = m.backend.Destroy(cleanCtx, old.ID)
			m.markDestroyed(old.ID, nil)
		}()
	}

	// Check global sandbox limit
	if len(m.instances) >= m.globalConfig.MaxSandboxes {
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
			return nil, fmt.Errorf("image %q is not in the allowed images list", image)
		}
	}

	sandboxID := fmt.Sprintf("sbx_%s", sessionID)
	instanceConfig := InstanceConfig{
		Image:          image,
		CPULimit:       config.CPULimit,
		MemoryMB:       config.MemoryMB,
		DiskMB:         config.DiskMB,
		TimeoutSeconds: config.TimeoutSeconds,
		NetworkMode:    NetworkMode(config.NetworkMode),
		AllowedHosts:   config.AllowedHosts,
		EnvVars:        config.EnvVars,
		WorkDir:        "/workspace",
		TenantID:       tenantID,
		SessionID:      sessionID,
	}

	inst, err := m.backend.Create(ctx, sandboxID, instanceConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create sandbox: %w", err)
	}

	now := time.Now()
	inst.LastUsedAt = now
	inst.IdleRetentionSecs = m.resolveRetention(tenantID, 0)

	m.instances[sessionID] = inst
	m.persistInstance(inst)

	logger.WithFields("session_id", sessionID, "sandbox_id", sandboxID, "image", image).
		Info("sandbox_manager: created sandbox")

	return inst, nil
}

// Exec runs a command in the sandbox associated with the given session.
func (m *SandboxManager) Exec(ctx context.Context, sessionID string, req ExecRequest) (*ExecResult, error) {
	m.mu.RLock()
	inst, ok := m.instances[sessionID]
	m.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("no sandbox for session %s", sessionID)
	}

	defer m.touchLastUsed(sessionID)
	return m.backend.Exec(ctx, inst.ID, req)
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
	return m.backend.WriteFile(ctx, inst.ID, path, content)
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
	return m.backend.ReadFile(ctx, inst.ID, path)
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

// Destroy tears down the sandbox for the given session.
func (m *SandboxManager) Destroy(ctx context.Context, sessionID string) error {
	m.mu.Lock()
	inst, ok := m.instances[sessionID]
	if !ok {
		m.mu.Unlock()
		return nil // No sandbox to destroy
	}
	delete(m.instances, sessionID)
	m.mu.Unlock()

	logger.WithFields("session_id", sessionID, "sandbox_id", inst.ID).
		Info("sandbox_manager: destroying sandbox")

	err := m.backend.Destroy(ctx, inst.ID)

	m.markDestroyed(inst.ID, err)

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
	m.mu.Unlock()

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

// resolveRetention determines the idle retention in seconds for a new sandbox.
// Priority: per-agent config override > plan-tier resolver > global default.
func (m *SandboxManager) resolveRetention(tenantID string, configOverride int) int {
	if configOverride > 0 {
		return m.clampRetention(configOverride)
	}
	if m.retentionResolver != nil && tenantID != "" {
		d := m.retentionResolver.ResolveIdleRetention(tenantID)
		if d > 0 {
			return m.clampRetention(int(d.Seconds()))
		}
	}
	return m.clampRetention(m.globalConfig.DefaultIdleRetentionSecs)
}

// clampRetention caps retention at the configured maximum.
func (m *SandboxManager) clampRetention(secs int) int {
	max := m.globalConfig.MaxIdleRetentionSecs
	if max > 0 && secs > max {
		return max
	}
	if secs <= 0 {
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

	const q = `UPDATE everstack.sandbox_instances SET last_used_at = $1 WHERE id = $2 AND status = 'running'`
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

	defer m.touchLastUsed(sessionID)
	return m.backend.Shell(ctx, inst.ID, cmd)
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
		INSERT INTO everstack.sandbox_instances
			(id, session_id, tenant_id, backend, container_id, image, status, config, created_at, expires_at, last_used_at, idle_retention_secs)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		ON CONFLICT (id) DO UPDATE SET
			status              = EXCLUDED.status,
			container_id        = EXCLUDED.container_id,
			expires_at          = EXCLUDED.expires_at,
			last_used_at        = EXCLUDED.last_used_at,
			idle_retention_secs = EXCLUDED.idle_retention_secs`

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
	); err != nil {
		logger.WithFields("sandbox_id", inst.ID, "error", err.Error()).
			Warn("sandbox_manager: failed to persist instance to DB")
	}
}

// markDestroyed updates the DB record for a destroyed sandbox.
func (m *SandboxManager) markDestroyed(sandboxID string, destroyErr error) {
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
		UPDATE everstack.sandbox_instances
		SET status = $1, destroyed_at = NOW(), error = $2
		WHERE id = $3`

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := m.db.ExecContext(ctx, q, status, errStr, sandboxID); err != nil {
		logger.WithFields("sandbox_id", sandboxID, "error", err.Error()).
			Warn("sandbox_manager: failed to mark instance destroyed in DB")
	}
}

// GetExpiredInstances returns instances whose idle time has exceeded their
// retention period. For instances with IdleRetentionSecs set, expiry is
// calculated as LastUsedAt + IdleRetentionSecs. Legacy instances without
// idle retention fall back to the fixed ExpiresAt timestamp.
func (m *SandboxManager) GetExpiredInstances() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	now := time.Now()
	var expired []string
	for sessionID, inst := range m.instances {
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
