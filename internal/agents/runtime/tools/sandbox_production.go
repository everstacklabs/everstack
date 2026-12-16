package tools

import (
	"context"

	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

func (c *SandboxSessionContext) checkTarget(ctx context.Context) error {
	return c.checkTargetAt(ctx, "")
}

func (c *SandboxSessionContext) checkTargetAt(ctx context.Context, sandboxID string) error {
	if c == nil || !c.Manager.ProductionEnabled(c.TenantID) {
		return nil
	}
	linked := c.LinkedSessionID
	if linked == "" {
		linked = c.Config.LinkedSessionID
	}
	return c.Manager.CheckAgentTarget(ctx, c.TenantID, sandbox.AgentTarget{
		SandboxID: sandboxID, SessionID: c.SessionID, AgentID: c.AgentID, LinkedSessionID: linked,
	})
}

// Some tools work on an existing session without calling ensureSandbox,
// including template changes and Git. Check every invocation so a
// long-running turn cannot retain access granted before placement.
type checkedSandboxTool struct {
	SyntheticToolHandler
	session *SandboxSessionContext
}

func (t checkedSandboxTool) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	if err := t.session.checkTarget(ctx); err != nil {
		return "", err
	}
	return t.SyntheticToolHandler.Execute(sandbox.WithAgentSandbox(ctx), args)
}

func (t checkedSandboxTool) GetPortURLs() []string { return t.session.GetPortURLs() }

func (t checkedSandboxTool) wireEmitter(emitter *agentrt.Emitter) { t.session.Emitter = emitter }
