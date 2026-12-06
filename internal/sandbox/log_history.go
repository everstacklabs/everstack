package sandbox

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
)

// SetLogHistoryRecorder installs the optional recorder during gateway startup.
func (m *SandboxManager) SetLogHistoryRecorder(recorder *loghistory.Recorder) {
	m.logHistory.Store(recorder)
}

// LogHistoryEnabled reports whether the gateway has a working recorder.
func (m *SandboxManager) LogHistoryEnabled() bool {
	return m.logHistory.Load() != nil
}

func (m *SandboxManager) recordExecHistory(inst *Instance, req ExecRequest, command string, start time.Time, durationMs int64, result *ExecResult, err error) {
	recorder := m.logHistory.Load()
	if recorder == nil || req.SilentLog {
		return
	}
	block := loghistory.ExecBlock{
		TenantID: inst.Config.TenantID, SandboxID: inst.ID, SessionID: inst.Config.SessionID,
		Start: start, Command: command, DurationMs: durationMs, Failed: err != nil || result == nil,
	}
	if result != nil && err == nil {
		block.Stdout, block.Stderr = result.Stdout, result.Stderr
		block.ExitCode, block.TimedOut = result.ExitCode, result.TimedOut
	}
	recorder.RecordExec(block)
}

const (
	maxProcessLogObservers         = 32
	maxProcessLogWatchesPerTenant  = 4
	maxProcessLogWatchesPerSandbox = 2
	processHistoryReadLimit        = 256 << 10
	processHistoryReadTimeout      = 2 * time.Second
)

type processLogWatchLimiter struct {
	mu                                  sync.Mutex
	total                               int
	byTenant                            map[string]int
	bySandbox                           map[string]int
	warnGlobal, warnTenant, warnSandbox sync.Once
}

func (l *processLogWatchLimiter) acquire(tenantID, sandboxID string) bool {
	l.mu.Lock()
	var warning *sync.Once
	var scope string
	switch {
	case l.bySandbox[sandboxID] >= maxProcessLogWatchesPerSandbox:
		warning, scope = &l.warnSandbox, "sandbox"
	case l.byTenant[tenantID] >= maxProcessLogWatchesPerTenant:
		warning, scope = &l.warnTenant, "tenant"
	case l.total >= maxProcessLogObservers:
		warning, scope = &l.warnGlobal, "gateway"
	default:
		if l.byTenant == nil {
			l.byTenant = make(map[string]int)
			l.bySandbox = make(map[string]int)
		}
		l.total++
		l.byTenant[tenantID]++
		l.bySandbox[sandboxID]++
	}
	l.mu.Unlock()
	if warning != nil {
		warning.Do(func() {
			logger.WithFields("scope", scope).Warn("sandbox log history process watch limit reached")
		})
		return false
	}
	return true
}

func (l *processLogWatchLimiter) release(tenantID, sandboxID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.total--
	l.byTenant[tenantID]--
	l.bySandbox[sandboxID]--
	if l.byTenant[tenantID] == 0 {
		delete(l.byTenant, tenantID)
	}
	if l.bySandbox[sandboxID] == 0 {
		delete(l.bySandbox, sandboxID)
	}
}

// RecordProcessSessionExec records the real command after the silent process
// runner completes. For sync commands, output is the log already read by the
// handler. A nil result means the launcher returned before the command completed.
func (m *SandboxManager) RecordProcessSessionExec(inst *Instance, command, commandPath, output string, start time.Time, result *ExecResult) {
	recorder := m.logHistory.Load()
	if recorder == nil || inst == nil || inst.Config.TenantID == "" {
		return
	}
	block := loghistory.ExecBlock{
		TenantID: inst.Config.TenantID, SandboxID: inst.ID, SessionID: inst.Config.SessionID,
		Start: start, Command: command,
	}
	if result != nil {
		block.ExitCode, block.TimedOut = result.ExitCode, result.TimedOut
		block.DurationMs = time.Since(start).Milliseconds()
		block.Stdout = boundedProcessHistoryOutput(output)
		recorder.RecordExec(block)
		return
	}

	if !m.processLogObservers.acquire(block.TenantID, block.SandboxID) {
		recorder.DropBlock()
		return
	}
	// Limit command memory retained while waiting for the detached process.
	block.Command = loghistory.RedactCommand(block.Command)
	active := m.processWatchTarget(inst)
	go func() {
		defer m.processLogObservers.release(block.TenantID, block.SandboxID)
		m.watchProcessSessionExit(recorder, block, commandPath, active)
	}()
}

func (m *SandboxManager) processWatchTarget(inst *Instance) func(context.Context) bool {
	m.mu.RLock()
	registered := m.instancesBySandbox[inst.ID] != nil
	generation := inst.BillingStartedAt
	m.mu.RUnlock()
	return func(ctx context.Context) bool {
		m.mu.RLock()
		current := m.instancesBySandbox[inst.ID]
		if current != nil || registered {
			active := current == inst && processWatchRunning(inst) && inst.BillingStartedAt.Equal(generation)
			m.mu.RUnlock()
			return active
		}
		m.mu.RUnlock()

		// A process request can resolve a running instance from Postgres
		// while the gateway is restoring its routing cache. Check that
		// exact allocation before touching its guest.
		if m.db == nil {
			return false
		}
		ctx, cancel := context.WithTimeout(ctx, processHistoryReadTimeout)
		defer cancel()
		var created time.Time
		var billingStarted sql.NullTime
		var containerID sql.NullString
		err := m.db.QueryRowContext(ctx, `
			SELECT created_at, billing_started_at, container_id
			FROM sandbox_instances
			WHERE id = $1 AND tenant_id = $2 AND destroyed_at IS NULL AND status = 'running'
				AND COALESCE(lifecycle_state, '') IN ('', 'running')`,
			inst.ID, inst.Config.TenantID).Scan(&created, &billingStarted, &containerID)
		return err == nil && created.Equal(inst.CreatedAt) && nullTimeValue(billingStarted).Equal(generation) &&
			containerID.String == inst.ContainerID && m.findInstanceBySandboxID(inst.ID) == nil
	}
}

func processWatchRunning(inst *Instance) bool {
	return inst.Status == StatusRunning && (inst.LifecycleState == "" || inst.LifecycleState == LifecycleRunning)
}

func (m *SandboxManager) watchProcessSessionExit(recorder *loghistory.Recorder, block loghistory.ExecBlock, commandPath string, active func(context.Context) bool) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	next := time.NewTimer(0)
	defer next.Stop()
	delay := 250 * time.Millisecond
	for {
		select {
		case <-ctx.Done():
			recorder.DropBlock()
			return
		case <-recorder.Done():
			return
		case <-next.C:
		}
		if !active(ctx) {
			recorder.DropBlock()
			return
		}
		raw, ok := m.readProcessHistoryFile(ctx, block.SandboxID, commandPath+".exit", 16)
		code, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 8)
		if ok && err == nil {
			if !active(ctx) {
				recorder.DropBlock()
				return
			}
			output, _ := m.readProcessHistoryFile(ctx, block.SandboxID, commandPath+".log", processHistoryReadLimit+1)
			if !active(ctx) {
				recorder.DropBlock()
				return
			}
			block.ExitCode = int(code)
			block.DurationMs = time.Since(block.Start).Milliseconds()
			block.Stdout = boundedProcessHistoryOutput(output)
			recorder.RecordExec(block)
			return
		}
		next.Reset(delay)
		delay = min(delay*2, 5*time.Second)
	}
}

func boundedProcessHistoryOutput(output string) string {
	if len(output) <= processHistoryReadLimit {
		return output
	}
	// Drop the partial line before the recorder redacts the output.
	// A truncated key could otherwise evade key-shape detection.
	end := strings.LastIndexByte(output[:processHistoryReadLimit], '\n') + 1
	return output[:end] + "[more output not kept]"
}

func (m *SandboxManager) readProcessHistoryFile(ctx context.Context, sandboxID, path string, size int) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, processHistoryReadTimeout)
	defer cancel()
	// Read at most size bytes from the guest, without generating another exec
	// event, a live log entry or user activity that extends the sandbox lease.
	res, err := m.backend.Exec(ctx, sandboxID, ExecRequest{
		Command: []string{"head", "-c", strconv.Itoa(size), "--", path},
		Timeout: processHistoryReadTimeout, SilentLog: true,
	})
	if err != nil || res == nil || res.ExitCode != 0 || res.TimedOut {
		return "", false
	}
	return res.Stdout[:min(size, len(res.Stdout))], true
}

// The event envelope carries the ids already resolved by the sandbox
// lifecycle, scheduler or webhook subsystem. Store the message alone.
func (m *SandboxManager) recordLifecycleHistory(sandboxID, sessionID, tenantID string, eventType EventType, message string, failed bool) {
	recorder := m.logHistory.Load()
	if recorder == nil {
		return
	}
	switch eventType {
	case EventError, EventSandboxError, EventGitCloneFail:
		failed = true
	case EventCreated, EventReady, EventSandboxStopped, EventSandboxRevived,
		EventSandboxTerminated, EventSandboxArchived, EventDestroyStart, EventDestroyed,
		EventGitCloneDeferred, EventGitCloneStart, EventGitClone,
		EventShellOpen, EventShellClose, EventPortExpose, EventPortUnexpose,
		EventCronTrigger, EventWebhookTrigger:
	default:
		return
	}
	recorder.RecordEvent(loghistory.Event{
		TenantID: tenantID, SandboxID: sandboxID, SessionID: sessionID,
		At: time.Now(), Type: string(eventType), Message: message, IsError: failed,
	})
}
