package agents

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/spf13/cobra"
)

// NewPlaygroundAgent creates the agent mode used by `evs playground`.
func NewPlaygroundAgent() *cobra.Command {
	flags := &runFlags{}
	options := &connectionOptions{}
	cmd := &cobra.Command{
		Use:   "agent [name|id] [input]",
		Short: "Talk to a deployed agent",
		Long: `Talk to a deployed agent with the same session UI as evs agents run.

When no agent is named, the interactive playground lists available agents and
asks which one to use. Use /tools after a turn to inspect full tool arguments
and results.`,
		Args: cobra.RangeArgs(0, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				name, err := pickPlaygroundAgent(cmd)
				if err != nil {
					return err
				}
				args = []string{name}
			}
			options.command = cmd
			return runAgent(cmd, options, flags, args)
		},
	}
	cmd.Flags().StringVar(&flags.session, "session", "", "continue an existing session by id")
	cmd.Flags().BoolVarP(&flags.continueLast, "continue", "c", false, "continue the agent's most recent session")
	cmd.Flags().BoolVar(&flags.json, "json", false, "print one JSON event per line (single turn)")
	cmd.Flags().StringVar(&flags.approval, "approval", "", "how to answer tool approval requests: ask, approve or deny (default: ask at a terminal, deny otherwise)")
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	return cmd
}

func pickPlaygroundAgent(cmd *cobra.Command) (string, error) {
	in, ok := cmd.InOrStdin().(*os.File)
	if !ok || !isTerminal(in) || !isTerminal(cmd.OutOrStdout()) {
		return "", errors.New("agent name is required when the playground is not interactive")
	}
	factory, _, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
	if err != nil {
		return "", err
	}
	agents, err := listPlaygroundAgents(cmd.Context(), factory.Agents())
	if err != nil {
		return "", err
	}
	if len(agents) == 0 {
		return "", errors.New("this organization has no agents yet; create one with `evs init` and `evs deploy`")
	}
	out := cmd.OutOrStdout()
	fmt.Fprintln(out, "Available agents:")
	for i, agent := range agents {
		fmt.Fprintf(out, "  %d. %s", i+1, agent.GetName())
		if model := agent.GetModel(); model != "" {
			fmt.Fprintf(out, "  %s", model)
		}
		fmt.Fprintln(out)
	}
	prompt := newTermPrompter(in, out, terminalWidth(out))
	line, err := prompt.ReadLine(cmd.Context(), "Choose an agent › ")
	if errors.Is(err, io.EOF) || errors.Is(err, errPromptInterrupt) {
		return "", errors.New("agent selection cancelled")
	}
	if err != nil {
		return "", err
	}
	choice := strings.TrimSpace(line)
	if number, err := strconv.Atoi(choice); err == nil && number >= 1 && number <= len(agents) {
		return agents[number-1].GetName(), nil
	}
	for _, agent := range agents {
		if agent.GetName() == choice {
			return choice, nil
		}
	}
	return "", fmt.Errorf("no agent named %q; choose a listed number or name", choice)
}

type agentLister interface {
	ListAgents(context.Context, *connect.Request[agentsv1.ListAgentsRequest]) (*connect.Response[agentsv1.ListAgentsResponse], error)
}

func listPlaygroundAgents(ctx context.Context, client agentLister) ([]*agentsv1.AgentDefinition, error) {
	limit := int32(500)
	resp, err := client.ListAgents(ctx, connect.NewRequest(&agentsv1.ListAgentsRequest{Limit: &limit}))
	if err != nil {
		return nil, cmdutil.MapError(err)
	}
	items := make([]*agentsv1.AgentDefinition, 0, len(resp.Msg.GetAgents()))
	for _, agent := range resp.Msg.GetAgents() {
		if agent.GetHidden() || agent.GetName() == "__platform__" {
			continue
		}
		items = append(items, agent)
	}
	return items, nil
}
