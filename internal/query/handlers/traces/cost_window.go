package traces

import (
	"fmt"
	"strings"
	"time"
)

// GenerationCostsSQL selects one stored measurement per model attempt in
// [start,end). Only a generation supplies the timestamp and dimensions of a
// call. Keep the other spans for ancestry. Apply model/provider filters to
// individual calls after removing wrappers, so neither a retry nor a nested
// provider can move its cost onto a differently labelled parent.
func GenerationCostsSQL(tenant string, start, end time.Time, model, provider, environment string) (string, []any) {
	scope, tenantArgs := tenantBridgeFilter(tenant)
	filters := []string{"1"}
	var args []any
	add := func(col, value string) {
		if value != "" {
			filters = append(filters, col+" = ?")
			args = append(args, value)
		}
	}
	add(modelSQL(), model)
	add(providerSQL(), provider)
	add(environmentSQL, environment)
	args = append(args, tenantArgs...)
	args = append(args, start.UnixNano(), end.UnixNano())

	// Bound the graph by tenant and time before collapsing replays. Retain
	// only identifiers, a price, and two flags for each span. No request
	// data is brought back to the evaluator.
	graph := fmt.Sprintf(`SELECT TraceId, arraySort(r->r.1,groupArray(tuple(SpanId,parent,price,used,matched))) AS calls
		FROM (
			SELECT TraceId,SpanId,anyIf(ParentSpanId,ParentSpanId!='') AS parent,
				argMaxIf(%s,Timestamp,is_call) AS price,
				maxIf(%s>0 OR %s>0 OR SpanAttributes['cost.unpriced']='true',is_call) AS used,
				max(is_call AND (%s)) AS matched
			FROM (
				SELECT TraceId,SpanId,ParentSpanId,Timestamp,SpanAttributes,ResourceAttributes,
					%s AND NOT startsWith(SpanName,'gateway.') AND NOT startsWith(SpanName,'agent.turn.') AS is_call
				FROM otel_traces
				WHERE (%s) AND Timestamp>=fromUnixTimestamp64Nano(?) AND Timestamp<fromUnixTimestamp64Nano(?) AND TraceId!=''
			)
			GROUP BY TraceId,SpanId
		) GROUP BY TraceId HAVING max(matched)>0`,
		nullablePriceSQL("SpanAttributes", costAttrs), inputTokensSQL(), outputTokensSQL(), strings.Join(filters, " AND "), isGenerationSpanSQL, scope)
	return `SELECT TraceId, hit.1 AS SpanId, hit.3 AS cost, hit.4 AS had_usage
		FROM (` + withUsageAncestors(graph, "r.4") + `)
		ARRAY JOIN arrayFilter((r,i)->r.5 AND NOT has(ancestors.2,i) AND NOT has(ancestors.3,i),
			calls,arrayEnumerate(calls)) AS hit`, args
}
