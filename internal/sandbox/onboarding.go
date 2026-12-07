package sandbox

import "context"

type agentSandboxKey struct{}

// WithAgentSandbox identifies an agent tool's provisioning request for onboarding.
func WithAgentSandbox(ctx context.Context) context.Context {
	return context.WithValue(ctx, agentSandboxKey{}, true)
}

func isUserSandbox(inst *Instance) bool {
	return inst != nil && inst.AgentID == "" && inst.Config.AgentID == "" && !inst.Config.AgentSession
}
