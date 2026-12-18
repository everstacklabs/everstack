package sandbox

import "context"

type agentSandboxKey struct{}

// WithAgentSandbox marks agent-initiated provisioning and guest operations.
func WithAgentSandbox(ctx context.Context) context.Context {
	return context.WithValue(ctx, agentSandboxKey{}, true)
}

// IsAgentSandbox reports work that must not inherit the initiating user's privileges.
func IsAgentSandbox(ctx context.Context) bool {
	return ctx.Value(agentSandboxKey{}) == true
}

func isUserSandbox(inst *Instance) bool {
	return inst != nil && inst.AgentID == "" && inst.Config.AgentID == "" && !inst.Config.AgentSession
}
