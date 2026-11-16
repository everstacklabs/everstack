// Package envmanager manages persistent sandbox environments for isolated functions.
package envmanager

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/everstacklabs/everstack/internal/functions/isolation"
	"github.com/everstacklabs/everstack/internal/functions/isolation/fnexec"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/google/uuid"
)

const (
	DefaultIDPrefix     = sandbox.FunctionEnvironmentIDPrefix
	defaultGuestWorkDir = "/tmp/function"
	defaultIdleLifetime = 10 * time.Minute
	envReapInterval     = 30 * time.Second
	healthProbeTimeout  = 3 * time.Second
	destroyAttempts     = 3
	destroyRetryDelay   = 25 * time.Millisecond
	retiredAdmissionTTL = 60 * time.Second
)

var ErrFunctionRetired = errors.New("function is disabled or was deleted")

// Backend is the sandbox surface required by Manager.
type Backend interface {
	Create(ctx context.Context, id string, cfg sandbox.InstanceConfig) (*sandbox.Instance, error)
	Exec(ctx context.Context, id string, req sandbox.ExecRequest) (*sandbox.ExecResult, error)
	WriteFile(ctx context.Context, id, path string, content []byte) error
	Destroy(ctx context.Context, id string) error
	List(ctx context.Context) ([]*sandbox.Instance, error)
}

// Options configures persistent function environments.
type Options struct {
	Image            string
	IDPrefix         string
	IdleLifetime     time.Duration
	MaxAge           time.Duration
	MaxEnvs          int
	MaxEnvsPerTenant int
	DNSServers       []string
	GuestWorkDir     string
	DiskMB           int64
	CheckRuntime     bool
}

// EnvSpec contains the immutable sandbox settings for one environment.
type EnvSpec struct {
	Runtime      isolation.Runtime
	MemoryMB     int64
	VCPUs        float64
	NetworkMode  sandbox.NetworkMode
	AllowedHosts []string
	TenantID     string
	FunctionID   string
}

// CapacityError reports that creating another environment would exceed a cap.
type CapacityError struct {
	TenantID string
	Limit    int
	Kind     string
}

// RuntimeUnavailableError is safe to return to the function owner. The cause
// is retained for logs but is deliberately excluded from Error because it may
// contain backend identifiers or host paths.
type RuntimeUnavailableError struct {
	Runtime isolation.Runtime
	Image   string
	Cause   error
}

func (e *RuntimeUnavailableError) Error() string {
	return fmt.Sprintf("runtime %s is not available in image %s", e.Runtime, e.Image)
}

func (e *RuntimeUnavailableError) Unwrap() error { return e.Cause }

func (e *CapacityError) Error() string {
	if e == nil {
		return "function environment capacity reached"
	}
	if e.Kind == "tenant" {
		return fmt.Sprintf("function environment capacity reached for tenant %s: limit %d", e.TenantID, e.Limit)
	}
	return fmt.Sprintf("function environment capacity reached: limit %d", e.Limit)
}

// IsCapacityError reports whether err is a function environment capacity error.
func IsCapacityError(err error) bool {
	var capacityErr *CapacityError
	return errors.As(err, &capacityErr)
}

// Manager owns persistent function environments created through a sandbox backend.
type Manager struct {
	backend Backend
	opts    Options

	mu      sync.Mutex
	envs    map[string]*environment
	retired map[*environment]struct{}
	blocked map[string]time.Time

	stop chan struct{}
	done chan struct{}
	once sync.Once
}

type environment struct {
	key        string
	tenantID   string
	functionID string
	runtime    isolation.Runtime

	ensureMu     sync.Mutex
	sandboxID    string
	guestTimeout bool
	retired      atomic.Bool
	destroying   bool

	active        atomic.Int32
	lastUsedNano  atomic.Int64
	createdAtNano atomic.Int64
}

func (e *environment) touch(now time.Time) { e.lastUsedNano.Store(now.UnixNano()) }

// New constructs a manager and starts its idle reaper.
func New(backend Backend, opts Options) *Manager {
	if opts.IDPrefix == "" {
		opts.IDPrefix = DefaultIDPrefix
	}
	if opts.GuestWorkDir == "" {
		opts.GuestWorkDir = defaultGuestWorkDir
	}
	if opts.IdleLifetime <= 0 {
		opts.IdleLifetime = defaultIdleLifetime
	}
	m := &Manager{
		backend: backend,
		opts:    opts,
		envs:    make(map[string]*environment),
		retired: make(map[*environment]struct{}),
		blocked: make(map[string]time.Time),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
	}
	go m.reapLoop()
	return m
}

// Stop halts background reaping. It does not destroy environments.
func (m *Manager) Stop() {
	if m == nil {
		return
	}
	m.once.Do(func() { close(m.stop) })
}

// StopAndWait halts background reaping and waits for the reaper to exit.
func (m *Manager) StopAndWait(ctx context.Context) error {
	if m == nil {
		return nil
	}
	m.Stop()
	select {
	case <-m.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Invoke creates or reuses an environment and dispatches one function call.
func (m *Manager) Invoke(ctx context.Context, envKey string, spec EnvSpec, req isolation.ExecutionRequest) (*isolation.ExecutionResult, bool, error) {
	return m.InvokeWithObserver(ctx, envKey, spec, req, nil)
}

// InvokeWithObserver is Invoke with a callback immediately before dispatch.
// The callback receives true for a warm environment.
func (m *Manager) InvokeWithObserver(
	ctx context.Context,
	envKey string,
	spec EnvSpec,
	req isolation.ExecutionRequest,
	beforeDispatch func(warm bool),
) (*isolation.ExecutionResult, bool, error) {
	if !fnexec.SupportsRuntime(spec.Runtime) {
		return nil, false, fmt.Errorf("unsupported runtime: %s", spec.Runtime)
	}
	if strings.TrimSpace(spec.TenantID) == "" {
		return nil, false, fmt.Errorf("function environment requires a tenant id")
	}
	if strings.TrimSpace(spec.FunctionID) == "" {
		return nil, false, fmt.Errorf("function environment requires a function id")
	}

	regKey := registryKey(spec.TenantID, spec.FunctionID, envKey)
	env, stale, err := m.reserve(regKey, spec)
	if len(stale) > 0 {
		m.destroyEnvironmentsAsync(stale, 15*time.Second)
	}
	if err != nil {
		return nil, false, err
	}
	retire := false
	defer func() { m.release(env, retire) }()

	sandboxID, coldStart, guestTimeout, err := m.ensureAlive(ctx, env, spec)
	if err != nil {
		return nil, false, fmt.Errorf("prepare function env: %w", err)
	}
	if beforeDispatch != nil {
		beforeDispatch(!coldStart)
	}

	ex := &backendExecer{backend: m.backend, sandboxID: sandboxID}
	startedAt := time.Now()
	result, dispatchErr := fnexec.DispatchWithOptions(ctx, ex, m.opts.GuestWorkDir, fnexec.DispatchOptions{
		CleanupOnExit:   true,
		UseGuestTimeout: guestTimeout,
	}, req)
	if dispatchErr != nil {
		return nil, coldStart, dispatchErr
	}
	if result != nil {
		result.DurationMS = time.Since(startedAt).Milliseconds()
		// A cancelled call may leave its process running in the
		// environment, exactly like a timeout, so neither is reused.
		retire = result.ErrorType == isolation.ErrorTypeTimeout || result.ErrorType == isolation.ErrorTypeCancelled
	}
	retire = retire || errors.Is(ctx.Err(), context.DeadlineExceeded)
	return result, coldStart, nil
}

func registryKey(tenantID, functionID, envKey string) string {
	return tenantID + "\x00" + functionID + "\x00" + envKey
}

func (m *Manager) reserve(regKey string, spec EnvSpec) (*environment, []*environment, error) {
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()

	blockedKey := functionRetirementKey(spec.TenantID, spec.FunctionID)
	if until, ok := m.blocked[blockedKey]; ok {
		if now.Before(until) {
			return nil, nil, ErrFunctionRetired
		}
		delete(m.blocked, blockedKey)
	}

	var stale []*environment
	if existing, ok := m.envs[regKey]; ok && m.expiredByAge(existing, now) {
		m.retireLocked(existing)
		if existing.active.Load() == 0 {
			stale = append(stale, existing)
		}
	}

	env, ok := m.envs[regKey]
	if !ok {
		for _, existing := range m.envs {
			if existing.tenantID != spec.TenantID || existing.functionID != spec.FunctionID {
				continue
			}
			m.retireLocked(existing)
			if existing.active.Load() == 0 {
				stale = append(stale, existing)
			}
		}
		if m.opts.MaxEnvs > 0 && m.environmentCountLocked() >= m.opts.MaxEnvs {
			return nil, stale, &CapacityError{Limit: m.opts.MaxEnvs, Kind: "total"}
		}
		if m.opts.MaxEnvsPerTenant > 0 && m.tenantEnvCountLocked(spec.TenantID) >= m.opts.MaxEnvsPerTenant {
			return nil, stale, &CapacityError{TenantID: spec.TenantID, Limit: m.opts.MaxEnvsPerTenant, Kind: "tenant"}
		}
		env = &environment{
			key:        regKey,
			tenantID:   spec.TenantID,
			functionID: spec.FunctionID,
			runtime:    spec.Runtime,
		}
		env.touch(now)
		m.envs[regKey] = env
	}
	env.active.Add(1)
	return env, stale, nil
}

func (m *Manager) tenantEnvCountLocked(tenantID string) int {
	count := 0
	for _, env := range m.envs {
		if env.tenantID == tenantID {
			count++
		}
	}
	for env := range m.retired {
		if env.tenantID == tenantID {
			count++
		}
	}
	return count
}

func (m *Manager) environmentCountLocked() int {
	return len(m.envs) + len(m.retired)
}

func (m *Manager) retireLocked(env *environment) {
	if m.envs[env.key] == env {
		delete(m.envs, env.key)
	}
	env.retired.Store(true)
	m.retired[env] = struct{}{}
}

func (m *Manager) release(env *environment, retire bool) {
	now := time.Now()
	m.mu.Lock()
	if retire || m.expiredByAge(env, now) {
		m.retireLocked(env)
	}
	remaining := env.active.Add(-1)
	env.touch(now)
	remove := remaining == 0 && (env.retired.Load() || m.environmentFailed(env))
	if remove {
		m.retireLocked(env)
	}
	m.mu.Unlock()
	if remove {
		m.destroyEnvironmentsAsync([]*environment{env}, 15*time.Second)
	}
}

func (m *Manager) destroyEnvironmentsAsync(envs []*environment, timeout time.Duration) {
	m.mu.Lock()
	queued := make([]*environment, 0, len(envs))
	for _, env := range envs {
		if env == nil || env.active.Load() != 0 || env.destroying {
			continue
		}
		env.destroying = true
		queued = append(queued, env)
	}
	m.mu.Unlock()
	if len(queued) == 0 {
		return
	}
	go func() {
		for _, env := range queued {
			m.destroyEnvironment(env, timeout)
		}
	}()
}

func (m *Manager) environmentFailed(env *environment) bool {
	env.ensureMu.Lock()
	defer env.ensureMu.Unlock()
	return env.sandboxID == ""
}

func (m *Manager) expiredByAge(env *environment, now time.Time) bool {
	createdAtNano := env.createdAtNano.Load()
	return m.opts.MaxAge > 0 && createdAtNano != 0 && now.Sub(time.Unix(0, createdAtNano)) >= m.opts.MaxAge
}

func (m *Manager) ensureAlive(ctx context.Context, env *environment, spec EnvSpec) (string, bool, bool, error) {
	if env.retired.Load() {
		return "", false, false, ErrFunctionRetired
	}
	env.ensureMu.Lock()
	defer env.ensureMu.Unlock()
	if env.retired.Load() {
		return "", false, false, ErrFunctionRetired
	}

	if env.sandboxID != "" {
		if m.healthy(ctx, env.sandboxID) {
			return env.sandboxID, false, env.guestTimeout, nil
		}
		if env.active.Load() > 1 {
			return env.sandboxID, false, env.guestTimeout, nil
		}
		logger.WithFields("env_key", env.key, "sandbox_id", env.sandboxID).
			Warn("function env guest unhealthy; recreating")
		destroyCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_ = m.backend.Destroy(destroyCtx, env.sandboxID)
		cancel()
		env.sandboxID = ""
		env.guestTimeout = false
	}

	id := m.newEnvironmentID(spec.FunctionID)
	cfg := sandbox.InstanceConfig{
		Image:          m.opts.Image,
		CPULimit:       spec.VCPUs,
		MemoryMB:       spec.MemoryMB,
		DiskMB:         m.opts.DiskMB,
		NetworkMode:    spec.NetworkMode,
		AllowedHosts:   append([]string(nil), spec.AllowedHosts...),
		DNSServers:     append([]string(nil), m.opts.DNSServers...),
		WorkDir:        "/workspace",
		TenantID:       spec.TenantID,
		TimeoutSeconds: int(m.opts.IdleLifetime / time.Second),
	}
	if _, err := m.backend.Create(ctx, id, cfg); err != nil {
		return "", false, false, err
	}
	env.sandboxID = id
	env.createdAtNano.Store(time.Now().UnixNano())
	if env.retired.Load() {
		return "", false, false, ErrFunctionRetired
	}

	if m.opts.CheckRuntime {
		if err := m.checkRuntime(ctx, id, spec.Runtime); err != nil {
			destroyCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			_ = m.backend.Destroy(destroyCtx, id)
			cancel()
			env.sandboxID = ""
			return "", false, false, err
		}
	}
	env.guestTimeout = m.hasGuestTimeout(ctx, id)
	return id, true, env.guestTimeout, nil
}

func (m *Manager) hasGuestTimeout(ctx context.Context, sandboxID string) bool {
	probeCtx, cancel := context.WithTimeout(ctx, healthProbeTimeout)
	defer cancel()
	res, err := m.backend.Exec(probeCtx, sandboxID, sandbox.ExecRequest{
		Command:   []string{"sh", "-c", "command -v timeout >/dev/null 2>&1"},
		Timeout:   healthProbeTimeout,
		SilentLog: true,
	})
	return err == nil && res != nil && res.ExitCode == 0 && !res.TimedOut
}

func (m *Manager) healthy(ctx context.Context, sandboxID string) bool {
	healthCtx, cancel := context.WithTimeout(ctx, healthProbeTimeout)
	defer cancel()
	res, err := m.backend.Exec(healthCtx, sandboxID, sandbox.ExecRequest{
		Command: []string{"true"},
		Timeout: healthProbeTimeout,
	})
	return err == nil && res != nil && res.ExitCode == 0 && !res.TimedOut
}

func (m *Manager) checkRuntime(ctx context.Context, sandboxID string, runtime isolation.Runtime) error {
	command := runtimeProbe(runtime)
	probeCtx, cancel := context.WithTimeout(ctx, healthProbeTimeout)
	defer cancel()
	res, err := m.backend.Exec(probeCtx, sandboxID, sandbox.ExecRequest{
		Command: command,
		Timeout: healthProbeTimeout,
	})
	if err == nil && res != nil && res.ExitCode == 0 && !res.TimedOut {
		return nil
	}
	detail := "interpreter command failed"
	if err != nil {
		detail = err.Error()
	} else if res != nil && strings.TrimSpace(res.Stderr) != "" {
		detail = strings.TrimSpace(res.Stderr)
	}
	image := m.opts.Image
	if image == "" {
		image = "the configured sandbox image"
	}
	logger.WithFields("runtime", runtime, "image", image, "error", detail).
		Warn("function environment runtime probe failed")
	return &RuntimeUnavailableError{Runtime: runtime, Image: image, Cause: errors.New(detail)}
}

func runtimeProbe(runtime isolation.Runtime) []string {
	switch runtime {
	case isolation.RuntimeNodeJS20:
		return []string{"node", "--version"}
	case isolation.RuntimePython3:
		return []string{"python3", "--version"}
	case isolation.RuntimeDeno:
		return []string{"deno", "--version"}
	default:
		return []string{"false"}
	}
}

func (m *Manager) newEnvironmentID(functionID string) string {
	fid := fnexec.SafeID(functionID)
	if len(fid) > 16 {
		fid = fid[:16]
	}
	if fid == "" {
		fid = "fn"
	}
	return m.opts.IDPrefix + fid + "-" + uuid.NewString()[:8]
}

func (m *Manager) reapLoop() {
	defer close(m.done)
	ticker := time.NewTicker(envReapInterval)
	defer ticker.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-ticker.C:
			m.reapIdle()
		}
	}
}

func (m *Manager) reapIdle() {
	now := time.Now()
	var reap []*environment
	m.mu.Lock()
	for key, until := range m.blocked {
		if !now.Before(until) {
			delete(m.blocked, key)
		}
	}
	for _, env := range m.envs {
		if m.expiredByAge(env, now) {
			m.retireLocked(env)
			if env.active.Load() == 0 {
				reap = append(reap, env)
			}
			continue
		}
		if env.active.Load() != 0 {
			continue
		}
		lastUsed := time.Unix(0, env.lastUsedNano.Load())
		if now.Sub(lastUsed) < m.opts.IdleLifetime && !m.expiredByAge(env, now) {
			continue
		}
		m.retireLocked(env)
		reap = append(reap, env)
	}
	for env := range m.retired {
		if env.active.Load() == 0 {
			reap = append(reap, env)
		}
	}
	m.mu.Unlock()
	m.destroyEnvironmentsAsync(reap, 15*time.Second)
}

func (m *Manager) destroyEnvironment(env *environment, timeout time.Duration) {
	env.ensureMu.Lock()
	id := env.sandboxID
	if id == "" {
		env.ensureMu.Unlock()
		m.finishEnvironmentDestroy(env, true)
		return
	}
	var destroyErr error
	for attempt := 1; attempt <= destroyAttempts; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		destroyErr = m.backend.Destroy(ctx, id)
		cancel()
		if destroyErr == nil {
			env.sandboxID = ""
			env.ensureMu.Unlock()
			m.finishEnvironmentDestroy(env, true)
			return
		}
		if attempt < destroyAttempts {
			time.Sleep(time.Duration(attempt) * destroyRetryDelay)
		}
	}
	env.ensureMu.Unlock()
	m.finishEnvironmentDestroy(env, false)
	logger.WithFields("env_key", env.key, "sandbox_id", id, "error", destroyErr.Error(), "attempts", destroyAttempts).
		Error("failed to destroy function environment after retries")
}

func (m *Manager) finishEnvironmentDestroy(env *environment, succeeded bool) {
	m.mu.Lock()
	env.destroying = false
	if succeeded {
		delete(m.retired, env)
	}
	m.mu.Unlock()
}

// Sweep destroys unmanaged function environments old enough to be leftovers.
// A zero minimum age preserves the firecracker-agent startup behavior.
func (m *Manager) Sweep(ctx context.Context, minimumAge time.Duration) error {
	instances, err := m.backend.List(ctx)
	if err != nil {
		return err
	}
	known := m.environmentIDs()
	now := time.Now()
	var errs []error
	for _, inst := range instances {
		if inst == nil || !strings.HasPrefix(inst.ID, m.opts.IDPrefix) {
			continue
		}
		if _, ok := known[inst.ID]; ok {
			continue
		}
		if minimumAge > 0 {
			if inst.CreatedAt.IsZero() || now.Sub(inst.CreatedAt) < minimumAge {
				continue
			}
		}
		destroyCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		destroyErr := m.backend.Destroy(destroyCtx, inst.ID)
		cancel()
		if destroyErr != nil {
			errs = append(errs, fmt.Errorf("destroy function environment %s: %w", inst.ID, destroyErr))
		}
	}
	return errors.Join(errs...)
}

func (m *Manager) environmentIDs() map[string]struct{} {
	m.mu.Lock()
	envs := make([]*environment, 0, len(m.envs)+len(m.retired))
	for _, env := range m.envs {
		envs = append(envs, env)
	}
	for env := range m.retired {
		envs = append(envs, env)
	}
	m.mu.Unlock()
	ids := make(map[string]struct{}, len(envs))
	for _, env := range envs {
		env.ensureMu.Lock()
		if env.sandboxID != "" {
			ids[env.sandboxID] = struct{}{}
		}
		env.ensureMu.Unlock()
	}
	return ids
}

// DestroyAll removes all environments owned by this process.
func (m *Manager) DestroyAll(ctx context.Context) error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	envs := make([]*environment, 0, len(m.envs)+len(m.retired))
	for key, env := range m.envs {
		delete(m.envs, key)
		envs = append(envs, env)
	}
	for env := range m.retired {
		delete(m.retired, env)
		envs = append(envs, env)
	}
	m.mu.Unlock()
	jobs := make(chan *environment)
	results := make(chan error, len(envs))
	workerCount := 4
	if len(envs) < workerCount {
		workerCount = len(envs)
	}
	var workers sync.WaitGroup
	for range workerCount {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for env := range jobs {
				env.ensureMu.Lock()
				id := env.sandboxID
				env.sandboxID = ""
				env.ensureMu.Unlock()
				if id == "" {
					continue
				}
				if err := m.backend.Destroy(ctx, id); err != nil {
					results <- fmt.Errorf("destroy function environment %s: %w", id, err)
				}
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, env := range envs {
			jobs <- env
		}
	}()
	workers.Wait()
	close(results)
	var errs []error
	for err := range results {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// RetireFunction prevents new calls from using any current environment for a
// tenant and function. Idle environments are destroyed immediately; active
// environments are destroyed after their final call returns.
func (m *Manager) RetireFunction(tenantID, functionID string) {
	m.retireFunction(tenantID, functionID, false)
}

// RetireDisabledFunction blocks new environment creation briefly while
// deleting or disabling a function propagates through concurrent requests.
func (m *Manager) RetireDisabledFunction(tenantID, functionID string) {
	m.retireFunction(tenantID, functionID, true)
}

func (m *Manager) retireFunction(tenantID, functionID string, blockAdmission bool) {
	if m == nil || tenantID == "" || functionID == "" {
		return
	}
	var idle []*environment
	m.mu.Lock()
	if blockAdmission {
		m.blocked[functionRetirementKey(tenantID, functionID)] = time.Now().Add(retiredAdmissionTTL)
	}
	for _, env := range m.envs {
		if env.tenantID != tenantID || env.functionID != functionID {
			continue
		}
		m.retireLocked(env)
		if env.active.Load() == 0 {
			idle = append(idle, env)
		}
	}
	m.mu.Unlock()
	if len(idle) > 0 {
		m.destroyEnvironmentsAsync(idle, 15*time.Second)
	}
}

func functionRetirementKey(tenantID, functionID string) string {
	return tenantID + "\x00" + functionID
}

// ComputeEnvKey hashes all environment-defining inputs for an invocation.
func ComputeEnvKey(req isolation.ExecutionRequest) string {
	h := sha256.New()
	fmt.Fprintf(h, "runtime=%s\x00", req.Runtime)
	fmt.Fprintf(h, "mem=%d\x00vcpu=%d\x00net=%s\x00", req.MemoryMB, req.VCPUs, req.NetworkMode)
	for _, host := range req.AllowedHosts {
		fmt.Fprintf(h, "host=%s\x00", host)
	}
	for _, pkg := range req.Packages {
		fmt.Fprintf(h, "pkg=%s\x00", pkg)
	}
	fmt.Fprintf(h, "fn=%s\x00tenant=%s\x00code=", req.FunctionID, req.TenantID)
	_, _ = h.Write([]byte(req.Code))
	return hex.EncodeToString(h.Sum(nil))
}

type backendExecer struct {
	backend   Backend
	sandboxID string
}

func (e *backendExecer) Exec(ctx context.Context, cmd fnexec.ExecCall) (*fnexec.ExecOutcome, error) {
	res, err := e.backend.Exec(ctx, e.sandboxID, sandbox.ExecRequest{
		Command: cmd.Command,
		WorkDir: cmd.WorkDir,
		Env:     cmd.Env,
		Timeout: time.Duration(cmd.TimeoutMS) * time.Millisecond,
	})
	if err != nil {
		return nil, err
	}
	return &fnexec.ExecOutcome{
		Stdout:   res.Stdout,
		Stderr:   res.Stderr,
		ExitCode: res.ExitCode,
		TimedOut: res.TimedOut,
	}, nil
}

func (e *backendExecer) WriteFile(ctx context.Context, path string, content []byte) error {
	return e.backend.WriteFile(ctx, e.sandboxID, path, content)
}
