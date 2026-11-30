package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1/agentsconnect"
	"github.com/spf13/cobra"
)

type managementHandler struct {
	agentsconnect.UnimplementedAgentsServiceHandler
	deleted       []string
	includeHidden bool
}

func (h *managementHandler) ListAgents(_ context.Context, req *connect.Request[agentsv1.ListAgentsRequest]) (*connect.Response[agentsv1.ListAgentsResponse], error) {
	h.includeHidden = req.Msg.GetIncludeHidden()
	return connect.NewResponse(&agentsv1.ListAgentsResponse{Agents: []*agentsv1.AgentDefinition{
		{Id: "agent-1", Name: "support-agent", Model: "test-model", Enabled: true},
		{Id: "platform", Name: "__platform__", Model: "internal-model", Enabled: true},
	}}), nil
}

func TestAgentsListHidesPlatformAgentUnlessAll(t *testing.T) {
	handler := &managementHandler{}
	root, output := newManagementTestCommand(t, handler)
	root.SetArgs([]string{"agents", "list"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if handler.includeHidden {
		t.Fatal("default list requested hidden agents")
	}
	if strings.Contains(output.String(), "__platform__") {
		t.Fatalf("default list exposed platform agent:\n%s", output)
	}

	handler = &managementHandler{}
	root, output = newManagementTestCommand(t, handler)
	root.SetArgs([]string{"agents", "list", "--all"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !handler.includeHidden || !strings.Contains(output.String(), "__platform__") {
		t.Fatalf("--all did not include platform agent: includeHidden=%v\n%s", handler.includeHidden, output)
	}
}

func (h *managementHandler) GetAgent(_ context.Context, req *connect.Request[agentsv1.GetAgentRequest]) (*connect.Response[agentsv1.GetAgentResponse], error) {
	if req.Msg.GetId() != "agent-1" {
		return nil, connect.NewError(connect.CodeNotFound, nil)
	}
	return connect.NewResponse(&agentsv1.GetAgentResponse{Agent: &agentsv1.AgentDefinition{Id: "agent-1", Name: "support-agent", Model: "test-model", Enabled: true}}), nil
}

func (h *managementHandler) DeleteAgent(_ context.Context, req *connect.Request[agentsv1.DeleteAgentRequest]) (*connect.Response[agentsv1.DeleteAgentResponse], error) {
	h.deleted = append(h.deleted, req.Msg.GetId())
	return connect.NewResponse(&agentsv1.DeleteAgentResponse{Success: true}), nil
}

func newManagementTestCommand(t *testing.T, handler *managementHandler) (*cobra.Command, *bytes.Buffer) {
	t.Helper()
	mux := http.NewServeMux()
	path, connectHandler := agentsconnect.NewAgentsServiceHandler(handler)
	mux.Handle(path, connectHandler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	root := &cobra.Command{Use: "evs", SilenceUsage: true, SilenceErrors: true}
	cmdutil.AddGlobalFlags(root)
	group := &cobra.Command{Use: "agents"}
	options := &connectionOptions{apiURL: server.URL, apiKey: "test-key", command: group}
	group.AddCommand(ManagementCommands(options)...)
	root.AddCommand(group)
	buffer := &bytes.Buffer{}
	root.SetOut(buffer)
	root.SetErr(buffer)
	return root, buffer
}

func TestAgentsListTableAndJSON(t *testing.T) {
	t.Run("table", func(t *testing.T) {
		root, output := newManagementTestCommand(t, &managementHandler{})
		root.SetArgs([]string{"agents", "list"})
		if err := root.Execute(); err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		for _, want := range []string{"ID", "NAME", "agent-1", "support-agent", "test-model"} {
			if !strings.Contains(output.String(), want) {
				t.Fatalf("table output missing %q:\n%s", want, output.String())
			}
		}
	})

	t.Run("json", func(t *testing.T) {
		root, output := newManagementTestCommand(t, &managementHandler{})
		root.SetArgs([]string{"agents", "list", "-o", "json"})
		if err := root.Execute(); err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		var got []agentView
		if err := json.Unmarshal(output.Bytes(), &got); err != nil {
			t.Fatalf("json output: %v\n%s", err, output.String())
		}
		if len(got) != 1 || got[0].Name != "support-agent" {
			t.Fatalf("agents = %+v", got)
		}
	})
}

func TestAgentDeleteHonorsYes(t *testing.T) {
	handler := &managementHandler{}
	root, _ := newManagementTestCommand(t, handler)
	root.SetArgs([]string{"agents", "delete", "agent-1", "--yes"})
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(handler.deleted) != 1 || handler.deleted[0] != "agent-1" {
		t.Fatalf("deleted = %v", handler.deleted)
	}
}

func TestAgentGetResolvesNameBeforeIDLookup(t *testing.T) {
	root, output := newManagementTestCommand(t, &managementHandler{})
	root.SetArgs([]string{"agents", "get", "support-agent"})
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !strings.Contains(output.String(), "agent-1") {
		t.Fatalf("get output missing resolved agent:\n%s", output.String())
	}
}
