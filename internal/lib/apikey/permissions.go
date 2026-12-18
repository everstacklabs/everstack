package apikey

import (
	"fmt"
	"slices"
	"strings"
)

// Permission policies share the existing capability envelope with bot surfaces.
// The marker distinguishes ordinary scoped keys from bot-owned keys. The stored
// bot: hash prefix deliberately makes old, scope-unaware builds deny these keys:
// none of the api:* entries match an old bot surface. Nil remains legacy All.
const (
	ReadOnlyPolicy   = "api:read_only"
	RestrictedPolicy = "api:restricted"
)

var PermissionResources = []string{
	"models", "inference", "agents", "sandboxes", "memory", "functions", "workflows",
	"storage", "observability", "providers", "api_keys", "mcp", "telemetry", "a2a",
	"eval_checks", "evals", "annotations",
}

// Adding a sensitive read to the scope vocabulary must not expand the
// Read Only preset on keys that are already in circulation.
func optInRead(resource string) bool {
	return resource == "evals" || resource == "annotations"
}

func IsPermissionPolicy(capabilities []string) bool {
	return slices.Contains(capabilities, ReadOnlyPolicy) || slices.Contains(capabilities, RestrictedPolicy)
}
func IsBotKey(capabilities []string) bool {
	return capabilities != nil && !IsPermissionPolicy(capabilities)
}

func ValidPermission(scope string) bool {
	resource, action, ok := strings.Cut(scope, ".")
	if !ok || !slices.Contains(PermissionResources, resource) {
		return false
	}
	if resource == "models" || resource == "api_keys" || optInRead(resource) {
		return action == "read"
	}
	if resource == "inference" || resource == "a2a" || resource == "telemetry" || resource == "eval_checks" {
		return action == "write"
	}
	return action == "read" || action == "write"
}

// PermissionCapabilities validates public permissions and constructs the private
// authentication envelope. Write grants do not implicitly grant read access.
func PermissionCapabilities(mode string, scopes []string) ([]string, error) {
	switch mode {
	case "all":
		if len(scopes) != 0 {
			return nil, fmt.Errorf("All permissions cannot have individual scopes")
		}
		return nil, nil
	case "read_only":
		if len(scopes) != 0 {
			return nil, fmt.Errorf("Read Only cannot have individual scopes")
		}
		return []string{ReadOnlyPolicy}, nil
	case "restricted":
		out := []string{RestrictedPolicy}
		for _, scope := range scopes {
			if !ValidPermission(scope) {
				return nil, fmt.Errorf("unknown API key permission %q", scope)
			}
			if !slices.Contains(out, "api:"+scope) {
				out = append(out, "api:"+scope)
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("unknown API key permission mode")
}

func PermissionDescription(capabilities []string) (string, []string) {
	if capabilities == nil {
		return "all", nil
	}
	if slices.Contains(capabilities, ReadOnlyPolicy) {
		return "read_only", nil
	}
	scopes := []string{}
	for _, c := range capabilities {
		if scope := strings.TrimPrefix(c, "api:"); ValidPermission(scope) {
			scopes = append(scopes, scope)
		}
	}
	return "restricted", scopes
}

func Permits(capabilities []string, scope string) bool {
	if capabilities == nil {
		return true
	}
	if !IsPermissionPolicy(capabilities) || !ValidPermission(scope) {
		return false
	}
	if slices.Contains(capabilities, ReadOnlyPolicy) {
		resource, read := strings.CutSuffix(scope, ".read")
		return read && !optInRead(resource)
	}
	return slices.Contains(capabilities, "api:"+scope)
}

func ValidateCapabilities(capabilities []string) error {
	if IsPermissionPolicy(capabilities) {
		mode, scopes := PermissionDescription(capabilities)
		canonical, err := PermissionCapabilities(mode, scopes)
		if err != nil || !slices.Equal(canonical, capabilities) {
			return fmt.Errorf("invalid API key permissions")
		}
		return nil
	}
	for _, c := range capabilities {
		if !ValidSurface(Surface(c)) {
			return fmt.Errorf("invalid surface")
		}
	}
	return nil
}
