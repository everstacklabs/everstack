package alerts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

// BuiltinRule defines a pre-configured alert rule from alerts.yaml.
type BuiltinRule struct {
	Key             string
	Name            string
	Description     string
	Category        string
	Severity        string
	Metric          string
	Operator        string
	Threshold       float64
	DurationSeconds int32
	// Disabled seeds the rule switched off. Rules that notify per event
	// (issue alerts) start off so seeding never starts paging anyone.
	Disabled bool
}

// builtinGatewayAlerts are the gateway-level built-in rules that can be
// evaluated against ClickHouse otel_traces data.
var builtinGatewayAlerts = []BuiltinRule{
	{
		Key:             "high_error_rate",
		Name:            "High Error Rate",
		Description:     "High error rate from LLM providers",
		Category:        "performance",
		Severity:        "warning",
		Metric:          "error_rate",
		Operator:        ">",
		Threshold:       0.05,
		DurationSeconds: 300,
	},
	{
		Key:             "high_latency",
		Name:            "High Response Latency",
		Description:     "High average response latency from LLM providers",
		Category:        "performance",
		Severity:        "warning",
		Metric:          "avg_latency_ms",
		Operator:        ">",
		Threshold:       2000,
		DurationSeconds: 300,
	},
	{
		Key:             "low_throughput",
		Name:            "Low Throughput",
		Description:     "Low request throughput over evaluation window",
		Category:        "performance",
		Severity:        "info",
		Metric:          "request_count",
		Operator:        "<",
		Threshold:       10,
		DurationSeconds: 900,
	},
	{
		Key:             "high_cost",
		Name:            "High API Cost",
		Description:     "Model costs exceed the threshold within the selected time window",
		Category:        "cost",
		Severity:        "warning",
		Metric:          "hourly_cost",
		Operator:        ">",
		Threshold:       100,
		DurationSeconds: 600,
	},
	{
		Key:             "cost_limit_reached",
		Name:            "Critical API Cost",
		Description:     "Model costs exceed the critical threshold within the selected time window",
		Category:        "cost",
		Severity:        "critical",
		Metric:          "hourly_cost",
		Operator:        ">",
		Threshold:       500,
		DurationSeconds: 60,
	},
	{
		Key:             "model_provider_outage",
		Name:            "Model Provider Outage",
		Description:     "LLM provider returning high error rate indicating possible outage",
		Category:        "provider",
		Severity:        "critical",
		Metric:          "error_rate",
		Operator:        ">",
		Threshold:       0.5,
		DurationSeconds: 60,
	},
	{
		Key:             "rate_limit_exceeded",
		Name:            "Rate Limit Hit",
		Description:     "Rate limit exceeded for model provider (high 429 rate)",
		Category:        "provider",
		Severity:        "warning",
		Metric:          "error_rate",
		Operator:        ">",
		Threshold:       0.2,
		DurationSeconds: 60,
	},
}

// builtinOutcomeAlerts are agent-outcome-level built-in rules that query
// the otel_trace_scores table (populated by the auto-scoring pipeline).
// Metric format: score.<aggregation>.<score_name>
var builtinOutcomeAlerts = []BuiltinRule{
	{
		Key:             "low_task_completion",
		Name:            "Low Task Completion Rate",
		Description:     "Agent turns are failing to complete naturally (hitting limits or stalling)",
		Category:        "performance",
		Severity:        "warning",
		Metric:          "score.rate_true.task_completion.finished",
		Operator:        "<",
		Threshold:       0.7,
		DurationSeconds: 600,
	},
	{
		Key:             "high_tool_failure",
		Name:            "High Tool Failure Rate",
		Description:     "Agent tool calls are failing at an elevated rate",
		Category:        "performance",
		Severity:        "warning",
		Metric:          "score.avg.tool_quality.success_rate",
		Operator:        "<",
		Threshold:       0.8,
		DurationSeconds: 600,
	},
	{
		Key:             "agent_looping",
		Name:            "Agent Looping Detected",
		Description:     "Agent is repeatedly making identical tool calls (stuck in a loop)",
		Category:        "performance",
		Severity:        "critical",
		Metric:          "score.rate_true.loop_health.looping",
		Operator:        ">",
		Threshold:       0.1,
		DurationSeconds: 300,
	},
	{
		Key:             "agent_stalling",
		Name:            "Agent Stalling",
		Description:     "Agent turns are ending due to timeouts or max iteration limits",
		Category:        "performance",
		Severity:        "warning",
		Metric:          "score.rate_true.loop_health.stalled",
		Operator:        ">",
		Threshold:       0.2,
		DurationSeconds: 600,
	},
	{
		Key:             "policy_violations",
		Name:            "Policy Compliance Violations",
		Description:     "Agent output is failing policy compliance checks (PII, blocked content)",
		Category:        "custom",
		Severity:        "critical",
		Metric:          "score.rate_false.policy.compliant",
		Operator:        ">",
		Threshold:       0.05,
		DurationSeconds: 300,
	},
	{
		Key:             "low_iteration_efficiency",
		Name:            "Low Iteration Efficiency",
		Description:     "Agent is wasting iterations on retries and errors",
		Category:        "performance",
		Severity:        "warning",
		Metric:          "score.avg.task_completion.efficiency",
		Operator:        "<",
		Threshold:       0.6,
		DurationSeconds: 900,
	},
	{
		Key:             "sandbox_failures",
		Name:            "Sandbox Execution Failures",
		Description:     "Sandbox tool executions are failing at an elevated rate",
		Category:        "performance",
		Severity:        "warning",
		Metric:          "score.avg.sandbox_hygiene.exit_code_rate",
		Operator:        "<",
		Threshold:       0.7,
		DurationSeconds: 600,
	},
}

// builtinRegressionAlerts are eval regression alerts, fired by the eval runner
// when a completed run's scores drop below its baseline.
var builtinRegressionAlerts = []BuiltinRule{
	{
		Key:             "eval_regression",
		Name:            "Eval Score Regression",
		Description:     "An evaluation run's scores have regressed compared to the baseline",
		Category:        "regression",
		Severity:        "warning",
		Metric:          "eval.regression",
		Operator:        ">",
		Threshold:       0,
		DurationSeconds: 0,
	},
}

// Issue alert metrics. They are event-driven: the issues loop
// (internal/issues/issuealerts) evaluates them from the first-seen registry
// and the triage state, never the polling evaluator.
const (
	IssueMetricPrefix    = "issue."
	IssueMetricNew       = "issue.new"
	IssueMetricRegressed = "issue.regressed"
	IssueMetricSpike     = "issue.spike"
)

// Issue alert defaults.
const (
	// DefaultSpikeMinEvents is the fewest events in the window that can be a
	// spike (the issues list's spike rule).
	DefaultSpikeMinEvents = 10
	// DefaultSpikeWindowSeconds is the spike window: an hour against the
	// hour before.
	DefaultSpikeWindowSeconds = 3600
)

// builtinIssueAlerts notify on issue events. Disabled until a tenant turns
// them on.
var builtinIssueAlerts = []BuiltinRule{
	{
		Key:         "issue_new",
		Name:        "New issue",
		Description: "An error group is seen for the first time",
		Category:    "issues",
		Severity:    "warning",
		Metric:      IssueMetricNew,
		Operator:    ">",
		Disabled:    true,
	},
	{
		Key:         "issue_regressed",
		Name:        "Issue regressed",
		Description: "A resolved issue happens again",
		Category:    "issues",
		Severity:    "warning",
		Metric:      IssueMetricRegressed,
		Operator:    ">",
		Disabled:    true,
	},
	{
		Key:             "issue_spike",
		Name:            "Issue spiking",
		Description:     "An issue has at least the threshold of events in the window and 3 times the window before",
		Category:        "issues",
		Severity:        "warning",
		Metric:          IssueMetricSpike,
		Operator:        ">=",
		Threshold:       DefaultSpikeMinEvents,
		DurationSeconds: DefaultSpikeWindowSeconds,
		Disabled:        true,
	},
}

// AllBuiltinRules returns gateway-level, outcome-level, regression and issue built-in rules.
func AllBuiltinRules() []BuiltinRule {
	all := make([]BuiltinRule, 0, len(builtinGatewayAlerts)+len(builtinOutcomeAlerts)+len(builtinRegressionAlerts)+len(builtinIssueAlerts))
	all = append(all, builtinGatewayAlerts...)
	all = append(all, builtinOutcomeAlerts...)
	all = append(all, builtinRegressionAlerts...)
	all = append(all, builtinIssueAlerts...)
	return all
}

// IssueBuiltinRules returns the issue alert built-ins.
func IssueBuiltinRules() []BuiltinRule {
	return append([]BuiltinRule(nil), builtinIssueAlerts...)
}

// SeedBuiltinRules inserts built-in rules for a tenant, skipping any that
// already exist (matched by builtin_key). Seeds gateway-level, outcome-level,
// regression and issue alert rules; each starts enabled unless its
// definition says Disabled.
func SeedBuiltinRules(ctx context.Context, store AlertStore, tenantID string) (int32, error) {
	return seedRules(ctx, store, tenantID, AllBuiltinRules())
}

// PickableBuiltinRules returns the built-in rules a tenant chooses from:
// every built-in except the issue rules, which each tenant already has.
func PickableBuiltinRules() []BuiltinRule {
	all := make([]BuiltinRule, 0, len(builtinGatewayAlerts)+len(builtinOutcomeAlerts)+len(builtinRegressionAlerts))
	all = append(all, builtinGatewayAlerts...)
	all = append(all, builtinOutcomeAlerts...)
	all = append(all, builtinRegressionAlerts...)
	return all
}

// UnknownBuiltinKeyError names a key that is not a built-in rule.
type UnknownBuiltinKeyError struct{ Key string }

func (e *UnknownBuiltinKeyError) Error() string {
	return fmt.Sprintf("%q is not a built-in alert rule", e.Key)
}

// SeedSelectedBuiltinRules inserts the named built-in rules a tenant is
// missing. No keys seeds every built-in, like SeedBuiltinRules. An unknown
// key fails the whole call before anything is written.
func SeedSelectedBuiltinRules(ctx context.Context, store AlertStore, tenantID string, keys []string) (int32, error) {
	if len(keys) == 0 {
		return SeedBuiltinRules(ctx, store, tenantID)
	}
	byKey := make(map[string]BuiltinRule)
	for _, b := range AllBuiltinRules() {
		byKey[b.Key] = b
	}
	picked := make([]BuiltinRule, 0, len(keys))
	seen := make(map[string]bool, len(keys))
	for _, k := range keys {
		b, ok := byKey[k]
		if !ok {
			return 0, &UnknownBuiltinKeyError{Key: k}
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		picked = append(picked, b)
	}
	return seedRules(ctx, store, tenantID, picked)
}

// EnsureIssueRules seeds the issue alert built-ins a tenant is missing,
// switched off, so the alerts page always lists them. Safe to call on every
// read: an existing rule is never touched.
func EnsureIssueRules(ctx context.Context, store AlertStore, tenantID string) (int32, error) {
	return seedRules(ctx, store, tenantID, builtinIssueAlerts)
}

func seedRules(ctx context.Context, store AlertStore, tenantID string, rules []BuiltinRule) (int32, error) {
	ctx = WithEntitlementPass(ctx)
	var seeded int32

	for _, b := range rules {
		existing, err := store.GetAlertRuleByBuiltinKey(ctx, tenantID, b.Key)
		if err != nil {
			return seeded, err
		}
		if existing != nil {
			continue
		}

		record := &AlertRuleRecord{
			ID:              uuid.New().String(),
			TenantID:        tenantID,
			Name:            b.Name,
			Description:     b.Description,
			Category:        b.Category,
			Severity:        b.Severity,
			BuiltinKey:      sql.NullString{String: b.Key, Valid: true},
			Metric:          b.Metric,
			Operator:        b.Operator,
			Threshold:       b.Threshold,
			DurationSeconds: b.DurationSeconds,
			Filters:         []byte("{}"),
			Enabled:         !b.Disabled,
		}

		if record.Enabled {
			if err := CheckRuleCapacity(ctx, store, tenantID); err != nil {
				var capErr *RuleCapError
				if !errors.As(err, &capErr) {
					return seeded, err
				}
				record.Enabled = false
			}
		}

		// Concurrent seeds (two console tabs, the alerts page's own
		// ensure) race between the lookup and the insert; the insert skips
		// a key that appeared meanwhile instead of failing on the unique
		// index.
		created, err := store.CreateBuiltinRuleIfMissing(ctx, record)
		if err != nil {
			return seeded, err
		}
		if created {
			seeded++
		}
	}

	return seeded, nil
}
