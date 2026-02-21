package sandbox

import (
	"encoding/json"
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

var (
	apiURL         string
	apiKey         string
	tenantID       string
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

	cmd.PersistentFlags().StringVar(&apiURL, "api-url", envOrDefault("EVS_API_URL", "http://localhost:8089"), "API server base URL")
	cmd.PersistentFlags().StringVar(&apiKey, "api-key", envOrDefault("EVS_API_KEY", ""), "API key for authentication")
	cmd.PersistentFlags().StringVar(&tenantID, "tenant-id", envOrDefault("EVS_TENANT_ID", ""), "tenant ID")
	cmd.PersistentFlags().DurationVar(&requestTimeout, "timeout", 30*time.Second, "request timeout")
	cmd.PersistentFlags().BoolVar(&outputJSON, "json", false, "output JSON")

	cmd.AddCommand(newCreateCmd())
	cmd.AddCommand(newListCmd())
	cmd.AddCommand(newGetCmd())
	cmd.AddCommand(newOverviewCmd())
	cmd.AddCommand(newExecCmd())
	cmd.AddCommand(newShellCmd())
	cmd.AddCommand(newLogsCmd())
	cmd.AddCommand(newStatsCmd())
	cmd.AddCommand(newEventsCmd())
	cmd.AddCommand(newDestroyCmd())
	cmd.AddCommand(newStopCmd())
	cmd.AddCommand(newReviveCmd())
	cmd.AddCommand(newTerminateCmd())
	cmd.AddCommand(newRecreateCmd())
	cmd.AddCommand(newPortsCmd())
	cmd.AddCommand(newSSHInfoCmd())
	cmd.AddCommand(newSSHCmd())
	cmd.AddCommand(newSSHKeysCmd())

	return cmd
}

func newClient() *Client {
	return NewClient(apiURL, apiKey, tenantID, requestTimeout)
}

func writeJSON(cmd *cobra.Command, v interface{}) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func printKV(cmd *cobra.Command, rows map[string]string) {
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 2, 2, ' ', 0)
	for k, v := range rows {
		fmt.Fprintf(w, "%s\t%s\n", k, v)
	}
	_ = w.Flush()
}

func requireTenantForScaffold() error {
	if tenantID == "" {
		return fmt.Errorf("--tenant-id (or EVS_TENANT_ID) is required for this command")
	}
	return nil
}
