package alerts

import (
	"fmt"
	"strconv"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	alertsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/alerts/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type alertEventView struct {
	ID                string  `json:"id" yaml:"id"`
	RuleID            string  `json:"rule_id" yaml:"rule_id"`
	RuleName          string  `json:"rule_name" yaml:"rule_name"`
	Severity          string  `json:"severity" yaml:"severity"`
	Status            string  `json:"status" yaml:"status"`
	MetricValue       float64 `json:"metric_value" yaml:"metric_value"`
	Threshold         float64 `json:"threshold" yaml:"threshold"`
	FiredAt           string  `json:"fired_at,omitempty" yaml:"fired_at,omitempty"`
	AcknowledgedAt    string  `json:"acknowledged_at,omitempty" yaml:"acknowledged_at,omitempty"`
	AcknowledgedBy    string  `json:"acknowledged_by,omitempty" yaml:"acknowledged_by,omitempty"`
	ResolvedAt        string  `json:"resolved_at,omitempty" yaml:"resolved_at,omitempty"`
	NotificationCount int32   `json:"notification_count" yaml:"notification_count"`
}

type alertsSummaryView struct {
	FiringCount       int32 `json:"firing_count" yaml:"firing_count"`
	AcknowledgedCount int32 `json:"acknowledged_count" yaml:"acknowledged_count"`
	TotalRules        int32 `json:"total_rules" yaml:"total_rules"`
	EnabledRules      int32 `json:"enabled_rules" yaml:"enabled_rules"`
}

func newAcknowledgeCmd() *cobra.Command {
	var acknowledgedBy string
	cmd := &cobra.Command{
		Use:   "ack <alert-id>",
		Short: "Acknowledge a firing alert",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.Alerts().AcknowledgeAlert(cmd.Context(), connect.NewRequest(&alertsv1.AcknowledgeAlertRequest{Id: args[0], TenantId: session.TenantID, AcknowledgedBy: acknowledgedBy}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			return printAlertEvent(cmd, makeAlertEventView(resp.Msg.GetEvent()))
		},
	}
	cmd.Flags().StringVar(&acknowledgedBy, "by", "cli", "acknowledgement actor recorded by the server")
	return cmd
}

func newResolveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "resolve <alert-id>",
		Short: "Resolve an alert",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.Alerts().ResolveAlert(cmd.Context(), connect.NewRequest(&alertsv1.ResolveAlertRequest{Id: args[0], TenantId: session.TenantID}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			return printAlertEvent(cmd, makeAlertEventView(resp.Msg.GetEvent()))
		},
	}
}

func newEventsCmd() *cobra.Command {
	var limit int32
	cmd := &cobra.Command{
		Use:   "events",
		Short: "List recent alert events",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit <= 0 {
				return fmt.Errorf("--limit must be greater than zero")
			}
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.Alerts().ListAlertEvents(cmd.Context(), connect.NewRequest(&alertsv1.ListAlertEventsRequest{TenantId: session.TenantID, Limit: limit}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			items := make([]alertEventView, 0, len(resp.Msg.GetEvents()))
			for _, event := range resp.Msg.GetEvents() {
				items = append(items, makeAlertEventView(event))
			}
			return printAlertEvents(cmd, items)
		},
	}
	cmd.Flags().Int32Var(&limit, "limit", 20, "maximum number of alert events")
	return cmd
}

func newSummaryCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "summary",
		Short: "Show an alerting summary",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.Alerts().GetAlertsSummary(cmd.Context(), connect.NewRequest(&alertsv1.GetAlertsSummaryRequest{TenantId: session.TenantID}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			summary := resp.Msg.GetSummary()
			out := alertsSummaryView{FiringCount: summary.GetFiringCount(), AcknowledgedCount: summary.GetAcknowledgedCount(), TotalRules: summary.GetTotalRules(), EnabledRules: summary.GetEnabledRules()}
			if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			printer.Table([]string{"FIRING", "ACKNOWLEDGED", "TOTAL RULES", "ENABLED RULES"}, [][]string{{strconv.Itoa(int(out.FiringCount)), strconv.Itoa(int(out.AcknowledgedCount)), strconv.Itoa(int(out.TotalRules)), strconv.Itoa(int(out.EnabledRules))}})
			return nil
		},
	}
}

func makeAlertEventView(event *alertsv1.AlertEvent) alertEventView {
	if event == nil {
		return alertEventView{}
	}
	return alertEventView{ID: event.GetId(), RuleID: event.GetAlertRuleId(), RuleName: event.GetAlertRuleName(), Severity: enumName(event.GetSeverity().String(), "ALERT_SEVERITY_"), Status: enumName(event.GetStatus().String(), "ALERT_EVENT_STATUS_"), MetricValue: event.GetMetricValue(), Threshold: event.GetThreshold(), FiredAt: alertTimestamp(event.GetFiredAt()), AcknowledgedAt: alertTimestamp(event.GetAcknowledgedAt()), AcknowledgedBy: event.GetAcknowledgedBy(), ResolvedAt: alertTimestamp(event.GetResolvedAt()), NotificationCount: event.GetNotificationCount()}
}

func printAlertEvent(cmd *cobra.Command, item alertEventView) error {
	if handled, err := cmdutil.PrintStructured(cmd, item); handled || err != nil {
		return err
	}
	return printAlertEvents(cmd, []alertEventView{item})
}

func printAlertEvents(cmd *cobra.Command, items []alertEventView) error {
	if handled, err := cmdutil.PrintStructured(cmd, map[string]any{"events": items}); handled || err != nil {
		return err
	}
	if len(items) == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "No alert events found.")
		return nil
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		rows = append(rows, []string{item.ID, item.RuleName, item.Severity, item.Status, strconv.FormatFloat(item.MetricValue, 'f', -1, 64), item.FiredAt})
	}
	printer.Table([]string{"ID", "RULE", "SEVERITY", "STATUS", "VALUE", "FIRED"}, rows)
	return nil
}

func alertTimestamp(value *timestamppb.Timestamp) string {
	if value == nil {
		return ""
	}
	return value.AsTime().UTC().Format(time.RFC3339)
}
