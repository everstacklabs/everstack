// Package playground implements the interactive Everstack test bench.
package playground

import (
	agentscmd "github.com/everstacklabs/everstack/cmd/agents"
	chatcmd "github.com/everstacklabs/everstack/cmd/chat"
	"github.com/spf13/cobra"
)

// New creates the `evs playground` command group.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "playground",
		Short: "Try models and agents from the terminal",
		Long: `Try Everstack models and agents before wiring them into code.

Chat mode opens a multi-turn model conversation. Agent mode uses the same
session UI as evs agents run and can inspect the last turn's tool calls.`,
	}
	cmd.AddCommand(chatcmd.NewPlayground())
	cmd.AddCommand(agentscmd.NewPlaygroundAgent())
	for _, sub := range cmd.Commands() {
		sub.SilenceUsage = true
		sub.SilenceErrors = true
	}
	return cmd
}
