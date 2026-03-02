package alerts

import (
	"context"
	"database/sql"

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
		Name:            "High Hourly Cost",
		Description:     "API costs exceeding hourly threshold",
		Category:        "cost",
		Severity:        "warning",
		Metric:          "hourly_cost",
		Operator:        ">",
		Threshold:       100,
		DurationSeconds: 600,
	},
	{
		Key:             "cost_limit_reached",
		Name:            "Cost Limit Reached",
		Description:     "Accumulated cost has reached the budget limit",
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

// SeedBuiltinRules inserts built-in rules for a tenant, skipping any that
// already exist (matched by builtin_key).
func SeedBuiltinRules(ctx context.Context, store AlertStore, tenantID string) (int32, error) {
	var seeded int32

	for _, b := range builtinGatewayAlerts {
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
			Enabled:         true,
		}

		if err := store.CreateAlertRule(ctx, record); err != nil {
			return seeded, err
		}
		seeded++
	}

	return seeded, nil
}
