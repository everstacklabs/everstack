// Package agents implements the directory-based agent framework CLI:
// `evs init` scaffolds a project, `evs deploy` compiles it onto the
// platform (agent definition + isolated function tools + inline skills +
// triggers), `evs agents run` chats with a deployed agent, and
// `evs agents pull` exports a platform agent back into the directory
// format. See docs/design/evs-run-hosting.md (Track B).
package agents

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	clicfg "github.com/everstacklabs/everstack/internal/cli/config"
	"github.com/everstacklabs/everstack/internal/cli/credentials"
	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/spf13/cobra"
)

var apiURL string

// New creates the `evs agents` command group.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "agents",
		Short: "Run and sync directory-based agents",
		Long: `Work with agents deployed from directory projects.

An agent project is a folder with agent.yaml, instructions.md, tools/ and
skills/. Deploy it with ` + "`evs deploy`" + `; it becomes a regular platform agent
(visible in the dashboard, running on the platform agent runtime).`,
	}
	cmd.PersistentFlags().StringVar(&apiURL, "api-url", "", "API base URL (env: EVS_API_URL)")

	cmd.AddCommand(newRunCmd())
	cmd.AddCommand(newPullCmd())

	for _, sub := range cmd.Commands() {
		sub.SilenceUsage = true
		sub.SilenceErrors = true
	}
	return cmd
}

// NewInit exposes `evs init` at the top level.
func NewInit() *cobra.Command {
	c := newInitCmd()
	c.SilenceUsage = true
	c.SilenceErrors = true
	return c
}

// NewDeploy exposes `evs deploy` at the top level.
func NewDeploy() *cobra.Command {
	c := newDeployCmd()
	c.SilenceUsage = true
	c.SilenceErrors = true
	return c
}

// requireFactory builds an authenticated client factory. Unlike `evs sites`,
// every command here needs credentials.
func requireFactory() (*client.Factory, error) {
	cfg, err := clicfg.Load()
	if err != nil {
		return nil, err
	}
	tok, err := credentials.Load(cfg.ActiveContext)
	if err != nil {
		return nil, fmt.Errorf("could not read stored credentials: %w", err)
	}
	if tok.IsEmpty() {
		return nil, errors.New("not authenticated; run `evs login` first")
	}
	resolved := clicfg.Resolve(cfg, apiURL, "", "", "", "")
	return client.New(client.Options{
		APIURL:      resolved.APIURL,
		AccessToken: tok.AccessToken,
		APIKey:      tok.APIKey,
		OrgID:       tok.OrgID,
	}), nil
}

// findAgentByName lists agents (including hidden) and returns the one whose
// name matches exactly, or nil.
func findAgentByName(ctx context.Context, f *client.Factory, name string) (*agentsv1.AgentDefinition, error) {
	limit := int32(500)
	resp, err := f.Agents().ListAgents(ctx, connect.NewRequest(&agentsv1.ListAgentsRequest{
		Limit:         &limit,
		IncludeHidden: true,
	}))
	if err != nil {
		return nil, client.MapError(err)
	}
	for _, a := range resp.Msg.GetAgents() {
		if a.GetName() == name {
			return a, nil
		}
	}
	return nil, nil
}

func taskModeToProto(mode string) agentsv1.TaskPermissionMode {
	switch mode {
	case "always":
		return agentsv1.TaskPermissionMode_TASK_PERMISSION_MODE_ALWAYS
	case "deny":
		return agentsv1.TaskPermissionMode_TASK_PERMISSION_MODE_DENY
	case "ask":
		return agentsv1.TaskPermissionMode_TASK_PERMISSION_MODE_ASK
	default:
		return agentsv1.TaskPermissionMode_TASK_PERMISSION_MODE_UNSPECIFIED
	}
}

func taskModeFromProto(mode agentsv1.TaskPermissionMode) string {
	switch mode {
	case agentsv1.TaskPermissionMode_TASK_PERMISSION_MODE_ALWAYS:
		return "always"
	case agentsv1.TaskPermissionMode_TASK_PERMISSION_MODE_DENY:
		return "deny"
	case agentsv1.TaskPermissionMode_TASK_PERMISSION_MODE_ASK:
		return "ask"
	default:
		return ""
	}
}
