package sandbox

import (
	"encoding/json"
	"fmt"
	"text/tabwriter"
	"time"

	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/everstacklabs/everstack/internal/cli/output"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	"github.com/spf13/cobra"
)

var (
	requestTimeout time.Duration
	outputJSON     bool
)

// New creates the `sandbox` subcommand for sandbox management.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sandbox",
		Short: "Manage sandboxes from the CLI",
		Long:  "Manage sandbox instances, command execution, networking, and SSH access from the Everstack CLI.",
	}

	cmd.PersistentFlags().DurationVar(&requestTimeout, "timeout", 30*time.Second, "request timeout")
	cmd.PersistentFlags().BoolVar(&outputJSON, "json", false, "output JSON")

	cmd.AddCommand(newMachinesCmd())
	cmd.AddCommand(newCreateCmd())
	cmd.AddCommand(newWaitCmd())
	cmd.AddCommand(newForkCmd())
	cmd.AddCommand(newCheckpointsCmd())
	cmd.AddCommand(newListCmd())
	cmd.AddCommand(newGetCmd())
	cmd.AddCommand(newOverviewCmd())
	cmd.AddCommand(newExecCmd())
	cmd.AddCommand(newLogsCmd())
	cmd.AddCommand(newStatsCmd())
	cmd.AddCommand(newEventsCmd())
	cmd.AddCommand(newDestroyCmd())
	cmd.AddCommand(newStopCmd())
	cmd.AddCommand(newReviveCmd())
	cmd.AddCommand(newTerminateCmd())
	cmd.AddCommand(newRecreateCmd())
	cmd.AddCommand(newPortsCmd())
	cmd.AddCommand(newAppCmd())
	cmd.AddCommand(newSSHInfoCmd())
	cmd.AddCommand(newSSHCmd())
	cmd.AddCommand(newSSHKeysCmd())

	return cmd
}

func newClient(cmd *cobra.Command) *Client {
	factory, resolved, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, requestTimeout)
	client := NewClient(resolved.APIURL, resolved.APIKey, resolved.TenantID, requestTimeout)
	client.initErr = err
	client.ctx = cmd.Context()
	if err == nil {
		client.httpClient = factory.HTTPClient()
		client.rpc = factory.Sandbox()
	}
	return client
}

func resolveSession(cmd *cobra.Command) (cliruntime.Session, error) {
	return cmdutil.Resolve(cmd, cliruntime.Overrides{})
}

func writeStreamStructured(cmd *cobra.Command, data string) (bool, error) {
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return true, err
	}
	switch printer.Format {
	case output.FormatJSON:
		fmt.Fprintln(cmd.OutOrStdout(), data)
		return true, nil
	case output.FormatYAML:
		var value interface{}
		if err := json.Unmarshal([]byte(data), &value); err != nil {
			return true, err
		}
		return true, printer.YAML(value)
	default:
		return false, nil
	}
}

func printKV(cmd *cobra.Command, rows map[string]string) {
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 2, 2, ' ', 0)
	for k, v := range rows {
		fmt.Fprintf(w, "%s\t%s\n", k, v)
	}
	_ = w.Flush()
}

func requireScaffoldScope(cmd *cobra.Command) error {
	resolved, err := resolveSession(cmd)
	if err != nil {
		return err
	}
	// Device/OAuth sessions are scoped to the instance selected by the verified
	// request host. Sending the login organization as tenant_id would select the
	// wrong resource boundary. API-key calls do not carry that host binding, so
	// they still require an explicit instance tenant.
	if resolved.TenantID == "" && resolved.AccessToken == "" {
		return fmt.Errorf("--tenant-id (or EVS_TENANT_ID) is required for this command")
	}
	return nil
}
