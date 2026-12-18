package auth

import (
	"time"

	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	"github.com/spf13/cobra"
)

func newWhoamiCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Show the currently authenticated identity",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			f, resolved, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 30*time.Second)
			if err != nil {
				return err
			}
			who, err := f.Whoami(cmd.Context())
			if err != nil {
				return err
			}
			if handled, err := cmdutil.PrintStructured(cmd, map[string]string{
				"email": who.Email, "user_id": who.UserID, "org": who.OrgSlug,
				"org_id": who.OrgID, "endpoint": resolved.APIURL, "context": resolved.ContextName,
			}); handled {
				return err
			}
			p.Table(
				[]string{"FIELD", "VALUE"},
				[][]string{
					{"User", who.Email},
					{"User ID", who.UserID},
					{"Org", who.OrgSlug},
					{"Org ID", who.OrgID},
					{"Endpoint", resolved.APIURL},
					{"Context", resolved.ContextName},
				},
			)
			return nil
		},
	}
}
