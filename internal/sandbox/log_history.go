package sandbox

import (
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
