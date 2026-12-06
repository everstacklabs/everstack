package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestCodingAgentCatalogIsWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, a := range CodingAgentCatalog {
		if a.ID == "" || a.Name == "" || a.Command == "" || a.LoginHint == "" {
			t.Fatalf("agent %+v is missing a required field", a)
		}
		if a.ID != strings.ToLower(a.ID) {
			t.Fatalf("agent id %q must be lowercase", a.ID)
		}
		if seen[a.ID] {
			t.Fatalf("duplicate agent id %q", a.ID)
		}
		seen[a.ID] = true
		// The guest shell hook only runs bare command names.
		if strings.ContainsAny(a.Command, "/ \t\n;&|$`'\"") {
			t.Fatalf("agent %q command %q must be a bare binary name", a.ID, a.Command)
		}
	}
	for _, id := range []string{"claude", "codex", "opencode", "pi", "cursor", "kilo", "droid", "gemini", "amp"} {
		if !seen[id] {
			t.Fatalf("catalog is missing %q", id)
		}
	}
}

func TestGetCodingAgentNormalizesID(t *testing.T) {
	if a := GetCodingAgent("  Claude "); a == nil || a.ID != "claude" {
		t.Fatalf("GetCodingAgent(\"  Claude \") = %+v, want claude", a)
	}
	if GetCodingAgent("rm -rf /") != nil {
		t.Fatal("unknown agent resolved")
	}
	if GetCodingAgent("") != nil {
		t.Fatal("empty id resolved")
	}
}

func TestListCodingAgentsReturnsCopy(t *testing.T) {
	list := ListCodingAgents()
	list[0].Command = "tampered"
	if CodingAgentCatalog[0].Command == "tampered" {
		t.Fatal("ListCodingAgents exposed the catalog backing array")
	}
}

func TestInstanceConfigPersistsCodingAgent(t *testing.T) {
	raw, err := json.Marshal(InstanceConfig{CodingAgent: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	var back InstanceConfig
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.CodingAgent != "codex" {
		t.Fatalf("round trip lost coding_agent: %s", raw)
	}
	raw, _ = json.Marshal(InstanceConfig{})
	if strings.Contains(string(raw), "coding_agent") {
		t.Fatalf("empty coding_agent should be omitted: %s", raw)
	}
}

type codingAgentWriteBackend struct {
	openAIDestroyBackend
	paths    []string
	contents []string
	err      error
}

func (b *codingAgentWriteBackend) WriteFile(_ context.Context, _ string, path string, content []byte) error {
	b.paths = append(b.paths, path)
	b.contents = append(b.contents, string(content))
	return b.err
}

func TestPrimeCodingAgentWritesLaunchFile(t *testing.T) {
	backend := &codingAgentWriteBackend{}
	m := &SandboxManager{backend: backend}
	m.primeCodingAgent(context.Background(), &Instance{ID: "sbx_1", Config: InstanceConfig{CodingAgent: "cursor"}})

	if len(backend.paths) != 1 || backend.paths[0] != CodingAgentLaunchPath {
		t.Fatalf("writes = %v, want one write to %s", backend.paths, CodingAgentLaunchPath)
	}
	if backend.contents[0] != "cursor-agent\n" {
		t.Fatalf("content = %q, want the agent's command", backend.contents[0])
	}
}

func TestPrimeCodingAgentSkipsUnsetAndUnknown(t *testing.T) {
	backend := &codingAgentWriteBackend{}
	m := &SandboxManager{backend: backend}
	m.primeCodingAgent(context.Background(), &Instance{ID: "sbx_1"})
	m.primeCodingAgent(context.Background(), &Instance{ID: "sbx_2", Config: InstanceConfig{CodingAgent: "not-an-agent"}})
	m.primeCodingAgent(context.Background(), nil)
	if len(backend.paths) != 0 {
		t.Fatalf("unexpected writes: %v", backend.paths)
	}
}

func TestPrimeCodingAgentSwallowsWriteErrors(t *testing.T) {
	backend := &codingAgentWriteBackend{err: errors.New("guest unreachable")}
	m := &SandboxManager{backend: backend}
	// Must not panic or propagate: the shell opens without the agent.
	m.primeCodingAgent(context.Background(), &Instance{ID: "sbx_1", Config: InstanceConfig{CodingAgent: "claude"}})
	if len(backend.paths) != 1 {
		t.Fatalf("expected one attempted write, got %v", backend.paths)
	}
}
