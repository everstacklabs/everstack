package agents

import (
	"fmt"
	"strings"
)

// agentRunError turns a runtime error from a turn into something the user
// can act on. The most common first-run failure is a model the organization
// cannot route yet (no provider key configured), which the runtime reports
// as a bare "model not found".
func agentRunError(model, message string) error {
	if isModelUnavailable(message) {
		if model == "" {
			model = "the agent's model"
		}
		return fmt.Errorf(`agent error: %s

%s is not available to this organization yet. Either:
  - add a provider API key for it in the dashboard (Providers), or
  - set "model:" in agent.yaml to a model you have enabled, then run `+"`evs deploy`"+` again`, message, model)
	}
	return fmt.Errorf("agent error: %s", message)
}

func isModelUnavailable(message string) bool {
	m := strings.ToLower(message)
	return strings.Contains(m, "model not found") || strings.Contains(m, "no provider found for model")
}
