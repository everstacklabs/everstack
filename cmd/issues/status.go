package issues

import (
	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	issuesv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/issues/v1"
	"github.com/spf13/cobra"
)

func newStatusCmd(action string, status issuesv1.IssueStatus) *cobra.Command {
	return &cobra.Command{
		Use:   action + " <fingerprint>",
		Short: statusShort(action),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, _, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
			if err != nil {
				return err
			}
			resp, err := factory.Issues().UpdateIssueStatus(cmd.Context(), connect.NewRequest(&issuesv1.UpdateIssueStatusRequest{
				Fingerprint: args[0],
				Status:      status,
			}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			item := makeIssueView(resp.Msg.GetIssue())
			if handled, err := cmdutil.PrintStructured(cmd, item); handled || err != nil {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			printer.Table([]string{"FINGERPRINT", "STATUS", "ERROR"}, [][]string{{item.Fingerprint, item.Status, item.Title}})
			return nil
		},
	}
}

func statusShort(action string) string {
	switch action {
	case "resolve":
		return "Mark an issue as resolved"
	case "ignore":
		return "Mark an issue as ignored"
	default:
		return "Reopen an issue"
	}
}
