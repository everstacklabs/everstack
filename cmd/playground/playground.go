// Package playground implements the interactive Everstack test bench.
package playground

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	agentscmd "github.com/everstacklabs/everstack/cmd/agents"
	channelscmd "github.com/everstacklabs/everstack/cmd/channels"
	chatcmd "github.com/everstacklabs/everstack/cmd/chat"
	"github.com/everstacklabs/everstack/internal/cli/client"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	"github.com/spf13/cobra"
	"golang.org/x/term"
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
	cmd.AddCommand(newMessageCmd())
	for _, sub := range cmd.Commands() {
		sub.SilenceUsage = true
		sub.SilenceErrors = true
	}
	return cmd
}

func newMessageCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "message [channel] [text]",
		Short:   "Test a messaging channel from the terminal",
		Long:    "Message mode checks an Everstack channel connector; the current TestChannel RPC cannot carry text or return an agent reply.",
		Example: "  evs playground message support-slack \"hello\"\n  evs playground message support-slack\n  evs playground message",
		Args:    cobra.RangeArgs(0, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, session, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
			if err != nil {
				return err
			}
			channel := ""
			if len(args) > 0 {
				channel = args[0]
			}
			if channel == "" {
				channel, err = pickChannel(cmd, factory, session.TenantID)
				if err != nil {
					return err
				}
			}
			item, err := channelscmd.Resolve(cmd, factory, session.TenantID, channel)
			if err != nil {
				return err
			}
			if len(args) == 2 {
				result, err := channelscmd.Test(cmd, factory, session.TenantID, item.GetId())
				if err != nil {
					return err
				}
				if !result.Success {
					return fmt.Errorf("channel %q connectivity test failed: %s", item.GetName(), result.Message)
				}
				out := map[string]any{"channel_id": item.GetId(), "channel": item.GetName(), "success": result.Success, "delivery_status": result.Message, "message_sent": false, "limitation": "TestChannel cannot carry a message body or return an agent reply"}
				if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Channel %q connectivity: %s. Message text was not sent because TestChannel cannot carry a message body or return an agent reply.\n", item.GetName(), result.Message)
				return nil
			}
			input, ok := cmd.InOrStdin().(*os.File)
			if !ok {
				return errors.New("message text is required when the playground is not interactive")
			}
			ui := agentscmd.NewTerminalUI(input, cmd.OutOrStdout(), cmdutil.NoColor(cmd))
			defer ui.Close()
			ui.Header("channel "+item.GetName(), "connectivity only")
			ui.Notice("TestChannel cannot carry message text or return an agent reply. Each line checks connector status only.")
			for {
				line, err := ui.ReadLine(cmd.Context())
				if errors.Is(err, io.EOF) {
					return nil
				}
				if err != nil {
					return err
				}
				if strings.TrimSpace(line) == "" {
					continue
				}
				result, err := channelscmd.Test(cmd, factory, session.TenantID, item.GetId())
				if err != nil {
					ui.Error(err.Error())
					return err
				}
				if !result.Success {
					err := fmt.Errorf("channel %q connectivity test failed: %s", item.GetName(), result.Message)
					ui.Error(err.Error())
					return err
				}
				ui.BeginReply()
				ui.WriteReply("Connectivity: " + result.Message + ". Message text was not sent.")
				ui.EndReply(agentscmd.ReplyStats{}, false, "")
			}
		},
	}
	return cmd
}

func pickChannel(cmd *cobra.Command, factory *client.Factory, tenantID string) (string, error) {
	input, ok := cmd.InOrStdin().(*os.File)
	if !ok || !term.IsTerminal(int(input.Fd())) {
		return "", errors.New("channel name is required when the playground is not interactive")
	}
	items, err := channelscmd.List(cmd, factory, tenantID)
	if err != nil {
		return "", err
	}
	if len(items) == 0 {
		return "", errors.New("this organization has no channels; create one with `evs channels create <type>`")
	}
	fmt.Fprintln(cmd.OutOrStdout(), "Available channels:")
	for index, item := range items {
		fmt.Fprintf(cmd.OutOrStdout(), "  %d. %s  %s\n", index+1, item.GetName(), strings.ToLower(strings.TrimPrefix(item.GetPlatform().String(), "PLATFORM_")))
	}
	fmt.Fprint(cmd.OutOrStdout(), "Choose a channel: ")
	var choice string
	if _, err := fmt.Fscanln(input, &choice); err != nil {
		return "", fmt.Errorf("read channel choice: %w", err)
	}
	if number, err := strconv.Atoi(choice); err == nil && number >= 1 && number <= len(items) {
		return items[number-1].GetId(), nil
	}
	for _, item := range items {
		if item.GetName() == choice || item.GetId() == choice {
			return item.GetId(), nil
		}
	}
	return "", fmt.Errorf("no channel named %q", choice)
}
