package alerts

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	alertsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/alerts/v1"
	"github.com/spf13/cobra"
)

type ruleDefinition struct {
	Name            *string        `json:"name" yaml:"name"`
	Description     *string        `json:"description" yaml:"description"`
	Category        *string        `json:"category" yaml:"category"`
	Severity        *string        `json:"severity" yaml:"severity"`
	Metric          *string        `json:"metric" yaml:"metric"`
	Operator        *string        `json:"operator" yaml:"operator"`
	Threshold       *float64       `json:"threshold" yaml:"threshold"`
	DurationSeconds *int32         `json:"duration_seconds" yaml:"duration_seconds"`
	Filters         map[string]any `json:"filters" yaml:"filters"`
	Enabled         *bool          `json:"enabled" yaml:"enabled"`
	TargetIDs       []string       `json:"target_ids" yaml:"target_ids"`
}

type ruleFlags struct {
	file        string
	name        string
	description string
	category    string
	severity    string
	metric      string
	operator    string
	threshold   float64
	duration    time.Duration
	enabled     bool
	targetIDs   []string
}

type ruleView struct {
	ID              string         `json:"id" yaml:"id"`
	Name            string         `json:"name" yaml:"name"`
	Description     string         `json:"description,omitempty" yaml:"description,omitempty"`
	Category        string         `json:"category" yaml:"category"`
	Severity        string         `json:"severity" yaml:"severity"`
	Metric          string         `json:"metric" yaml:"metric"`
	Operator        string         `json:"operator" yaml:"operator"`
	Threshold       float64        `json:"threshold" yaml:"threshold"`
	DurationSeconds int32          `json:"duration_seconds" yaml:"duration_seconds"`
	Filters         map[string]any `json:"filters,omitempty" yaml:"filters,omitempty"`
	Enabled         bool           `json:"enabled" yaml:"enabled"`
	TargetIDs       []string       `json:"target_ids,omitempty" yaml:"target_ids,omitempty"`
}

func newRulesListCmd() *cobra.Command {
	var (
		category string
		enabled  bool
		limit    int32
	)
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List alert rules",
		Long:  "List metric alert rules with optional category and enabled-state filters.",
		Example: "  evs alerts rules list\n" +
			"  evs alerts rules list --category cost\n" +
			"  evs alerts rules list --enabled -o json",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit <= 0 {
				return fmt.Errorf("--limit must be greater than zero")
			}
			categoryValue, err := parseCategory(category)
			if err != nil {
				return err
			}
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			items := make([]ruleView, 0, limit)
			err = cmdutil.Paginate(alertPageSize, func(pageLimit, offset int32) ([]*alertsv1.AlertRule, error) {
				remaining := limit - int32(len(items))
				if remaining <= 0 {
					return nil, nil
				}
				if pageLimit > remaining {
					pageLimit = remaining
				}
				req := &alertsv1.ListAlertRulesRequest{TenantId: session.TenantID, Limit: pageLimit, Offset: offset}
				if category != "" {
					req.Category = &categoryValue
				}
				if cmd.Flags().Changed("enabled") {
					req.Enabled = &enabled
				}
				resp, err := factory.Alerts().ListAlertRules(cmd.Context(), connect.NewRequest(req))
				if err != nil {
					return nil, err
				}
				return resp.Msg.GetRules(), nil
			}, func(rule *alertsv1.AlertRule) bool {
				items = append(items, makeRuleView(rule))
				return int32(len(items)) < limit
			})
			if err != nil {
				return err
			}
			return printRules(cmd, items)
		},
	}
	cmd.Flags().StringVar(&category, "category", "", "filter by performance, cost, provider, or custom")
	cmd.Flags().BoolVar(&enabled, "enabled", false, "filter by enabled state")
	cmd.Flags().Int32Var(&limit, "limit", 100, "maximum number of rules")
	return cmd
}

func newRulesGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <rule-id>",
		Short: "Show an alert rule",
		Long:  "Get one alert rule with its metric condition, duration, filters, and notification targets.",
		Example: "  evs alerts rules get rule-123\n" +
			"  evs alerts rules get rule-123 -o json\n" +
			"  evs alerts rules get rule-123 -o yaml",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.Alerts().GetAlertRule(cmd.Context(), connect.NewRequest(&alertsv1.GetAlertRuleRequest{Id: args[0], TenantId: session.TenantID}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			return printRule(cmd, makeRuleView(resp.Msg.GetRule()))
		},
	}
}

func newRulesCreateCmd() *cobra.Command {
	flags := ruleFlags{enabled: true}
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an alert rule",
		Long:  "Create an alert rule from a YAML or JSON definition file, with command flags overriding simple fields.",
		Example: "  evs alerts rules create -f latency-rule.yaml\n" +
			"  evs alerts rules create --name high-cost --category cost --severity warning --metric total_cost --operator gt --threshold 10 --duration 5m\n" +
			"  evs alerts rules create -f rule.json --target target-123",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			definition, err := loadRuleDefinition(cmd, flags, true)
			if err != nil {
				return err
			}
			filters, err := toStruct(definition.Filters)
			if err != nil {
				return err
			}
			category, err := parseCategory(value(definition.Category))
			if err != nil {
				return err
			}
			severity, err := parseSeverity(value(definition.Severity))
			if err != nil {
				return err
			}
			operator, err := parseOperator(value(definition.Operator))
			if err != nil {
				return err
			}
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.Alerts().CreateAlertRule(cmd.Context(), connect.NewRequest(&alertsv1.CreateAlertRuleRequest{
				TenantId: session.TenantID, Name: value(definition.Name), Description: value(definition.Description),
				Category: category, Severity: severity, Metric: value(definition.Metric), Operator: operator,
				Threshold: value(definition.Threshold), DurationSeconds: value(definition.DurationSeconds),
				Filters: filters, Enabled: value(definition.Enabled), TargetIds: definition.TargetIDs,
			}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			return printRule(cmd, makeRuleView(resp.Msg.GetRule()))
		},
	}
	addRuleFlags(cmd, &flags, true)
	return cmd
}

func newRulesUpdateCmd() *cobra.Command {
	flags := ruleFlags{}
	cmd := &cobra.Command{
		Use:   "update <rule-id>",
		Short: "Update an alert rule",
		Long:  "Update an alert rule from a YAML or JSON definition file, with command flags overriding simple fields.",
		Example: "  evs alerts rules update rule-123 -f revised-rule.yaml\n" +
			"  evs alerts rules update rule-123 --threshold 2.5 --duration 10m\n" +
			"  evs alerts rules update rule-123 --severity critical",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			definition, err := loadRuleDefinition(cmd, flags, false)
			if err != nil {
				return err
			}
			req := &alertsv1.UpdateAlertRuleRequest{Id: args[0]}
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			req.TenantId = session.TenantID
			req.Name, req.Description, req.Metric = definition.Name, definition.Description, definition.Metric
			req.Threshold, req.DurationSeconds, req.Enabled = definition.Threshold, definition.DurationSeconds, definition.Enabled
			req.TargetIds = definition.TargetIDs
			if definition.Category != nil {
				parsed, err := parseCategory(*definition.Category)
				if err != nil {
					return err
				}
				req.Category = &parsed
			}
			if definition.Severity != nil {
				parsed, err := parseSeverity(*definition.Severity)
				if err != nil {
					return err
				}
				req.Severity = &parsed
			}
			if definition.Operator != nil {
				parsed, err := parseOperator(*definition.Operator)
				if err != nil {
					return err
				}
				req.Operator = &parsed
			}
			if definition.Filters != nil {
				req.Filters, err = toStruct(definition.Filters)
				if err != nil {
					return err
				}
			}
			resp, err := factory.Alerts().UpdateAlertRule(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				return cmdutil.MapError(err)
			}
			return printRule(cmd, makeRuleView(resp.Msg.GetRule()))
		},
	}
	addRuleFlags(cmd, &flags, false)
	return cmd
}

func newRulesDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <rule-id>",
		Short: "Delete an alert rule",
		Long:  "Delete an alert rule permanently after confirmation.",
		Example: "  evs alerts rules delete rule-123\n" +
			"  evs --yes alerts rules delete rule-123",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmdutil.Confirm(cmd, fmt.Sprintf("Delete alert rule %q?", args[0])) {
				return fmt.Errorf("alert rule deletion cancelled")
			}
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			_, err = factory.Alerts().DeleteAlertRule(cmd.Context(), connect.NewRequest(&alertsv1.DeleteAlertRuleRequest{Id: args[0], TenantId: session.TenantID}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			result := map[string]any{"id": args[0], "deleted": true}
			if handled, err := cmdutil.PrintStructured(cmd, result); handled || err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Deleted alert rule %s.\n", args[0])
			return nil
		},
	}
}

func newRulesToggleCmd(enabled bool) *cobra.Command {
	verb := "enable"
	state := "Enabled"
	if !enabled {
		verb = "disable"
		state = "Disabled"
	}
	return &cobra.Command{
		Use:   verb + " <rule-id>",
		Short: verbTitle(verb) + " an alert rule",
		Long:  verbTitle(verb) + " an alert rule without changing its metric condition or targets.",
		Example: "  evs alerts rules " + verb + " rule-123\n" +
			"  evs alerts rules " + verb + " rule-123 -o json",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.Alerts().UpdateAlertRule(cmd.Context(), connect.NewRequest(&alertsv1.UpdateAlertRuleRequest{Id: args[0], TenantId: session.TenantID, Enabled: &enabled}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			if handled, err := cmdutil.PrintStructured(cmd, makeRuleView(resp.Msg.GetRule())); handled || err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s alert rule %s.\n", state, args[0])
			return nil
		},
	}
}

func addRuleFlags(cmd *cobra.Command, flags *ruleFlags, create bool) {
	cmd.Flags().StringVarP(&flags.file, "file", "f", "", "YAML or JSON rule definition")
	cmd.Flags().StringVar(&flags.name, "name", "", "rule name")
	cmd.Flags().StringVar(&flags.description, "description", "", "rule description")
	cmd.Flags().StringVar(&flags.category, "category", "", "performance, cost, provider, or custom")
	cmd.Flags().StringVar(&flags.severity, "severity", "", "critical, warning, or info")
	cmd.Flags().StringVar(&flags.metric, "metric", "", "metric name")
	cmd.Flags().StringVar(&flags.operator, "operator", "", "gt, lt, gte, or lte")
	cmd.Flags().Float64Var(&flags.threshold, "threshold", 0, "metric threshold")
	cmd.Flags().DurationVar(&flags.duration, "duration", 0, "condition duration, such as 5m")
	cmd.Flags().BoolVar(&flags.enabled, "enabled", create, "enable the rule")
	cmd.Flags().StringSliceVar(&flags.targetIDs, "target", nil, "notification target ID; repeat for more targets")
}

func loadRuleDefinition(cmd *cobra.Command, flags ruleFlags, create bool) (ruleDefinition, error) {
	var definition ruleDefinition
	if err := readDefinition(flags.file, &definition); err != nil {
		return definition, err
	}
	if cmd.Flags().Changed("name") {
		definition.Name = &flags.name
	}
	if cmd.Flags().Changed("description") {
		definition.Description = &flags.description
	}
	if cmd.Flags().Changed("category") {
		definition.Category = &flags.category
	}
	if cmd.Flags().Changed("severity") {
		definition.Severity = &flags.severity
	}
	if cmd.Flags().Changed("metric") {
		definition.Metric = &flags.metric
	}
	if cmd.Flags().Changed("operator") {
		definition.Operator = &flags.operator
	}
	if cmd.Flags().Changed("threshold") {
		definition.Threshold = &flags.threshold
	}
	if cmd.Flags().Changed("duration") {
		seconds := int32(flags.duration / time.Second)
		definition.DurationSeconds = &seconds
	}
	if cmd.Flags().Changed("enabled") || create && definition.Enabled == nil {
		definition.Enabled = &flags.enabled
	}
	if cmd.Flags().Changed("target") {
		definition.TargetIDs = flags.targetIDs
	}
	if !create {
		if flags.file == "" && !anyRuleFlagChanged(cmd) {
			return definition, fmt.Errorf("provide -f or at least one field flag")
		}
		return definition, nil
	}
	for _, field := range []struct {
		value *string
		name  string
	}{{definition.Name, "name"}, {definition.Category, "category"}, {definition.Severity, "severity"}, {definition.Metric, "metric"}, {definition.Operator, "operator"}} {
		if field.value == nil || *field.value == "" {
			return definition, fmt.Errorf("%s is required in the definition or as --%s", field.name, field.name)
		}
	}
	if definition.Threshold == nil {
		return definition, fmt.Errorf("threshold is required in the definition or as --threshold")
	}
	if definition.DurationSeconds == nil {
		return definition, fmt.Errorf("duration_seconds is required in the definition or as --duration")
	}
	return definition, nil
}

func anyRuleFlagChanged(cmd *cobra.Command) bool {
	for _, name := range []string{"name", "description", "category", "severity", "metric", "operator", "threshold", "duration", "enabled", "target"} {
		if cmd.Flags().Changed(name) {
			return true
		}
	}
	return false
}

func makeRuleView(rule *alertsv1.AlertRule) ruleView {
	if rule == nil {
		return ruleView{}
	}
	filters := map[string]any(nil)
	if rule.GetFilters() != nil {
		filters = rule.GetFilters().AsMap()
	}
	return ruleView{
		ID: rule.GetId(), Name: rule.GetName(), Description: rule.GetDescription(),
		Category: enumName(rule.GetCategory().String(), "ALERT_CATEGORY_"),
		Severity: enumName(rule.GetSeverity().String(), "ALERT_SEVERITY_"),
		Metric:   rule.GetMetric(), Operator: enumName(rule.GetOperator().String(), "COMPARISON_OPERATOR_"),
		Threshold: rule.GetThreshold(), DurationSeconds: rule.GetDurationSeconds(), Filters: filters,
		Enabled: rule.GetEnabled(), TargetIDs: rule.GetTargetIds(),
	}
}

func printRules(cmd *cobra.Command, items []ruleView) error {
	if handled, err := cmdutil.PrintStructured(cmd, map[string]any{"rules": items}); handled || err != nil {
		return err
	}
	if len(items) == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "No alert rules found. Create one with evs alerts rules create -f rule.yaml.")
		return nil
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		rows = append(rows, []string{item.ID, item.Name, item.Severity, item.Metric, item.Operator, strconv.FormatFloat(item.Threshold, 'f', -1, 64), strconv.FormatBool(item.Enabled)})
	}
	printer.Table([]string{"ID", "NAME", "SEVERITY", "METRIC", "OPERATOR", "THRESHOLD", "ENABLED"}, rows)
	return nil
}

func printRule(cmd *cobra.Command, item ruleView) error {
	if handled, err := cmdutil.PrintStructured(cmd, item); handled || err != nil {
		return err
	}
	return printRules(cmd, []ruleView{item})
}

func verbTitle(value string) string {
	return strings.ToUpper(value[:1]) + value[1:]
}

func value[T any](pointer *T) T {
	var zero T
	if pointer == nil {
		return zero
	}
	return *pointer
}
