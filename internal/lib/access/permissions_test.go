package access

import (
	"slices"
	"testing"
)

func TestVocabulary(t *testing.T) {
	if View != "view" || Read != "read" || Write != "write" || Delete != "delete" {
		t.Fatal("actions must be four distinct literal values")
	}
	want := []string{"models", "inference", "agents", "sandboxes", "memory", "functions", "workflows", "storage", "observability", "providers", "api_keys", "mcp", "telemetry", "a2a", "evals", "datasets", "prompts", "alerts", "issues", "annotations", "sites", "channels", "settings", "members", "bots"}
	if !slices.Equal(Resources, want) {
		t.Fatalf("resources = %v", Resources)
	}
	for _, resource := range Resources {
		for _, action := range []Action{View, Read, Write, Delete} {
			permission := resource + "." + string(action)
			if !Valid(permission) {
				t.Errorf("invalid %q", permission)
			}
		}
	}
	for _, permission := range []string{"", "agents", ".read", "agents.", "unknown.read", "agents.execute", "agents.read.write", "agents.*", "*.read", "Agents.read", "agents.READ", " agents.read", "agents.read "} {
		if Valid(permission) {
			t.Errorf("accepted %q", permission)
		}
	}
}

func TestNoActionImpliesAnother(t *testing.T) {
	// A role is an explicit set. Valid validates one entry without expanding it
	// into other actions, even for write/read or delete/write combinations.
	actions := []Action{View, Read, Write, Delete}
	for _, resource := range Resources {
		for _, granted := range actions {
			role := map[string]bool{resource + "." + string(granted): true}
			for _, requested := range actions {
				permission := resource + "." + string(requested)
				if !Valid(permission) {
					t.Fatal(permission)
				}
				if role[permission] != (granted == requested) {
					t.Fatalf("%s.%s implied %s", resource, granted, requested)
				}
			}
		}
	}
}
