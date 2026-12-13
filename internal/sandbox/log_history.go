package sandbox

import (
	"context"
	"database/sql"
	"encoding/base64"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"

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

// ObserveExec runs a gateway follower's read without recording an exec or
// touching activity. The expected tenant comes from the follower's scoped lookup.
func (m *SandboxManager) ObserveExec(ctx context.Context, tenantID, sandboxID string, req ExecRequest) (*ExecResult, error) {
	inst := m.historyInstance(ctx, tenantID, sandboxID)
	if inst == nil {
		return nil, ErrSandboxNotRunning
	}
	active := m.processWatchTarget(inst)
	if !active(ctx) {
		return nil, ErrSandboxNotRunning
	}
	req.SilentLog = true
	result, err := m.backend.Exec(ctx, sandboxID, req)
	if err == nil && !active(ctx) {
		return nil, ErrSandboxNotRunning
	}
	return result, err
}

// RecordSandboxLines records a follower's batch using the sandbox's own scope
// and redacts any configured environment values before the batch is queued.
func (m *SandboxManager) RecordSandboxLines(ctx context.Context, tenantID, sandboxID string, batch loghistory.LineBatch) {
	recorder := m.logHistory.Load()
	if recorder == nil || len(batch.Lines) == 0 {
		return
	}
	inst := m.historyInstance(ctx, tenantID, sandboxID)
	if inst == nil {
		recorder.DropBlock()
		return
	}
	batch.TenantID, batch.SandboxID, batch.SessionID = inst.Config.TenantID, inst.ID, inst.Config.SessionID
	redact := loghistory.EnvironmentRedactor(inst.Config.EnvVars)
	for i := range batch.Lines {
		batch.Lines[i].Text = redact(batch.Lines[i].Text)
	}
	recorder.RecordLines(batch)
}

func (m *SandboxManager) historyInstance(ctx context.Context, tenantID, sandboxID string) *Instance {
	if tenantID == "" || sandboxID == "" {
		return nil
	}
	inst := m.findInstanceBySandboxID(sandboxID)
	if inst == nil {
		inst, _ = m.LookupInstanceByIDFromDBScoped(ctx, sandboxID, tenantID)
	}
	if inst == nil || inst.ID != sandboxID || inst.Config.TenantID != tenantID {
		return nil
	}
	return inst
}

func (m *SandboxManager) recordExecHistory(inst *Instance, req ExecRequest, command string, start time.Time, durationMs int64, result *ExecResult, err error) {
	recorder := m.logHistory.Load()
	if recorder == nil || req.SilentLog {
		return
	}
	block := execHistoryBlock(inst, req, command, start, durationMs, result, err)
	if req.HistorySource == loghistory.SourceAutomation {
		redact := loghistory.EnvironmentRedactor(inst.Config.EnvVars, req.Env)
		block.Command, block.Stdout, block.Stderr = redact(block.Command), redact(block.Stdout), redact(block.Stderr)
	}
	recorder.RecordExec(block)
}

// execHistoryBlock takes the tenant, sandbox and session from the manager's
// instance record and the attribution from the gateway-built request.
func execHistoryBlock(inst *Instance, req ExecRequest, command string, start time.Time, durationMs int64, result *ExecResult, err error) loghistory.ExecBlock {
	if req.HistoryLabel != "" {
		command = "[" + req.HistoryLabel + "] " + command
	}
	block := loghistory.ExecBlock{
		TenantID: inst.Config.TenantID, SandboxID: inst.ID, SessionID: inst.Config.SessionID,
		Start: start, Command: command, DurationMs: durationMs, Failed: err != nil || result == nil,
		Source: req.HistorySource,
	}
	if result != nil && err == nil {
		block.Stdout = completeExecOutput(result.Stdout, result.StdoutTruncated)
		block.Stderr = completeExecOutput(result.Stderr, result.StderrTruncated)
		block.ExitCode, block.TimedOut = result.ExitCode, result.TimedOut
	}
	return block
}

// A partial line can contain a secret prefix that the redactor cannot match.
func completeExecOutput(output string, truncated bool) string {
	if !truncated {
		return output
	}
	end := strings.LastIndexByte(output, '\n') + 1
	return output[:end] + "[more output not kept]"
}

// AutomationLabel names a cron or webhook run in history. The name is the
// user's, so it is cut and stripped of brackets and control characters: the
// console reads the label back out of the command column.
func AutomationLabel(kind, name string) string {
	var b strings.Builder
	n := 0
	for _, r := range strings.TrimSpace(name) {
		if n == 64 {
			break
		}
		switch {
		case r == '[' || r == ']':
			continue
		case unicode.IsControl(r):
			r = ' '
		}
		b.WriteRune(r)
		n++
	}
	label := strings.TrimSpace(b.String())
	if label == "" {
		return kind
	}
	return kind + " " + label
}

// automationRequest attributes an exec to a cron or webhook.
func automationRequest(req ExecRequest, tenantID, kind, name string) ExecRequest {
	req.automationTenant = tenantID
	req.HistorySource = loghistory.SourceAutomation
	req.HistoryLabel = AutomationLabel(kind, loghistory.RedactString(name))
	return req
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

// RecordProcessSessionExec records a completed command when a live watch
// could not be admitted. Its output is the same log the handler already read.
func (m *SandboxManager) RecordProcessSessionExec(inst *Instance, command, output string, start time.Time, env map[string]string, result *ExecResult) {
	recorder := m.logHistory.Load()
	if recorder == nil || inst == nil || inst.Config.TenantID == "" || result == nil {
		return
	}
	redact := loghistory.EnvironmentRedactor(inst.Config.EnvVars, env)
	recorder.RecordExec(loghistory.ExecBlock{
		TenantID: inst.Config.TenantID, SandboxID: inst.ID, SessionID: inst.Config.SessionID,
		Start: start, Command: redact(command), Stdout: boundedProcessHistoryOutput(redact(output)),
		Source: loghistory.SourceProcess, DurationMs: time.Since(start).Milliseconds(),
		ExitCode: result.ExitCode, TimedOut: result.TimedOut,
	})
}

// WatchProcessSessionExec follows the command log until its exit file appears.
// Synchronous callers pass a buffered result channel to complete the watch even
// if the command timed out before writing the exit file.
func (m *SandboxManager) WatchProcessSessionExec(inst *Instance, command, commandPath string, start time.Time, env map[string]string, completed <-chan *ExecResult) bool {
	recorder := m.logHistory.Load()
	if recorder == nil || inst == nil || inst.Config.TenantID == "" {
		return false
	}
	if !m.processLogObservers.acquire(inst.Config.TenantID, inst.ID) {
		if completed == nil {
			recorder.DropBlock()
		}
		return false
	}
	redact := loghistory.EnvironmentRedactor(inst.Config.EnvVars, env)
	block := loghistory.ExecBlock{
		TenantID: inst.Config.TenantID, SandboxID: inst.ID, SessionID: inst.Config.SessionID,
		Start: start, Command: loghistory.RedactCommand(redact(command)),
	}
	active := m.processWatchTarget(inst)
	go func() {
		defer m.processLogObservers.release(block.TenantID, block.SandboxID)
		m.watchProcessSessionExit(recorder, block, commandPath, active, redact, completed)
	}()
	return true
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

// watchProcessSessionExit records a process session while it runs:
// each poll reads the exit marker and the log bytes written since the last
// poll in one silent guest command, and new whole lines go to history as
// parts of one block. The final part carries the exit row.
func (m *SandboxManager) watchProcessSessionExit(recorder *loghistory.Recorder, block loghistory.ExecBlock, commandPath string, active func(context.Context) bool, redactEnv func(string) string, completed <-chan *ExecResult) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	next := time.NewTimer(0)
	defer next.Stop()
	delay := processPollFast
	reader := &processLogReader{redactEnv: redactEnv}
	parts := processParts{recorder: recorder, block: block, id: uuid.NewString()}
	for {
		var result *ExecResult
		finished := false
		select {
		case <-ctx.Done():
			recorder.DropBlock()
			return
		case <-recorder.Done():
			return
		case <-next.C:
		case result = <-completed:
			finished = true
		}
		if !active(ctx) {
			recorder.DropBlock()
			return
		}
		raw, chunk, ok := m.pollProcessSession(ctx, block.SandboxID, commandPath, reader)
		if !ok && !finished {
			next.Reset(delay)
			delay = min(delay*2, processPollIdle)
			continue
		}
		if !active(ctx) {
			recorder.DropBlock()
			return
		}
		out := reader.feed(chunk)
		code, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 8)
		if !finished && (completed != nil || err != nil) {
			parts.write(out, false)
			// Poll again soon while output flows, so Live stays close.
			if len(chunk) == processLogChunk {
				delay = processPollFast
			} else if len(chunk) > 0 {
				delay = processPollBusy
			} else {
				delay = min(delay*2, processPollIdle)
			}
			next.Reset(delay)
			continue
		}
		// The command has exited and its log is closed: read what is left.
		for more := len(chunk) == processLogChunk; more && !reader.done(); {
			if !active(ctx) {
				recorder.DropBlock()
				return
			}
			rest, ok := m.readProcessLogChunk(ctx, block.SandboxID, commandPath+".log", reader.offset, processLogChunk)
			if !ok {
				break
			}
			out += reader.feed(rest)
			more = len(rest) == processLogChunk
		}
		out += reader.finish()
		if !active(ctx) {
			recorder.DropBlock()
			return
		}
		if !finished {
			result = &ExecResult{ExitCode: int(code)}
		}
		parts.block.Failed = result == nil
		if result != nil {
			parts.block.ExitCode, parts.block.TimedOut = result.ExitCode, result.TimedOut
		}
		parts.write(out, true)
		return
	}
}

// Poll intervals for process watches. Variables so tests can shorten them.
var (
	processPollFast = 250 * time.Millisecond
	processPollBusy = time.Second
	processPollIdle = 5 * time.Second
)

// processParts writes one process session as parts of one history block.
type processParts struct {
	recorder *loghistory.Recorder
	block    loghistory.ExecBlock
	id       string
	next     uint32
}

func (p *processParts) write(out string, final bool) {
	if !final && ((out == "" && p.next > 0) || p.next >= loghistory.MaxBlockParts-1) {
		return
	}
	b := p.block
	b.Source = loghistory.SourceProcess
	b.Part = &loghistory.BlockPart{BlockID: p.id, Index: p.next, Final: final}
	if p.next > 0 {
		b.Start = time.Now()
	}
	b.Stdout = out
	if final {
		b.DurationMs = time.Since(p.block.Start).Milliseconds()
	}
	p.next = min(p.next+1, loghistory.MaxBlockParts-1)
	p.recorder.RecordExec(b)
}

// processPollScript prints the exit marker, a newline, then up to $4 bytes
// of the log from byte $2 (1-based), base64 encoded so a read that ends in
// the middle of a character still crosses the agent's string fields. Paths
// and numbers are positional arguments, never part of the script text.
const processPollScript = `printf '%s\n' "$(head -c 16 -- "$1" 2>/dev/null)"
if [ "$4" -gt 0 ]; then tail -c +"$2" -- "$3" 2>/dev/null | head -c "$4" | base64 -w0; fi`

func (m *SandboxManager) pollProcessSession(ctx context.Context, sandboxID, commandPath string, reader *processLogReader) (string, []byte, bool) {
	size := processLogChunk
	if reader.done() {
		size = 0
	}
	out, ok := m.quietGuestRead(ctx, sandboxID, "sh", "-c", processPollScript, "sh",
		commandPath+".exit", strconv.FormatInt(reader.offset+1, 10), commandPath+".log", strconv.Itoa(size))
	if !ok {
		return "", nil, false
	}
	raw, encoded, _ := strings.Cut(out, "\n")
	chunk, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil || len(chunk) > size {
		return "", nil, false
	}
	return raw, chunk, true
}

const processChunkScript = `tail -c +"$1" -- "$2" 2>/dev/null | head -c "$3" | base64 -w0`

func (m *SandboxManager) readProcessLogChunk(ctx context.Context, sandboxID, path string, offset int64, size int) ([]byte, bool) {
	out, ok := m.quietGuestRead(ctx, sandboxID, "sh", "-c", processChunkScript, "sh", strconv.FormatInt(offset+1, 10), path, strconv.Itoa(size))
	if !ok {
		return nil, false
	}
	chunk, err := base64.StdEncoding.DecodeString(strings.TrimSpace(out))
	if err != nil || len(chunk) > size {
		return nil, false
	}
	return chunk, true
}

// quietGuestRead runs a read-only command without a live log entry, an exec
// event or user activity that extends the sandbox lease.
func (m *SandboxManager) quietGuestRead(ctx context.Context, sandboxID string, command ...string) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, processHistoryReadTimeout)
	defer cancel()
	res, err := m.backend.Exec(ctx, sandboxID, ExecRequest{Command: command, Timeout: processHistoryReadTimeout, SilentLog: true})
	if err != nil || res == nil || res.ExitCode != 0 || res.TimedOut {
		return "", false
	}
	return res.Stdout, true
}

func boundedProcessHistoryOutput(output string) string {
	if len(output) <= processHistoryReadLimit {
		return output
	}
	return completeExecOutput(output[:processHistoryReadLimit], true)
}

// The event envelope carries the ids already resolved by the sandbox
// lifecycle, scheduler or webhook subsystem. Store the message alone.
func (m *SandboxManager) recordLifecycleHistory(sandboxID, sessionID, tenantID string, eventType EventType, message string, failed bool) {
	recorder := m.logHistory.Load()
	if recorder == nil {
		return
	}
	source := loghistory.SourceLifecycle
	switch eventType {
	case EventCronTrigger, EventWebhookTrigger:
		source = loghistory.SourceAutomation
	case EventError, EventSandboxError, EventGitCloneFail:
		failed = true
	case EventCreated, EventReady, EventSandboxStopped, EventSandboxRevived,
		EventSandboxTerminated, EventSandboxArchived, EventDestroyStart, EventDestroyed,
		EventGitCloneDeferred, EventGitCloneStart, EventGitClone,
		EventShellOpen, EventShellClose, EventPortExpose, EventPortUnexpose:
	default:
		return
	}
	recorder.RecordEvent(loghistory.Event{
		TenantID: tenantID, SandboxID: sandboxID, SessionID: sessionID,
		At: time.Now(), Type: string(eventType), Message: message, IsError: failed, Source: source,
	})
}

// ReleaseOutputRedactor matches the environment-value scrubbing used by
// sandbox history. Output from an instance that disappeared is discarded.
func (m *SandboxManager) ReleaseOutputRedactor(ctx context.Context, tenantID, sandboxID string) func(string) string {
	inst := m.historyInstance(ctx, tenantID, sandboxID)
	if inst == nil {
		return func(string) string { return "" }
	}
	return loghistory.EnvironmentRedactor(inst.Config.EnvVars)
}
