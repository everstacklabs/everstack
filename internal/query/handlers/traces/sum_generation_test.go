package traces

import (
	"strings"
	"testing"
)

// The data regressions exercise both a wrapper-only trace and a nested
// call with an equally priced sibling in cost_clickhouse_test.go. Also guard
// the performance property independent of a local ClickHouse installation.
func TestMetricsProjectUsageOnlyWhenNeeded(t *testing.T) {
	for name, def := range requestMetrics {
		sql, _ := samplesSQL(levelRequest, metricsWindow{TenantID: "t"}, def.Expr)
		want := strings.Contains(name, "tokens") || strings.Contains(name, "cost")
		if strings.Contains(sql, "raw_usage") != want {
			t.Errorf("%s usage projection should be %v", name, want)
		}
	}
}

// The fragment is inlined into the query text, so a bound placeholder would
// shift every later parameter. Every usage fragment it wraps must be
// placeholder-free, including when widened by tenant semantic mappings.
func TestSumGenerationProducesPlaceholderFreeSQL(t *testing.T) {
	for name, frag := range map[string]string{
		"cost":       nullablePriceSQL("SpanAttributes", costAttrs),
		"aggregates": usageRollupSQL(usageRecordsSQL()),
		"input":      inputTokensSQL(),
		"output":     outputTokensSQL(),
		"total":      totalTokensSQL(),
		"cacheRead":  cacheReadTokensSQL(),
		"reasoning":  reasoningTokensSQL(),
		"mapped":     inputTokensSQL("my_tenant.prompt_tokens"),
	} {
		if got := frag; strings.Contains(got, "?") {
			t.Fatalf("%s rollup contains a bound placeholder and is unsafe to inline: %q", name, got)
		}
	}
}

// Reasoning tokens are billed as output by providers and were previously read
// from a single hard-coded attribute. Keep the aliases registered so a provider
// using the gen_ai semconv name is not silently counted as zero.
func TestReasoningTokensCoversKnownAliases(t *testing.T) {
	got := reasoningTokensSQL()

	for _, attr := range []string{"llm.tokens.reasoning", "gen_ai.usage.reasoning_tokens"} {
		if !strings.Contains(got, attr) {
			t.Fatalf("reasoning fragment does not read %s: %q", attr, got)
		}
	}
}
