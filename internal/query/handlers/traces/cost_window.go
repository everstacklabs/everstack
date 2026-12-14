package traces

import (
	"fmt"
	"strings"
	"time"
)

// UsageWindow scopes an alert to measurements recorded in [Start,End).
// Keep intermediate spans for ancestry, applying dimension filters only
// to the surviving measurements. A nested provider cannot move its cost
// onto a differently labelled wrapper.
type UsageWindow struct {
	Tenant, Model, Provider, Environment string
	Start, End                           time.Time
}

// graph bounds the spans before collapsing replays. Select the filter match
// from the same copy as the measurement. Ranking must not depend on which
// filter is being checked. Without a span ID there is no proof of a replay.
// Each aggregate selects (price, usage, filter match, incomplete price).
// The identity hash only breaks ties between equally detailed copies with
// the same timestamp. It is never used to identify or join requests.
// All SQL fragments come from the fixed queries below.
func (w UsageWindow) graph(eligible, measure, aggregate, hasUsage string) (string, []any) {
	scope, tenantArgs := tenantBridgeFilter(w.Tenant)
	filters := []string{"1"}
	var args []any
	add := func(col, value string) {
		if value != "" {
			filters = append(filters, col+" = ?")
			args = append(args, value)
		}
	}
	add(modelSQL("model.requested"), w.Model)
	add(providerSQL(), w.Provider)
	add(environmentSQL, w.Environment)
	args = append(args, tenantArgs...)
	args = append(args, w.Start.UnixNano(), w.End.UnixNano())

	graph := fmt.Sprintf(`SELECT TraceId, arraySort(r->r.1,groupArray(tuple(SpanId,parent,chosen.1,chosen.2,chosen.3,chosen.4))) AS calls
		FROM (
			SELECT TraceId,SpanId,anyIf(ParentSpanId,ParentSpanId!='') AS parent, %s AS chosen
			FROM (
				SELECT TraceId,SpanId,ParentSpanId,Timestamp,SpanAttributes,ResourceAttributes,
					if(SpanId='',rowNumberInAllBlocks(),0) AS anonymous,
					(%s) AS matched, cityHash64(%s, %s, %s) AS identity_key,
					%s AS eligible, %s AS measurement
				FROM otel_traces
				WHERE (%s) AND Timestamp>=fromUnixTimestamp64Nano(?) AND Timestamp<fromUnixTimestamp64Nano(?) AND TraceId!=''
			)
			GROUP BY TraceId,SpanId,anonymous
		) GROUP BY TraceId HAVING max(chosen.3)>0`,
		aggregate, strings.Join(filters, " AND "), modelSQL("model.requested"), providerSQL(), environmentSQL, eligible, measure, scope)
	return withUsageAncestors(graph, hasUsage), args
}

// GenerationCostsSQL uses only model attempts for the timestamp and
// dimensions of spend. A wrapper may report the same cost significantly later.
// The order matches modelusage.priceRank: complete, partial, missing, empty.
func (w UsageWindow) GenerationCostsSQL() (string, []any) {
	graph, args := w.graph(isGenerationSpanSQL+" AND NOT startsWith(SpanName,'gateway.') AND NOT startsWith(SpanName,'agent.turn.')",
		`tuple(`+storedPriceOrSubtotalSQL()+`,SpanAttributes['cost.unpriced']='true',tupleElement(`+tokenUsageSQL(nil, nil, nil)+`,6))`,
		`argMaxIf(tuple(measurement.1,measurement.2 OR measurement.3,matched,measurement.2),
			(isNotNull(measurement.1),if(isNull(measurement.1),measurement.2,NOT measurement.2),
			 measurement.3,Timestamp,identity_key),eligible)`, "r.4")
	return `SELECT TraceId, hit.1 AS SpanId, hit.3 AS cost, hit.6 OR (isNull(hit.3) AND hit.4) AS incomplete
		FROM (` + graph + `)
		ARRAY JOIN arrayFilter((r,i)->r.5 AND NOT has(ancestors.2,i) AND NOT has(ancestors.3,i),
			calls,arrayEnumerate(calls)) AS hit`, args
}

// TokensSQL selects a single partition per span and does not require a price.
// Cache hits and sampled requests can carry tokens only on a wrapper.
func (w UsageWindow) TokensSQL() (string, []any) {
	graph, args := w.graph("SpanName!='gateway.response.process'", tokenUsageSQL(nil, nil, nil),
		`argMaxIf(tuple(CAST(NULL AS Nullable(Float64)),measurement,matched,0),
			(measurement.6,measurement.5>0,measurement.1+measurement.2=measurement.5,Timestamp,identity_key),eligible)`, "r.4.6")
	return `SELECT TraceId, hit.4.1 AS input_tokens, hit.4.2 AS output_tokens, hit.4.5 AS reported_tokens,
			hit.4.5=0 AS incomplete
		FROM (` + graph + `)
		ARRAY JOIN arrayFilter((r,i)->r.5 AND r.4.6 AND NOT has(ancestors.3,i),calls,arrayEnumerate(calls)) AS hit`, args
}

// SavingsSQL values avoided calls separately from spend. A partial savings
// estimate contributes its known amount only. Keep the missing indicator
// even when a child provides a more specific amount than its parent.
func (w UsageWindow) SavingsSQL() (string, []any) {
	graph, args := w.graph("SpanName!='gateway.response.process'",
		`tuple(arrayFirstOrNull(v->isFinite(v) AND v>=0,[toFloat64OrNull(`+tokenTextSQL([]string{"cost.savings_usd", "cache.savings"})+`)]),
			toUInt64OrZero(SpanAttributes['cost.unpriced_cached_calls'])>0)`,
		`argMaxIf(tuple(measurement.1,measurement.2,matched,measurement.2),
			(isNotNull(measurement.1),if(isNull(measurement.1),measurement.2,NOT measurement.2),Timestamp,identity_key),eligible)`, "r.4")
	return `SELECT TraceId, if(has(ancestors.2,i),NULL,calls.3[i]) AS cost, calls.4[i] AS incomplete
		FROM (` + graph + `)
		ARRAY JOIN arrayEnumerate(calls) AS i
		WHERE calls.5[i] AND (calls.4[i] OR isNotNull(calls.3[i]))`, args
}
