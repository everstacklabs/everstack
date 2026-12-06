package sandbox

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
)

// SetLogHistoryRecorder installs the optional recorder during gateway startup.
func (m *SandboxManager) SetLogHistoryRecorder(recorder *loghistory.Recorder) {
	m.logHistory.Store(recorder)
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
	maxProcessLogObservers    = 32
	processHistoryReadLimit   = 256 << 10
	processHistoryReadTimeout = 2 * time.Second
)

// RecordProcessSessionExec records the real command after the silent process
// runner completes. inst is the server-owned instance verified by the handler.
// A nil result means the launcher returned before the command completed.
func (m *SandboxManager) RecordProcessSessionExec(ctx context.Context, inst *Instance, command, commandPath string, start time.Time, result *ExecResult) {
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
		m.captureProcessOutput(context.WithoutCancel(ctx), recorder, block, commandPath+".log")
		return
	}

	if m.processLogObservers.Add(1) > maxProcessLogObservers {
		m.processLogObservers.Add(-1)
		recorder.DropBlock()
		return
	}
	// Limit command memory retained while waiting for the detached process.
	block.Command = loghistory.RedactCommand(block.Command)
	go func() {
		defer m.processLogObservers.Add(-1)
		m.watchProcessSessionExit(recorder, block, commandPath)
	}()
}

func (m *SandboxManager) watchProcessSessionExit(recorder *loghistory.Recorder, block loghistory.ExecBlock, commandPath string) {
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
		raw, ok := m.readProcessHistoryFile(ctx, block.SandboxID, commandPath+".exit", 16)
		code, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 8)
		if ok && err == nil {
			block.ExitCode = int(code)
			block.DurationMs = time.Since(block.Start).Milliseconds()
			m.captureProcessOutput(ctx, recorder, block, commandPath+".log")
			return
		}
		next.Reset(delay)
		delay = min(delay*2, 5*time.Second)
	}
}

func (m *SandboxManager) captureProcessOutput(ctx context.Context, recorder *loghistory.Recorder, block loghistory.ExecBlock, path string) {
	block.Stdout, _ = m.readProcessHistoryFile(ctx, block.SandboxID, path, processHistoryReadLimit+1)
	if len(block.Stdout) > processHistoryReadLimit {
		// Drop the partial line before the recorder redacts the output.
		// A truncated key could otherwise evade key-shape detection.
		end := strings.LastIndexByte(block.Stdout[:processHistoryReadLimit], '\n') + 1
		block.Stdout = block.Stdout[:end] + "[more output not kept]"
	}
	recorder.RecordExec(block)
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
