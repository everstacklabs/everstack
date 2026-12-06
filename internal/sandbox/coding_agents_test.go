package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"io"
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
	t.Setenv(CodingAgentsEnvVar, "1")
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
	t.Setenv(CodingAgentsEnvVar, "1")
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
	t.Setenv(CodingAgentsEnvVar, "1")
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
	t.Setenv(CodingAgentsEnvVar, "1")
	backend := &codingAgentWriteBackend{err: errors.New("guest unreachable")}
	m := &SandboxManager{backend: backend}
	// Must not panic or propagate: the shell opens without the agent.
	m.primeCodingAgent(context.Background(), &Instance{ID: "sbx_1", Config: InstanceConfig{CodingAgent: "claude"}})
	if len(backend.paths) != 1 {
		t.Fatalf("expected one attempted write, got %v", backend.paths)
	}
}

type nopConn struct{}

func (nopConn) Read([]byte) (int, error)    { return 0, io.EOF }
func (nopConn) Write(p []byte) (int, error) { return len(p), nil }
func (nopConn) Close() error                { return nil }

func (b *codingAgentWriteBackend) Shell(context.Context, string, []string) (*ShellSession, error) {
	return &ShellSession{Conn: nopConn{}}, nil
}

// The console mints its own shell session id, so even the first shell of a
// fresh sandbox arrives with one. The launch file must be written anyway.
func TestShellPrimesCodingAgentWhenClientSuppliesSessionID(t *testing.T) {
	t.Setenv(CodingAgentsEnvVar, "1")
	backend := &codingAgentWriteBackend{}
	inst := &Instance{ID: "sbx_1", Status: StatusRunning, Config: InstanceConfig{TenantID: "t", SessionID: "sess", CodingAgent: "claude"}}
	m := &SandboxManager{
		backend:            backend,
		instances:          map[string]*Instance{"sess": inst},
		instancesBySandbox: map[string]*Instance{"sbx_1": inst},
	}
	if _, err := m.Shell(context.Background(), "sess", nil, "client-minted-tab-id"); err != nil {
		t.Fatalf("Shell: %v", err)
	}
	if len(backend.paths) != 1 || backend.paths[0] != CodingAgentLaunchPath {
		t.Fatalf("writes = %v, want the launch file written on a client-id open", backend.paths)
	}
}

func TestCodingAgentsOffByDefault(t *testing.T) {
	t.Setenv(CodingAgentsEnvVar, "")
	if CodingAgentsEnabled() || len(ListCodingAgents()) != 0 || GetCodingAgent("claude") != nil {
		t.Fatal("coding agents must stay hidden until the gateway turns them on")
	}
	backend := &codingAgentWriteBackend{}
	m := &SandboxManager{backend: backend}
	m.primeCodingAgent(context.Background(), &Instance{ID: "sbx_1", Config: InstanceConfig{CodingAgent: "claude"}})
	if len(backend.paths) != 0 {
		t.Fatalf("primed while disabled: %v", backend.paths)
	}
}
