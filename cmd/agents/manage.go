package agents

import (
	"context"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/spf13/cobra"
)

const managementPageSize int32 = 100

type agentView struct {
	ID        string `json:"id" yaml:"id"`
	Name      string `json:"name" yaml:"name"`
	Model     string `json:"model" yaml:"model"`
	Enabled   bool   `json:"enabled" yaml:"enabled"`
	Lifecycle string `json:"lifecycle" yaml:"lifecycle"`
}

// ManagementCommands returns the agent management command groups. The caller
// registers these on the existing `evs agents` command.
func ManagementCommands(options *connectionOptions) []*cobra.Command {
	commands := []*cobra.Command{
		newAgentListCmd(options),
		newAgentGetCmd(options),
		newAgentDeleteCmd(options),
		newAgentSleepCmd(options),
		newAgentWakeCmd(options),
		newSessionsCmd(options),
		newTriggersCmd(options),
		newDeploymentsCmd(options),
		newRevisionsCmd(options),
	}
	for _, command := range commands {
		markManagementCommandQuiet(command)
	}
	return commands
}

type agentLifecycleActionView struct {
	ID        string `json:"id" yaml:"id"`
	Name      string `json:"name" yaml:"name"`
	Lifecycle string `json:"lifecycle,omitempty" yaml:"lifecycle,omitempty"`
	Sleeping  bool   `json:"sleeping" yaml:"sleeping"`
	Message   string `json:"message,omitempty" yaml:"message,omitempty"`
}

func newAgentSleepCmd(options *connectionOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "sleep <agent>",
		Short: "Put a persistent agent to sleep",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := requireFactory(*options)
			if err != nil {
				return err
			}
			agent, err := resolveAgent(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			resp, err := factory.Agents().SleepAgent(cmd.Context(), connect.NewRequest(&agentsv1.SleepAgentRequest{AgentId: agent.GetId()}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			if !resp.Msg.GetSuccess() {
				message := strings.TrimSpace(resp.Msg.GetMessage())
				if message == "" {
					message = "request was not successful"
				}
				return fmt.Errorf("sleep agent %s: %s", agent.GetName(), message)
			}
			view := agentLifecycleActionView{ID: agent.GetId(), Name: agent.GetName(), Lifecycle: "sleeping", Sleeping: resp.Msg.GetSuccess(), Message: resp.Msg.GetMessage()}
			return printAgentLifecycleAction(cmd, view)
		},
	}
}

func newAgentWakeCmd(options *connectionOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "wake <agent>",
		Short: "Wake a sleeping persistent agent",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := requireFactory(*options)
			if err != nil {
				return err
			}
			agent, err := resolveAgent(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			resp, err := factory.Agents().WakeAgent(cmd.Context(), connect.NewRequest(&agentsv1.WakeAgentRequest{AgentId: agent.GetId()}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			woken := resp.Msg.GetAgent()
			view := agentLifecycleActionView{
				ID:        woken.GetId(),
				Name:      woken.GetName(),
				Lifecycle: enumLabel(woken.GetLifecycleStatus().String(), "AGENT_LIFECYCLE_STATUS_"),
				Sleeping:  false,
				Message:   "agent is awake",
			}
			return printAgentLifecycleAction(cmd, view)
		},
	}
}

func printAgentLifecycleAction(cmd *cobra.Command, view agentLifecycleActionView) error {
	if printed, err := cmdutil.PrintStructured(cmd, view); printed {
		return err
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	printer.Table([]string{"ID", "NAME", "LIFECYCLE", "SLEEPING", "MESSAGE"}, [][]string{{view.ID, view.Name, view.Lifecycle, fmt.Sprint(view.Sleeping), view.Message}})
	return nil
}

func markManagementCommandQuiet(command *cobra.Command) {
	command.SilenceUsage = true
	command.SilenceErrors = true
	for _, child := range command.Commands() {
		markManagementCommandQuiet(child)
	}
}

func newAgentListCmd(options *connectionOptions) *cobra.Command {
	var showAll bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List agents",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			factory, err := requireFactory(*options)
			if err != nil {
				return err
			}
			agents := make([]agentView, 0)
			err = cmdutil.Paginate(managementPageSize, func(limit, offset int32) ([]*agentsv1.AgentDefinition, error) {
				resp, callErr := factory.Agents().ListAgents(cmd.Context(), connect.NewRequest(&agentsv1.ListAgentsRequest{
					Limit: &limit, Offset: &offset, IncludeHidden: showAll,
				}))
				if callErr != nil {
					return nil, callErr
				}
				return resp.Msg.GetAgents(), nil
			}, func(agent *agentsv1.AgentDefinition) bool {
				if !showAll && agent.GetName() == "__platform__" {
					return true
				}
				agents = append(agents, makeAgentView(agent))
				return true
			})
			if err != nil {
				return err
			}
			if printed, err := cmdutil.PrintStructured(cmd, agents); printed {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(agents))
			for _, agent := range agents {
				rows = append(rows, []string{agent.ID, agent.Name, agent.Model, fmt.Sprint(agent.Enabled), agent.Lifecycle})
			}
			printer.Table([]string{"ID", "NAME", "MODEL", "ENABLED", "LIFECYCLE"}, rows)
			return nil
		},
	}
	cmd.Flags().BoolVar(&showAll, "all", false, "include hidden and internal agents")
	return cmd
}

func newAgentGetCmd(options *connectionOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "get <name|id>",
		Short: "Get an agent",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := requireFactory(*options)
			if err != nil {
				return err
			}
			agent, err := resolveAgent(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			view := makeAgentView(agent)
			if printed, err := cmdutil.PrintStructured(cmd, view); printed {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			printer.Table([]string{"FIELD", "VALUE"}, [][]string{
				{"ID", view.ID}, {"Name", view.Name}, {"Model", view.Model},
				{"Enabled", fmt.Sprint(view.Enabled)}, {"Lifecycle", view.Lifecycle},
			})
			return nil
		},
	}
}

func newAgentDeleteCmd(options *connectionOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "delete <name|id>",
		Short: "Delete an agent",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := requireFactory(*options)
			if err != nil {
				return err
			}
			agent, err := resolveAgent(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			if !cmdutil.Confirm(cmd, fmt.Sprintf("Delete agent %q?", agent.GetName())) {
				return nil
			}
			resp, err := factory.Agents().DeleteAgent(cmd.Context(), connect.NewRequest(&agentsv1.DeleteAgentRequest{Id: agent.GetId()}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			result := map[string]any{"id": agent.GetId(), "name": agent.GetName(), "deleted": resp.Msg.GetSuccess()}
			if printed, err := cmdutil.PrintStructured(cmd, result); printed {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Deleted agent %s (%s)\n", agent.GetName(), agent.GetId())
			return nil
		},
	}
}

func resolveAgent(ctx context.Context, factory *client.Factory, value string) (*agentsv1.AgentDefinition, error) {
	agent, err := findAgentByName(ctx, factory, value)
	if err != nil {
		return nil, err
	}
	if agent != nil {
		return agent, nil
	}

	resp, err := factory.Agents().GetAgent(ctx, connect.NewRequest(&agentsv1.GetAgentRequest{Id: value}))
	if err == nil && resp.Msg.GetAgent() != nil {
		return resp.Msg.GetAgent(), nil
	}
	if err != nil && connect.CodeOf(err) != connect.CodeNotFound {
		return nil, cmdutil.MapError(err)
	}
	return nil, fmt.Errorf("agent %q not found", value)
}

func makeAgentView(agent *agentsv1.AgentDefinition) agentView {
	return agentView{
		ID:        agent.GetId(),
		Name:      agent.GetName(),
		Model:     agent.GetModel(),
		Enabled:   agent.GetEnabled(),
		Lifecycle: enumLabel(agent.GetLifecycleStatus().String(), "AGENT_LIFECYCLE_STATUS_"),
	}
}

func enumLabel(value, prefix string) string {
	return strings.ToLower(strings.TrimPrefix(value, prefix))
}
