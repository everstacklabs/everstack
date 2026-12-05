package tools

import (
	"context"
	"errors"
	"testing"

	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

type testSyntheticHandler struct {
	name string
}

func (h *testSyntheticHandler) Name() string { return h.name }
func (h *testSyntheticHandler) Definition() gw.ToolDefinition {
	return gw.ToolDefinition{
		Type: "function",
		Function: gw.ToolFunctionDef{
			Name:        h.name,
			Description: "test handler",
		},
	}
}
func (h *testSyntheticHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	return "ok", nil
}

type testFailingSyntheticHandler struct {
	name string
}

func (h *testFailingSyntheticHandler) Name() string { return h.name }
func (h *testFailingSyntheticHandler) Definition() gw.ToolDefinition {
	return gw.ToolDefinition{
		Type: "function",
		Function: gw.ToolFunctionDef{
			Name:        h.name,
			Description: "failing test handler",
		},
	}
}
func (h *testFailingSyntheticHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	return "", errors.New("boom")
}

func TestBuildToolDefinitionsFiltersSyntheticToolsByAllowedNames(t *testing.T) {
	t.Parallel()

	ti := NewToolInterceptor(nil)
	ti.RegisterHandler(&testSyntheticHandler{name: "sandbox_shell"})
	ti.RegisterHandler(&testSyntheticHandler{name: "sandbox_expose_port"})

	defs, err := ti.BuildToolDefinitions(context.Background(), "tenant-1", []string{"sandbox_shell"})
	if err != nil {
		t.Fatalf("BuildToolDefinitions returned error: %v", err)
	}
	if len(defs) != 1 {
		t.Fatalf("expected 1 definition, got %d", len(defs))
	}
	if defs[0].Function.Name != "sandbox_shell" {
		t.Fatalf("expected sandbox_shell, got %s", defs[0].Function.Name)
	}
}

func TestBuildToolDefinitionsIncludesAllSyntheticToolsWhenAllowlistEmpty(t *testing.T) {
	t.Parallel()

	ti := NewToolInterceptor(nil)
	ti.RegisterHandler(&testSyntheticHandler{name: "sandbox_shell"})
	ti.RegisterHandler(&testSyntheticHandler{name: "sandbox_expose_port"})

	defs, err := ti.BuildToolDefinitions(context.Background(), "tenant-1", nil)
	if err != nil {
		t.Fatalf("BuildToolDefinitions returned error: %v", err)
	}
	if len(defs) != 2 {
		t.Fatalf("expected 2 definitions, got %d", len(defs))
	}
}

func TestExecuteSyntheticToolPropagatesHandlerError(t *testing.T) {
	t.Parallel()

	ti := NewToolInterceptor(nil)
	ti.RegisterHandler(&testFailingSyntheticHandler{name: "sandbox_shell"})

	_, err := ti.ExecuteSyntheticTool(context.Background(), "sandbox_shell", `{}`)
	if err == nil {
		t.Fatalf("expected error, got nil")
	}
	if err.Error() != "boom" {
		t.Fatalf("expected propagated error 'boom', got %q", err.Error())
	}
}

func TestToolInterceptorRequiresExplicitApprovalToolOptIn(t *testing.T) {
	t.Parallel()

	for _, name := range agentrt.BuiltinApprovalTools {
		name := name
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			blocked := NewToolInterceptor(nil)
			blocked.RegisterHandler(&testSyntheticHandler{name: name})
			if blocked.IsSyntheticTool(name) {
				t.Fatalf("%s registered without AllowApprovalTools", name)
			}
			blocked.RegisterAlwaysInclude(&testSyntheticHandler{name: name})
			if blocked.IsSyntheticTool(name) {
				t.Fatalf("%s registered as always-include without AllowApprovalTools", name)
			}
			if _, ok := blocked.AlwaysInclude[name]; ok {
				t.Fatalf("%s entered always-include set without AllowApprovalTools", name)
			}

			allowed := NewToolInterceptor(nil).AllowApprovalTools()
			allowed.RegisterHandler(&testSyntheticHandler{name: name})
			if !allowed.IsSyntheticTool(name) {
				t.Fatalf("%s did not register after AllowApprovalTools", name)
			}
		})
	}
}

func TestChildToolListCannotIncludeBuiltinApprovalTools(t *testing.T) {
	t.Parallel()

	childTools := withoutBuiltinApprovalTools(append(
		[]string{"sandbox_shell"},
		agentrt.BuiltinApprovalTools...,
	))

	if len(childTools) != 1 || childTools[0] != "sandbox_shell" {
		t.Fatalf("child tools = %v, want only sandbox_shell", childTools)
	}
	for _, name := range childTools {
		if agentrt.IsBuiltinApprovalTool(name) {
			t.Fatalf("child tool list retained built-in approval tool %q", name)
		}
	}
}
