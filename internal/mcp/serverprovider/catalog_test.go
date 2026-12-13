package serverprovider

import (
	"context"
	"net/http"
	"reflect"
	"slices"
	"testing"

	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/adk"
	"github.com/everstacklabs/everstack/internal/agents/agentrun"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/memory"
)

func TestConfigurableToolsFollowInstanceHandlers(t *testing.T) {
	ctx := context.Background()
	p := New(Deps{})
	if _, err := p.ConfigurableTools(ctx, ""); err == nil {
		t.Fatal("catalog must require a tenant")
	}
	builtins, err := p.ConfigurableTools(ctx, "tenant-A")
	if err != nil || len(builtins) != 2 || builtins[0].Name != "everstack_whoami" || builtins[1].Name != "everstack_echo" {
		t.Fatalf("unconfigured instance: %v %v", builtins, err)
	}

	p, _ = newOnboardingProvider(t)
	p.d.HTTPClient, p.d.WebSearchURL = http.DefaultClient, "https://search.example"
	p.d.MemStore, p.d.MemEmbedder = &memory.PgVectorStore{}, &memory.Embedder{}
	p.d.AgentsDB, p.d.Runner, p.d.ADK = &sqlx.DB{}, &agentrun.Runner{}, &adk.Runtime{}
	p.d.ToolSettings = settingsFake{settings: map[string]bool{"mcp_write_tools_enabled": true}}
	full := contextkeys.WithAPIKeyID(ctx, "key-A")
	listed, err := p.ListTools(full, "tenant-A")
	if err != nil || len(listed) != 20 {
		t.Fatalf("full catalog: %d %v", len(listed), err)
	}
	// No key on a dashboard request. Disabled tools must remain configurable
	// with exactly the descriptions and schemas the client would discover.
	p.d.ToolSettings = settingsFake{settings: map[string]bool{"mcp_write_tools_enabled": false, "everstack_echo": false}}
	catalog, err := p.ConfigurableTools(ctx, "tenant-A")
	if err != nil || len(catalog) != len(listed) {
		t.Fatalf("dashboard catalog: %d %v", len(catalog), err)
	}
	for i, tool := range catalog {
		write := slices.Contains(newWrites, tool.Name)
		if !reflect.DeepEqual(tool.ToolInfo, listed[i]) || tool.RequiresWriteTools != write || tool.RequiresFullKey != (write || tool.Name == toolRunADKAgent) {
			t.Errorf("incorrect dashboard entry: %+v", tool)
		}
	}
	if got := names(p, "tenant-A", t); slices.Contains(got, "everstack_echo") || len(got) != len(listed)-len(newWrites)-1 {
		t.Fatalf("dashboard changed client exposure: %v", got)
	}
	if _, err := p.CallTool(full, "tenant-A", "everstack_echo", nil); err == nil {
		t.Fatal("disabled tool accepted a call")
	}
}
