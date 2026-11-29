package agents

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/agentproject"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	gatewayv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1/gatewayconnect"
	"github.com/spf13/cobra"
)

func TestInitScaffoldQuotesNameAndOnlyAdvertisesAvailableTools(t *testing.T) {
	name := "support: #1\nwest"
	dir := t.TempDir()
	for path, content := range map[string]string{
		"agent.yaml":            initAgentYAML(name, defaultInitModel),
		"instructions.md":       initInstructions,
		"src/get_time.ts":       initTool,
		"skills/style/SKILL.md": initSkill,
	} {
		target := filepath.Join(dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	project, err := agentproject.Load(dir)
	if err != nil {
		t.Fatalf("Load(scaffold) error = %v", err)
	}
	if project.Config.Name != name {
		t.Fatalf("scaffold name = %q, want %q", project.Config.Name, name)
	}
	if !reflect.DeepEqual(project.BuiltinTools, []string{"web_search"}) {
		t.Fatalf("scaffold builtin tools = %v, want only implemented web_search", project.BuiltinTools)
	}
	if len(project.ToolFiles) != 1 || project.ToolFiles[0].Name != "get_time" || project.ToolFiles[0].Export != "getTime" {
		t.Fatalf("scaffold project functions = %+v", project.ToolFiles)
	}
}

type initGateway struct {
	gatewayconnect.UnimplementedGatewayServiceHandler
	models []*gatewayv1.ProviderModels
	err    error
	wait   bool
	calls  int
}

func (g *initGateway) ListModels(ctx context.Context, _ *connect.Request[gatewayv1.ListModelsRequest]) (*connect.Response[gatewayv1.ListModelsResponse], error) {
	g.calls++
	if g.wait {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if g.err != nil {
		return nil, g.err
	}
	return connect.NewResponse(&gatewayv1.ListModelsResponse{Providers: g.models}), nil
}

func TestInitChoosesPreferredEnabledModel(t *testing.T) {
	handler := &initGateway{models: []*gatewayv1.ProviderModels{{Provider: "mixed", Models: []string{"model-first", "claude-sonnet-5", "gpt-5.6-sol"}}}}
	output, yaml := runInit(t, handler)
	if !strings.Contains(yaml, "model: gpt-5.6-sol") {
		t.Fatalf("agent.yaml:\n%s", yaml)
	}
	if !strings.Contains(output, "chosen from the models this gateway lists") || !strings.Contains(output, "evs models list") {
		t.Fatalf("output=%q", output)
	}
}

func TestInitSkipsNonChatModelsAndQuotesModelScalar(t *testing.T) {
	handler := &initGateway{models: []*gatewayv1.ProviderModels{{Models: []string{"text-embedding-3-large", "chat:model@provider#v1"}}}}
	_, yaml := runInit(t, handler)
	if !strings.Contains(yaml, `model: "chat:model@provider#v1"`) {
		t.Fatalf("agent.yaml:\n%s", yaml)
	}
}

func TestInitExplicitModelWinsWithoutLookup(t *testing.T) {
	handler := &initGateway{models: []*gatewayv1.ProviderModels{{Models: []string{"gpt-5.6-sol"}}}}
	_, yaml := runInit(t, handler, "--model", "custom-model")
	if !strings.Contains(yaml, "model: custom-model") {
		t.Fatalf("agent.yaml:\n%s", yaml)
	}
	if handler.calls != 0 {
		t.Fatalf("ListModels calls=%d", handler.calls)
	}
}

func TestInitLookupFailureFallsBackWithNote(t *testing.T) {
	handler := &initGateway{err: connect.NewError(connect.CodeUnauthenticated, errors.New("invalid authorization token"))}
	output, yaml := runInit(t, handler)
	assertInitFallback(t, output, yaml)
}

func TestInitEmptyModelListFallsBackWithNote(t *testing.T) {
	output, yaml := runInit(t, &initGateway{})
	assertInitFallback(t, output, yaml)
}

func TestInitOfflineLookupIsBounded(t *testing.T) {
	original := initModelLookupTimeout
	initModelLookupTimeout = 20 * time.Millisecond
	t.Cleanup(func() { initModelLookupTimeout = original })
	started := time.Now()
	output, yaml := runInit(t, &initGateway{wait: true})
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("init took %s", elapsed)
	}
	assertInitFallback(t, output, yaml)
}

func assertInitFallback(t *testing.T, output, yaml string) {
	t.Helper()
	if !strings.Contains(yaml, "model: "+defaultInitModel) {
		t.Fatalf("agent.yaml:\n%s", yaml)
	}
	for _, want := range []string{"no chat model could be chosen", "evs models list", "evs providers add <name>"} {
		if !strings.Contains(output, want) {
			t.Fatalf("output missing %q: %s", want, output)
		}
	}
}

func runInit(t *testing.T, handler *initGateway, extra ...string) (string, string) {
	t.Helper()
	workspace := t.TempDir()
	t.Chdir(workspace)
	t.Setenv("HOME", t.TempDir())
	mux := http.NewServeMux()
	path, connectHandler := gatewayconnect.NewGatewayServiceHandler(handler)
	mux.Handle(path, connectHandler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	root := &cobra.Command{Use: "evs"}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(NewInit())
	args := []string{"--api-url", server.URL, "--api-key", "test", "init", "demo-agent"}
	args = append(args, extra...)
	root.SetArgs(args)
	var stdout bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&bytes.Buffer{})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(workspace, "demo-agent", "agent.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return stdout.String(), string(data)
}
