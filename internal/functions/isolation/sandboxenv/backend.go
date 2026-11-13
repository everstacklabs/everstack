// Package sandboxenv runs isolated functions on a configured sandbox backend.
package sandboxenv

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/everstacklabs/everstack/internal/functions/isolation"
	"github.com/everstacklabs/everstack/internal/functions/isolation/envmanager"
	"github.com/everstacklabs/everstack/internal/functions/isolation/fnexec"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

const (
	defaultTimeoutMS        = 30000
	defaultMemoryMB         = 512
	defaultVCPUs            = 0.5
	minimumMemoryMB         = 128
	maximumMemoryMB         = 2048
	minimumVCPUs            = 0.5
	maximumVCPUs            = 2.0
	defaultMaxEnvs          = 50
	defaultMaxEnvsPerTenant = 10
	defaultIdleLifetime     = 10 * time.Minute
	defaultMaxAge           = 20 * time.Minute
	defaultSweepInterval    = 10 * time.Minute
	defaultStopTimeout      = 20 * time.Second
	maximumExecutionTimeout = 15 * time.Minute
)

// Config configures the sandbox-backed function runtime.
type Config struct {
	Image            string
	DefaultTimeoutMS int
	DefaultMemoryMB  int
	DefaultVCPUs     float64
	MaxEnvs          int
	MaxEnvsPerTenant int
	IdleLifetime     time.Duration
	MaxAge           time.Duration
	DNSServers       []string
	GuestWorkDir     string
	DiskMB           int64
	SweepInterval    time.Duration
}

// DefaultConfig returns the gateway defaults for sandbox-backed functions.
func DefaultConfig() Config {
	return Config{
		DefaultTimeoutMS: defaultTimeoutMS,
		DefaultMemoryMB:  defaultMemoryMB,
		DefaultVCPUs:     defaultVCPUs,
		MaxEnvs:          defaultMaxEnvs,
		MaxEnvsPerTenant: defaultMaxEnvsPerTenant,
		IdleLifetime:     defaultIdleLifetime,
		MaxAge:           defaultMaxAge,
		DiskMB:           sandbox.DefaultSandboxConfig().DiskMB,
		SweepInterval:    defaultSweepInterval,
	}
}

// Backend implements isolation.Backend over a sandbox.Backend.
type Backend struct {
	manager     *envmanager.Manager
	backendName string
	cfg         Config
	execLogger  *isolation.ExecutionLogger

	startMu   sync.Mutex
	started   bool
	stopping  bool
	stopSweep context.CancelFunc
	sweepDone chan struct{}
	inFlight  sync.WaitGroup

	totalExecutions atomic.Int64
	activeRequests  atomic.Int32
	warmHits        atomic.Int64
	coldStarts      atomic.Int64
	totalDurationMS atomic.Int64
	totalErrors     atomic.Int64
}

var _ isolation.Backend = (*Backend)(nil)

// New creates a sandbox-backed isolated-functions backend.
func New(backend sandbox.Backend, backendName string, cfg Config) (*Backend, error) {
	if backend == nil {
		return nil, fmt.Errorf("sandbox functions backend requires a sandbox backend")
	}
	if backendName == "" {
		backendName = backend.Name()
	}
	defaults := DefaultConfig()
	if cfg.DefaultTimeoutMS <= 0 {
		cfg.DefaultTimeoutMS = defaults.DefaultTimeoutMS
	}
	if cfg.DefaultTimeoutMS > int(maximumExecutionTimeout/time.Millisecond) {
		cfg.DefaultTimeoutMS = int(maximumExecutionTimeout / time.Millisecond)
	}
	if cfg.DefaultMemoryMB <= 0 {
		cfg.DefaultMemoryMB = defaults.DefaultMemoryMB
	}
	if cfg.DefaultVCPUs <= 0 {
		cfg.DefaultVCPUs = defaults.DefaultVCPUs
	}
	if cfg.IdleLifetime <= 0 {
		cfg.IdleLifetime = defaults.IdleLifetime
	}
	if cfg.MaxAge <= 0 {
		cfg.MaxAge = defaults.MaxAge
	}
	if cfg.MaxEnvs <= 0 {
		cfg.MaxEnvs = defaults.MaxEnvs
	}
	if cfg.MaxEnvsPerTenant <= 0 {
		cfg.MaxEnvsPerTenant = defaults.MaxEnvsPerTenant
	}
	if cfg.DiskMB <= 0 {
		cfg.DiskMB = defaults.DiskMB
	}
	if cfg.SweepInterval <= 0 {
		cfg.SweepInterval = defaults.SweepInterval
	}

	manager := envmanager.New(backend, envmanager.Options{
		Image:            cfg.Image,
		IDPrefix:         envmanager.DefaultIDPrefix,
		IdleLifetime:     cfg.IdleLifetime,
		MaxAge:           cfg.MaxAge,
		MaxEnvs:          cfg.MaxEnvs,
		MaxEnvsPerTenant: cfg.MaxEnvsPerTenant,
		DNSServers:       cfg.DNSServers,
		GuestWorkDir:     cfg.GuestWorkDir,
		DiskMB:           cfg.DiskMB,
		CheckRuntime:     true,
	})
	return &Backend{
		manager:     manager,
		backendName: backendName,
		cfg:         cfg,
		execLogger:  isolation.NewExecutionLogger("sandbox:" + backendName),
	}, nil
}

// Name returns the generic isolation backend name.
func (b *Backend) Name() string { return "sandbox" }

// SandboxBackendName returns the configured sandbox implementation name.
func (b *Backend) SandboxBackendName() string { return b.backendName }

// Start sweeps old leftovers and starts periodic sweeping.
func (b *Backend) Start(ctx context.Context) error {
	b.startMu.Lock()
	defer b.startMu.Unlock()
	if b.stopping {
		return fmt.Errorf("sandbox function backend is stopping")
	}
	if b.started {
		return nil
	}
	// A live environment retires at MaxAge and can remain until its last
	// bounded invocation finishes. Cross-replica sweeping waits for that full
	// window plus a clock and scheduling margin before treating it as abandoned.
	minimumAge := b.cfg.MaxAge + maximumExecutionTimeout + 10*time.Minute
	if err := b.manager.Sweep(ctx, minimumAge); err != nil {
		return fmt.Errorf("sweep function environments: %w", err)
	}
	sweepCtx, cancel := context.WithCancel(context.Background())
	b.stopSweep = cancel
	b.sweepDone = make(chan struct{})
	b.started = true
	go b.sweepLoop(sweepCtx, minimumAge, b.sweepDone)
	return nil
}

func (b *Backend) sweepLoop(ctx context.Context, minimumAge time.Duration, done chan<- struct{}) {
	defer close(done)
	ticker := time.NewTicker(b.cfg.SweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sweepCtx, cancel := context.WithTimeout(context.Background(), time.Minute)
			_ = b.manager.Sweep(sweepCtx, minimumAge)
			cancel()
		}
	}
}

// Stop halts background work and destroys environments owned by this process.
func (b *Backend) Stop(ctx context.Context) error {
	b.startMu.Lock()
	b.stopping = true
	if b.stopSweep != nil {
		b.stopSweep()
	}
	done := b.sweepDone
	b.started = false
	b.stopSweep = nil
	b.sweepDone = nil
	b.startMu.Unlock()

	inFlightDone := make(chan struct{})
	go func() {
		b.inFlight.Wait()
		close(inFlightDone)
	}()
	var waitErr error
	select {
	case <-inFlightDone:
	case <-ctx.Done():
		waitErr = ctx.Err()
	}
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			waitErr = errors.Join(waitErr, ctx.Err())
		}
	}
	managerErr := b.manager.StopAndWait(ctx)
	destroyCtx, cancel := context.WithTimeout(context.Background(), defaultStopTimeout)
	defer cancel()
	destroyErr := b.manager.DestroyAll(destroyCtx)
	return errors.Join(waitErr, managerErr, destroyErr)
}

// RetireFunction retires all environments for one tenant-owned function.
func (b *Backend) RetireFunction(tenantID, functionID string) {
	if b != nil {
		b.manager.RetireFunction(tenantID, functionID)
	}
}

// RetireDisabledFunction retires current environments and briefly blocks
// recreation for a function that was disabled or deleted.
func (b *Backend) RetireDisabledFunction(tenantID, functionID string) {
	if b != nil {
		b.manager.RetireDisabledFunction(tenantID, functionID)
	}
}

// SupportsRuntime reports whether fnexec supports the runtime.
func (b *Backend) SupportsRuntime(runtime isolation.Runtime) bool {
	return fnexec.SupportsRuntime(runtime)
}

// Execute dispatches one function invocation in a persistent sandbox.
func (b *Backend) Execute(ctx context.Context, req isolation.ExecutionRequest) (*isolation.ExecutionResult, error) {
	b.startMu.Lock()
	if b.stopping {
		b.startMu.Unlock()
		return nil, fmt.Errorf("sandbox function backend is stopping")
	}
	b.inFlight.Add(1)
	b.startMu.Unlock()
	defer b.inFlight.Done()

	if req.TenantID == "" {
		return nil, fmt.Errorf("sandbox function execution requires a tenant id")
	}
	if req.FunctionID == "" {
		return nil, fmt.Errorf("sandbox function execution requires a function id")
	}
	b.applyDefaults(&req)
	if !b.SupportsRuntime(req.Runtime) {
		return &isolation.ExecutionResult{
			Success:   false,
			Error:     fmt.Sprintf("unsupported runtime: %q", req.Runtime),
			ErrorType: isolation.ErrorTypeRuntime,
		}, nil
	}

	b.activeRequests.Add(1)
	b.totalExecutions.Add(1)
	defer b.activeRequests.Add(-1)

	spec := envmanager.EnvSpec{
		Runtime:      req.Runtime,
		MemoryMB:     int64(req.MemoryMB),
		VCPUs:        b.resolvedVCPUs(req.VCPUs),
		NetworkMode:  sandbox.NetworkMode(req.NetworkMode),
		AllowedHosts: append([]string(nil), req.AllowedHosts...),
		TenantID:     req.TenantID,
		FunctionID:   req.FunctionID,
	}
	dispatchStarted := false
	warm := false
	result, coldStart, err := b.manager.InvokeWithObserver(
		ctx,
		envmanager.ComputeEnvKey(req),
		spec,
		req,
		func(isWarm bool) {
			dispatchStarted = true
			warm = isWarm
			b.execLogger.LogExecutionStarted(req, isWarm)
		},
	)
	if coldStart {
		b.coldStarts.Add(1)
	} else if err == nil {
		b.warmHits.Add(1)
	}
	if result != nil {
		b.totalDurationMS.Add(result.DurationMS)
	}
	if err != nil || (result != nil && !result.Success) {
		b.totalErrors.Add(1)
		b.execLogger.LogExecutionError(req, result, dispatchStarted && warm, err)
	} else {
		b.execLogger.LogExecutionCompleted(req, result, warm)
	}
	if errors.Is(err, sandbox.ErrAllowlistedNetworkUnavailable) {
		return &isolation.ExecutionResult{
			Success:   false,
			Error:     sandbox.ErrAllowlistedNetworkUnavailable.Error(),
			ErrorType: isolation.ErrorTypeSetup,
		}, nil
	}
	var setupErr *sandbox.FunctionEnvironmentSetupError
	if errors.As(err, &setupErr) {
		return &isolation.ExecutionResult{
			Success:   false,
			Error:     setupErr.Error(),
			ErrorType: isolation.ErrorTypeSetup,
		}, nil
	}
	if errors.Is(err, envmanager.ErrFunctionRetired) {
		return &isolation.ExecutionResult{
			Success:   false,
			Error:     envmanager.ErrFunctionRetired.Error(),
			ErrorType: isolation.ErrorTypeSetup,
		}, nil
	}
	return result, err
}

func (b *Backend) applyDefaults(req *isolation.ExecutionRequest) {
	if req.TimeoutMS <= 0 {
		req.TimeoutMS = b.cfg.DefaultTimeoutMS
	}
	if req.TimeoutMS > int(maximumExecutionTimeout/time.Millisecond) {
		req.TimeoutMS = int(maximumExecutionTimeout / time.Millisecond)
	}
	if req.MemoryMB <= 0 {
		req.MemoryMB = b.cfg.DefaultMemoryMB
	}
	if req.MemoryMB < minimumMemoryMB {
		req.MemoryMB = minimumMemoryMB
	}
	if req.MemoryMB > maximumMemoryMB {
		req.MemoryMB = maximumMemoryMB
	}
	if req.VCPUs < 0 {
		req.VCPUs = 0
	}
	if req.VCPUs > int(maximumVCPUs) {
		req.VCPUs = int(maximumVCPUs)
	}
	if req.NetworkMode == "" {
		req.NetworkMode = isolation.NetworkDeny
	}
}

func (b *Backend) resolvedVCPUs(requested int) float64 {
	value := float64(requested)
	if requested <= 0 {
		value = b.cfg.DefaultVCPUs
	}
	if value < minimumVCPUs {
		return minimumVCPUs
	}
	if value > maximumVCPUs {
		return maximumVCPUs
	}
	return value
}

// Stats returns process-local function execution statistics.
func (b *Backend) Stats() isolation.BackendStats {
	return isolation.BackendStats{
		Name:            b.Name(),
		ActiveRequests:  int(b.activeRequests.Load()),
		TotalExecutions: b.totalExecutions.Load(),
		WarmHits:        b.warmHits.Load(),
		ColdStarts:      b.coldStarts.Load(),
		TotalDurationMs: b.totalDurationMS.Load(),
		TotalErrors:     b.totalErrors.Load(),
		RuntimeStats: map[isolation.Runtime]isolation.RuntimeStats{
			isolation.RuntimeNodeJS20: {},
			isolation.RuntimeDeno:     {},
			isolation.RuntimePython3:  {},
		},
	}
}
