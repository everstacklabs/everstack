// Package alerts implements alert rule and notification target commands for the Everstack CLI.
package alerts

import (
	"fmt"

	"github.com/spf13/cobra"
)

const alertPageSize = int32(100)

// New creates the evs alerts command group.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "alerts",
		Short: "Manage alerting in Everstack",
		Long:  "Alerts evaluate metric rules and deliver notifications to configured targets when their conditions fire.",
		Example: "  evs alerts rules list\n" +
			"  evs alerts rules create -f latency-rule.yaml\n" +
			"  evs alerts targets list",
	}
	cmd.AddCommand(newRulesCmd(), newTargetsCmd(), newAcknowledgeCmd(), newResolveCmd(), newEventsCmd(), newSummaryCmd())
	silenceSubcommands(cmd)
	return cmd
}

func newRulesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rules",
		Short: "Manage metric alert rules",
		Long:  "Alert rules compare an Everstack metric with a threshold for a configured duration and severity.",
		Example: "  evs alerts rules list --enabled\n" +
			"  evs alerts rules get rule-123\n" +
			"  evs alerts rules create -f latency-rule.yaml",
	}
	cmd.AddCommand(newRulesListCmd(), newRulesGetCmd(), newRulesCreateCmd(), newRulesUpdateCmd(), newRulesDeleteCmd(), newRulesToggleCmd(true), newRulesToggleCmd(false))
	return cmd
}

func newTargetsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "targets",
		Short: "Manage alert notification targets",
		Long:  "Notification targets deliver firing alerts to channels, webhooks, or email addresses.",
		Example: "  evs alerts targets list\n" +
			"  evs alerts targets create --name on-call --type email --email ops@example.com\n" +
			"  evs alerts targets test target-123",
	}
	cmd.AddCommand(newTargetsListCmd(), newTargetsGetCmd(), newTargetsCreateCmd(), newTargetsUpdateCmd(), newTargetsDeleteCmd(), newTargetsTestCmd())
	return cmd
}

func silenceSubcommands(parent *cobra.Command) {
	for _, sub := range parent.Commands() {
		sub.SilenceUsage = true
		sub.SilenceErrors = true
		silenceSubcommands(sub)
	}
}

func required(value, flag string) error {
	if value == "" {
		return fmt.Errorf("--%s is required", flag)
	}
	return nil
}
