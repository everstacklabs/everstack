package traces

import (
	"fmt"
	"strings"
	"time"
)

// GenerationCostsSQL selects one stored measurement per model attempt in
// [start,end). A gateway wrapper can start outside its call's window or
// repeat the price in another window. Only the actual generation has the
// timestamp and dimensions of the call. Filter before grouping by request so
// a fallback does not move the failed attempt to the winning provider.
func GenerationCostsSQL(tenant string, start, end time.Time, model, provider, environment string) (string, []any) {
	scope, args := tenantBridgeFilter(tenant)
	conditions := []string{scope, "Timestamp >= fromUnixTimestamp64Nano(?)", "Timestamp < fromUnixTimestamp64Nano(?)", isGenerationSpanSQL,
		"NOT startsWith(SpanName,'gateway.')", "NOT startsWith(SpanName,'agent.turn.')", "TraceId != ''"}
	args = append(args, start.UnixNano(), end.UnixNano())
	add := func(col, value string) {
		if value != "" {
			conditions = append(conditions, col+" = ?")
			args = append(args, value)
		}
	}
	add(modelSQL(), model)
	add(providerSQL(), provider)
	add(environmentSQL, environment)
	return fmt.Sprintf(`SELECT TraceId,SpanId,
		argMax(%s,Timestamp) AS cost,
		max(%s>0 OR %s>0 OR SpanAttributes['cost.unpriced']='true') AS had_usage
		FROM otel_traces WHERE %s GROUP BY TraceId,SpanId`,
		nullablePriceSQL("SpanAttributes", costAttrs), inputTokensSQL(), outputTokensSQL(), strings.Join(conditions, " AND ")), args
}
