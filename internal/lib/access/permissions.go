// Package access defines the instance resource vocabulary for member roles.
// No action implies another: write does not imply read, and delete does not
// imply write. Roles list every action they grant. The UI may pre-check
// combinations, but the decision never infers them.
package access

import (
	"slices"
	"strings"
)

// Action is an independent permission on a resource.
type Action string

const (
	View   Action = "view"
	Read   Action = "read"
	Write  Action = "write"
	Delete Action = "delete"
)

// Resources lists the legacy key resources first, followed by member resources.
// This vocabulary does not change the separate API key vocabulary.
var Resources = []string{
	"models", "inference", "agents", "sandboxes", "memory", "functions",
	"workflows", "storage", "observability", "providers", "api_keys", "mcp",
	"telemetry", "a2a", "evals", "datasets", "prompts", "alerts", "issues",
	"annotations", "sites", "channels", "settings", "members", "bots",
}

// Valid reports whether permission names one resource and one independent action.
func Valid(permission string) bool {
	resource, action, ok := strings.Cut(permission, ".")
	if !ok || !slices.Contains(Resources, resource) {
		return false
	}
	switch Action(action) {
	case View, Read, Write, Delete:
		return true
	}
	return false
}
