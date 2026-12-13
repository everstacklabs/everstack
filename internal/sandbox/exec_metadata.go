package sandbox

import (
	"errors"
	"strings"
)

// SetCloudAuditMetadata records shell connection metadata and limits exec event and span content.
// Customer-scoped execution history is handled by the history recorder.
func (m *SandboxManager) SetCloudAuditMetadata(enabled bool) { m.cloudAuditMetadata.Store(enabled) }

func (m *SandboxManager) execTelemetryCommand(command []string) string {
	if m.cloudAuditMetadata.Load() {
		return execProgramName(command)
	}
	return strings.Join(command, " ")
}

func execProgramName(command []string) string {
	if len(command) == 0 || strings.ContainsAny(command[0], " \n\r\t") {
		return "exec"
	}
	name := sandboxExecOp(command)
	if len(name) > 128 || strings.Trim(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._+-") != "" {
		return "exec"
	}
	return name
}

func (m *SandboxManager) execTelemetryError(err error) error {
	if m.cloudAuditMetadata.Load() {
		return errors.New("sandbox execution failed")
	}
	return err
}
