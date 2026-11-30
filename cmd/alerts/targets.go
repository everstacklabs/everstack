package alerts

import (
	"fmt"
	"strconv"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	alertsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/alerts/v1"
	"github.com/spf13/cobra"
)

type targetDefinition struct {
	Name               *string        `json:"name" yaml:"name"`
	Type               *string        `json:"type" yaml:"type"`
	ChannelConfigID    *string        `json:"channel_config_id" yaml:"channel_config_id"`
	PlatformChannelRef *string        `json:"platform_channel_ref" yaml:"platform_channel_ref"`
	WebhookURL         *string        `json:"webhook_url" yaml:"webhook_url"`
	WebhookHeaders     map[string]any `json:"webhook_headers" yaml:"webhook_headers"`
	EmailAddresses     []string       `json:"email_addresses" yaml:"email_addresses"`
	MinSeverity        *string        `json:"min_severity" yaml:"min_severity"`
	Enabled            *bool          `json:"enabled" yaml:"enabled"`
}

type targetView struct {
	ID               string   `json:"id" yaml:"id"`
	Name             string   `json:"name" yaml:"name"`
	Type             string   `json:"type" yaml:"type"`
	ChannelConfigID  string   `json:"channel_config_id,omitempty" yaml:"channel_config_id,omitempty"`
	ChannelReference string   `json:"platform_channel_ref,omitempty" yaml:"platform_channel_ref,omitempty"`
	WebhookURL       string   `json:"webhook_url,omitempty" yaml:"webhook_url,omitempty"`
	EmailAddresses   []string `json:"email_addresses,omitempty" yaml:"email_addresses,omitempty"`
	MinSeverity      string   `json:"min_severity" yaml:"min_severity"`
	Enabled          bool     `json:"enabled" yaml:"enabled"`
}

func newTargetsListCmd() *cobra.Command {
	var (
		targetType string
		limit      int32
	)
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List notification targets",
		Long:  "List alert delivery targets with webhook URLs and header values masked.",
		Example: "  evs alerts targets list\n" +
			"  evs alerts targets list --type webhook\n" +
			"  evs alerts targets list -o json",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit <= 0 {
				return fmt.Errorf("--limit must be greater than zero")
			}
			parsedType, err := parseTargetType(targetType)
			if err != nil && targetType != "" {
				return err
			}
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			items := make([]targetView, 0, limit)
			err = cmdutil.Paginate(alertPageSize, func(pageLimit, offset int32) ([]*alertsv1.NotificationTarget, error) {
				remaining := limit - int32(len(items))
				if remaining <= 0 {
					return nil, nil
				}
				if pageLimit > remaining {
					pageLimit = remaining
				}
				req := &alertsv1.ListNotificationTargetsRequest{TenantId: session.TenantID, Limit: pageLimit, Offset: offset}
				if targetType != "" {
					req.TargetType = &parsedType
				}
				resp, err := factory.Alerts().ListNotificationTargets(cmd.Context(), connect.NewRequest(req))
				if err != nil {
					return nil, err
				}
				return resp.Msg.GetTargets(), nil
			}, func(target *alertsv1.NotificationTarget) bool {
				items = append(items, makeTargetView(target))
				return int32(len(items)) < limit
			})
			if err != nil {
				return err
			}
			return printTargets(cmd, items)
		},
	}
	cmd.Flags().StringVar(&targetType, "type", "", "filter by channel, webhook, or email")
	cmd.Flags().Int32Var(&limit, "limit", 100, "maximum number of targets")
	return cmd
}

func newTargetsGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <target-id>",
		Short: "Show a notification target",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.Alerts().GetNotificationTarget(cmd.Context(), connect.NewRequest(&alertsv1.GetNotificationTargetRequest{Id: args[0], TenantId: session.TenantID}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			return printTarget(cmd, makeTargetView(resp.Msg.GetTarget()))
		},
	}
}

func newTargetsCreateCmd() *cobra.Command {
	var (
		file               string
		name               string
		targetType         string
		channelConfigID    string
		platformChannelRef string
		emails             []string
		minSeverity        string
		enabled            bool
		webhookURLFile     string
		webhookHeadersFile string
	)
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a notification target",
		Long:  "Create a notification target from a YAML or JSON definition; webhook secrets are read from stdin or dedicated files.",
		Example: "  evs alerts targets create --name on-call --type email --email ops@example.com\n" +
			"  evs alerts targets create -f webhook.yaml --webhook-url-file webhook-url.txt --webhook-headers-file headers.yaml\n" +
			"  echo WEBHOOK_URL | evs alerts targets create --name deploys --type webhook",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var definition targetDefinition
			if err := readDefinition(file, &definition); err != nil {
				return err
			}
			if definition.WebhookURL != nil || len(definition.WebhookHeaders) > 0 {
				return fmt.Errorf("webhook secrets cannot be stored in the target definition; use --webhook-url-file, --webhook-headers-file, or stdin")
			}
			if cmd.Flags().Changed("name") {
				definition.Name = &name
			}
			if cmd.Flags().Changed("type") {
				definition.Type = &targetType
			}
			if cmd.Flags().Changed("channel-config-id") {
				definition.ChannelConfigID = &channelConfigID
			}
			if cmd.Flags().Changed("platform-channel-ref") {
				definition.PlatformChannelRef = &platformChannelRef
			}
			if cmd.Flags().Changed("email") {
				definition.EmailAddresses = emails
			}
			if cmd.Flags().Changed("min-severity") {
				definition.MinSeverity = &minSeverity
			}
			if cmd.Flags().Changed("enabled") || definition.Enabled == nil {
				definition.Enabled = &enabled
			}
			if definition.Name == nil || *definition.Name == "" {
				return fmt.Errorf("name is required in the definition or as --name")
			}
			if definition.Type == nil || *definition.Type == "" {
				return fmt.Errorf("type is required in the definition or as --type")
			}
			parsedType, err := parseTargetType(*definition.Type)
			if err != nil {
				return err
			}
			severity := alertsv1.AlertSeverity_ALERT_SEVERITY_WARNING
			if definition.MinSeverity != nil {
				severity, err = parseSeverity(*definition.MinSeverity)
				if err != nil {
					return err
				}
			}
			var webhookURL string
			var headers map[string]any
			if parsedType == alertsv1.NotificationTargetType_NOTIFICATION_TARGET_TYPE_WEBHOOK {
				webhookURL, err = readSecret(cmd, webhookURLFile, "Webhook URL: ")
				if err != nil {
					return err
				}
				if webhookURL == "" {
					return fmt.Errorf("webhook URL is required on stdin or with --webhook-url-file")
				}
				if webhookHeadersFile != "" {
					if err := readDefinition(webhookHeadersFile, &headers); err != nil {
						return err
					}
				}
			}
			headerStruct, err := toStruct(headers)
			if err != nil {
				return err
			}
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			req := &alertsv1.CreateNotificationTargetRequest{
				TenantId: session.TenantID, Name: *definition.Name, TargetType: parsedType,
				ChannelConfigId: definition.ChannelConfigID, PlatformChannelRef: definition.PlatformChannelRef,
				EmailAddresses: definition.EmailAddresses, MinSeverity: severity, Enabled: value(definition.Enabled),
				WebhookHeaders: headerStruct,
			}
			if webhookURL != "" {
				req.WebhookUrl = &webhookURL
			}
			resp, err := factory.Alerts().CreateNotificationTarget(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				secrets := []string{webhookURL}
				for _, item := range headers {
					secrets = append(secrets, fmt.Sprint(item))
				}
				return redactError(err, secrets...)
			}
			return printTarget(cmd, makeTargetView(resp.Msg.GetTarget()))
		},
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", "YAML or JSON target definition without secrets")
	cmd.Flags().StringVar(&name, "name", "", "target name")
	cmd.Flags().StringVar(&targetType, "type", "", "channel, webhook, or email")
	cmd.Flags().StringVar(&channelConfigID, "channel-config-id", "", "Everstack channel configuration ID")
	cmd.Flags().StringVar(&platformChannelRef, "platform-channel-ref", "", "platform channel reference")
	cmd.Flags().StringSliceVar(&emails, "email", nil, "email address; repeat for more recipients")
	cmd.Flags().StringVar(&minSeverity, "min-severity", "", "critical, warning, or info")
	cmd.Flags().BoolVar(&enabled, "enabled", true, "enable the target")
	cmd.Flags().StringVar(&webhookURLFile, "webhook-url-file", "", "file containing the webhook URL")
	cmd.Flags().StringVar(&webhookHeadersFile, "webhook-headers-file", "", "YAML or JSON file containing webhook headers")
	return cmd
}

func newTargetsUpdateCmd() *cobra.Command {
	var name, targetType, channelConfigID, platformChannelRef, minSeverity, webhookURLFile, webhookHeadersFile string
	var emails []string
	var enabled bool
	cmd := &cobra.Command{
		Use:   "update <target-id>",
		Short: "Update a notification target",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !anyTargetUpdateFlagChanged(cmd) {
				return fmt.Errorf("provide at least one field flag")
			}
			req := &alertsv1.UpdateNotificationTargetRequest{Id: args[0]}
			if cmd.Flags().Changed("name") {
				req.Name = &name
			}
			if cmd.Flags().Changed("type") {
				parsed, err := parseTargetType(targetType)
				if err != nil {
					return err
				}
				req.TargetType = &parsed
			}
			if cmd.Flags().Changed("channel-config-id") {
				req.ChannelConfigId = &channelConfigID
			}
			if cmd.Flags().Changed("platform-channel-ref") {
				req.PlatformChannelRef = &platformChannelRef
			}
			if cmd.Flags().Changed("email") {
				req.EmailAddresses = emails
			}
			if cmd.Flags().Changed("min-severity") {
				parsed, err := parseSeverity(minSeverity)
				if err != nil {
					return err
				}
				req.MinSeverity = &parsed
			}
			if cmd.Flags().Changed("enabled") {
				req.Enabled = &enabled
			}
			var webhookURL string
			var headers map[string]any
			var err error
			if cmd.Flags().Changed("webhook-url-file") {
				if strings.TrimSpace(webhookURLFile) == "" {
					return fmt.Errorf("webhook URL file must contain a non-empty URL")
				}
				webhookURL, err = readSecret(cmd, webhookURLFile, "Webhook URL: ")
				if err != nil {
					return err
				}
				if webhookURL == "" {
					return fmt.Errorf("webhook URL file must contain a non-empty URL")
				}
				req.WebhookUrl = &webhookURL
			}
			if cmd.Flags().Changed("webhook-headers-file") {
				if err := readDefinition(webhookHeadersFile, &headers); err != nil {
					return err
				}
				req.WebhookHeaders, err = toStruct(headers)
				if err != nil {
					return err
				}
			}
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			req.TenantId = session.TenantID
			resp, err := factory.Alerts().UpdateNotificationTarget(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				secrets := []string{webhookURL}
				for _, value := range headers {
					secrets = append(secrets, fmt.Sprint(value))
				}
				return redactError(err, secrets...)
			}
			return printTarget(cmd, makeTargetView(resp.Msg.GetTarget()))
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "target name")
	cmd.Flags().StringVar(&targetType, "type", "", "channel, webhook, or email")
	cmd.Flags().StringVar(&channelConfigID, "channel-config-id", "", "Everstack channel configuration ID")
	cmd.Flags().StringVar(&platformChannelRef, "platform-channel-ref", "", "platform channel reference")
	cmd.Flags().StringSliceVar(&emails, "email", nil, "email address; repeat for more recipients")
	cmd.Flags().StringVar(&minSeverity, "min-severity", "", "critical, warning, or info")
	cmd.Flags().BoolVar(&enabled, "enabled", true, "enable the target")
	cmd.Flags().StringVar(&webhookURLFile, "webhook-url-file", "", "file containing the webhook URL")
	cmd.Flags().StringVar(&webhookHeadersFile, "webhook-headers-file", "", "YAML or JSON file containing webhook headers")
	return cmd
}

func anyTargetUpdateFlagChanged(cmd *cobra.Command) bool {
	for _, name := range []string{"name", "type", "channel-config-id", "platform-channel-ref", "email", "min-severity", "enabled", "webhook-url-file", "webhook-headers-file"} {
		if cmd.Flags().Changed(name) {
			return true
		}
	}
	return false
}

func newTargetsDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <target-id>",
		Short: "Delete a notification target",
		Long:  "Delete an alert notification target permanently after confirmation.",
		Example: "  evs alerts targets delete target-123\n" +
			"  evs --yes alerts targets delete target-123",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmdutil.Confirm(cmd, fmt.Sprintf("Delete notification target %q?", args[0])) {
				return fmt.Errorf("notification target deletion cancelled")
			}
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			_, err = factory.Alerts().DeleteNotificationTarget(cmd.Context(), connect.NewRequest(&alertsv1.DeleteNotificationTargetRequest{Id: args[0], TenantId: session.TenantID}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			result := map[string]any{"id": args[0], "deleted": true}
			if handled, err := cmdutil.PrintStructured(cmd, result); handled || err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Deleted notification target %s.\n", args[0])
			return nil
		},
	}
}

func newTargetsTestCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "test <target-id>",
		Short: "Send a test notification",
		Long:  "Ask Everstack to deliver a test notification through one configured target.",
		Example: "  evs alerts targets test target-123\n" +
			"  evs alerts targets test target-123 -o json",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.Alerts().TestNotificationTarget(cmd.Context(), connect.NewRequest(&alertsv1.TestNotificationTargetRequest{Id: args[0], TenantId: session.TenantID}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			result := map[string]any{"id": args[0], "success": resp.Msg.GetSuccess(), "message": resp.Msg.GetMessage()}
			if handled, err := cmdutil.PrintStructured(cmd, result); handled || err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), resp.Msg.GetMessage())
			return nil
		},
	}
}

func makeTargetView(target *alertsv1.NotificationTarget) targetView {
	if target == nil {
		return targetView{}
	}
	return targetView{
		ID: target.GetId(), Name: target.GetName(), Type: enumName(target.GetTargetType().String(), "NOTIFICATION_TARGET_TYPE_"),
		ChannelConfigID: target.GetChannelConfigId(), ChannelReference: target.GetPlatformChannelRef(),
		WebhookURL: maskURL(target.GetWebhookUrl()), EmailAddresses: target.GetEmailAddresses(),
		MinSeverity: enumName(target.GetMinSeverity().String(), "ALERT_SEVERITY_"), Enabled: target.GetEnabled(),
	}
}

func printTargets(cmd *cobra.Command, items []targetView) error {
	if handled, err := cmdutil.PrintStructured(cmd, map[string]any{"targets": items}); handled || err != nil {
		return err
	}
	if len(items) == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "No notification targets found. Create one with evs alerts targets create.")
		return nil
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		destination := item.WebhookURL
		if destination == "" && len(item.EmailAddresses) > 0 {
			destination = fmt.Sprintf("%d email address(es)", len(item.EmailAddresses))
		}
		if destination == "" {
			destination = item.ChannelReference
		}
		rows = append(rows, []string{item.ID, item.Name, item.Type, item.MinSeverity, strconv.FormatBool(item.Enabled), destination})
	}
	printer.Table([]string{"ID", "NAME", "TYPE", "MIN SEVERITY", "ENABLED", "DESTINATION"}, rows)
	return nil
}

func printTarget(cmd *cobra.Command, item targetView) error {
	if handled, err := cmdutil.PrintStructured(cmd, item); handled || err != nil {
		return err
	}
	return printTargets(cmd, []targetView{item})
}
