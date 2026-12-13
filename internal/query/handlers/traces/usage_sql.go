package traces

import "fmt"

// Store each wide extraction expression only once, in the inner SELECT. The
// ClickHouse analyzer inlines WITH aliases and would otherwise duplicate the
// entire attribute lookup on every reference to calls or parents.
func usageRecordsSQL() string {
	return fmt.Sprintf("groupArrayIf(tuple(SpanId,ParentSpanId,%s,%s,%s,%s,%s), SpanName != 'gateway.response.process') AS raw_usage", nullablePriceSQL("SpanAttributes", costAttrs), inputTokensSQL(), outputTokensSQL(), cacheReadTokensSQL(), reasoningTokensSQL())
}

// usageRollupSQL supplies the stored-price counterpart of modelusage.Attribute
// to trend, session and user aggregations. A catalog.read estimate is explicitly
// a present-day approximation, so it is never added to historical time series.
//
// Collect only ids and numeric measurements, keeping a single observation for
// each nonempty span id. The two ancestor sets identify mirrored cost and token
// measurements independently. Each fold doubles the distance to the next
// ancestor, covering the whole trace in at most ceil(log2(n+1)) passes. Index
// zero ends the path, including for disconnected and partially sampled traces.
func usageRollupSQL(inner string) string {
	// Keep the stages as projections. WITH aliases expand textually, so
	// writing these as a single expression imposes high analyzer overhead.
	project := func(drop, expr string) {
		inner = "SELECT * EXCEPT(" + drop + "), " + expr + " FROM (" + inner + ")"
	}
	project("raw_usage", `arraySort(r -> (r.1,isNull(r.3),-(r.4+r.5)),raw_usage) AS records`)
	project("records", `arrayFilter((r,n)->r.1='' OR n=1,records,arrayEnumerateUniq(records.1)) AS calls`)
	inner = `SELECT *, arrayMap(r->if(r.2='',toUInt64(0),indexOfAssumeSorted(calls.1,r.2)),calls) AS parents FROM (` + inner + `)`
	project("parents", `arrayFold((s,step) -> (
				arrayMap(i -> s.1[i],s.1),
				arrayDistinct(arrayConcat(s.2,arrayMap(i -> s.1[i],s.2))),
				arrayDistinct(arrayConcat(s.3,arrayMap(i -> s.1[i],s.3)))
			),
			range(toUInt64(ceil(log2(length(calls)+1)))),
			(parents,
			 arrayDistinct(arrayFilter((p,r) -> isNotNull(r.3),parents,calls)),
			 arrayDistinct(arrayFilter((p,r) -> (r.4+r.5)>0,parents,calls)))
		) AS ancestors`)
	project("calls,ancestors", `
		toFloat64(arraySum((r,i)->if(has(ancestors.2,i),0,ifNull(r.3,0)),calls,arrayEnumerate(calls))) AS cost,
		arrayFilter((r,i)->NOT has(ancestors.3,i),calls,arrayEnumerate(calls)) AS token_calls`)
	project("token_calls", `
		toFloat64(arraySum(token_calls.4)) AS input_tokens,
		toFloat64(arraySum(token_calls.5)) AS output_tokens,
		toFloat64(arraySum(token_calls.6)) AS cached_tokens,
		toFloat64(arraySum(token_calls.7)) AS reasoning_tokens`)
	return inner
}
