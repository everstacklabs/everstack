package sandbox

import (
	"context"
	"encoding/json"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// EventType constants for sandbox lifecycle events.
type EventType string

const (
	EventCreated        EventType = "created"
	EventImagePull      EventType = "image.pull"
	EventContainerStart EventType = "container.start"
	EventReady          EventType = "ready"
	EventExecStart      EventType = "exec.start"
	EventExecDone       EventType = "exec.done"
	EventFileWrite      EventType = "file.write"
	EventFileRead       EventType = "file.read"
	EventShellOpen      EventType = "shell.open"
	EventShellClose     EventType = "shell.close"
	EventPortExpose     EventType = "port.expose"
	EventPortUnexpose   EventType = "port.unexpose"
	EventCronTrigger    EventType = "cron.trigger"
	EventWebhookTrigger EventType = "webhook.trigger"
	EventIdleWarning    EventType = "idle.warning"
	EventDestroyStart   EventType = "destroy.start"
	EventDestroyed      EventType = "destroyed"
	EventError          EventType = "error"

	// Git clone events (Phase 2)
	EventGitClone     EventType = "git.clone"
	EventGitCloneFail EventType = "git.clone.fail"

	// Lifecycle events (Phase 3)
	EventSandboxStopped    EventType = "sandbox.stopped"
	EventSandboxRevived    EventType = "sandbox.revived"
	EventSandboxTerminated EventType = "sandbox.terminated"

	// SSH events (Phase 4)
	EventSSHReady   EventType = "ssh.ready"
	EventSSHConnect EventType = "ssh.connect"
)

// SandboxEvent represents a single lifecycle event for a sandbox instance.
type SandboxEvent struct {
	ID         int64           `json:"id" db:"id"`
	SandboxID  string          `json:"sandbox_id" db:"sandbox_id"`
	SessionID  string          `json:"session_id" db:"session_id"`
	TenantID   string          `json:"tenant_id" db:"tenant_id"`
	EventType  EventType       `json:"event_type" db:"event_type"`
	Message    string          `json:"message" db:"message"`
	Metadata   json.RawMessage `json:"metadata" db:"metadata"`
	DurationMs *int64          `json:"duration_ms,omitempty" db:"duration_ms"`
	Error      string          `json:"error,omitempty" db:"error"`
	CreatedAt  time.Time       `json:"created_at" db:"created_at"`
}

// recordEvent inserts a lifecycle event into the sandbox_events table.
// Fire-and-forget: errors are logged at Debug level, never returned.
// Mirrors the persistInstance pattern.
func (m *SandboxManager) recordEvent(sandboxID, sessionID, tenantID string, eventType EventType, message string, metadata map[string]interface{}, durationMs *int64, errStr string) {
	if m.db == nil {
		return
	}

	var metadataJSON []byte
	if metadata != nil {
		metadataJSON, _ = json.Marshal(metadata)
	}
	if metadataJSON == nil {
		metadataJSON = []byte("{}")
	}

	const q = `
		INSERT INTO everstack.sandbox_events
			(sandbox_id, session_id, tenant_id, event_type, message, metadata, duration_ms, error)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, ''))`

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := m.db.ExecContext(ctx, q,
		sandboxID, sessionID, tenantID,
		string(eventType), message, metadataJSON,
		durationMs, errStr,
	); err != nil {
		logger.WithFields("sandbox_id", sandboxID, "event_type", string(eventType), "error", err.Error()).
			Debug("sandbox_manager: failed to record event")
	}
}

// RecordEvent is the exported wrapper for recording sandbox events.
// Used by subsystems (proxy, scheduler, webhook router) that hold a manager reference.
func (m *SandboxManager) RecordEvent(sandboxID, sessionID, tenantID string, eventType EventType, message string, metadata map[string]interface{}, durationMs *int64, errStr string) {
	go m.recordEvent(sandboxID, sessionID, tenantID, eventType, message, metadata, durationMs, errStr)
}
