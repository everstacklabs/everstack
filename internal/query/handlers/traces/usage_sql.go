package traces

import "fmt"

// A partial amount is a lower bound. Retain the missing-price flag beside
// this value in both dashboard rollups and the alert window.
func storedPriceOrSubtotalSQL() string {
	return fmt.Sprintf(`coalesce(%s,
		arrayFirstOrNull(v -> isFinite(v) AND v>0 AND SpanAttributes['cost.unpriced']='true',
			[toFloat64OrNull(trimBoth(SpanAttributes['cost.known_subtotal_usd']))]))`,
		nullablePriceSQL("SpanAttributes", costAttrs))
}

// Store each wide extraction expression only once, in the inner SELECT. The
// ClickHouse analyzer inlines WITH aliases and would otherwise duplicate the
// entire attribute lookup on every reference to calls or parents.
func usageRecordsSQL() string {
	// A response formatter contributes no measurements. Keep both IDs so
	// that it cannot disconnect a priced wrapper from its provider.
	// Fields 5 and 6 distinguish model usage without a price from other
	// counters, and explicit missing prices from an absence of any evidence.
	return fmt.Sprintf(`groupArray(if(SpanName = 'gateway.response.process',
		tuple(SpanId,ParentSpanId,NULL,tuple(0,0,0,0,0,0),0,0),
		tuple(SpanId,ParentSpanId,%s,
			%s, %s OR startsWith(lower(SpanName),'agent.turn.') OR %s!='',
			SpanAttributes['cost.unpriced']='true'))) AS raw_usage`,
		storedPriceOrSubtotalSQL(), tokenUsageSQL(nil, nil, nil), isGenerationSpanSQL, modelSQL())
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
	// Sort by ID and quality independently. The first price and token
	// partition for each ID occupy the same position. Preserve anonymous
	// rows as individual calls. Avoid a second sort in the common case.
	project("raw_usage", `arraySort(r -> (r.1,isNull(r.3),if(isNull(r.3),NOT r.6,r.6),-r.4.5), raw_usage) AS price_order,
		if(arrayUniq(raw_usage.1)=length(raw_usage), [],
			arraySort(r -> (r.1,NOT r.4.6,r.4.5=0,r.4.1+r.4.2!=r.4.5,-r.4.5),raw_usage)) AS token_order`)
	project("price_order,token_order", `if(empty(token_order),price_order,
		arrayMap((p,t) -> if(p.1!='' AND p.1=t.1,
			tuple(p.1,p.2,p.3,t.4,p.5 OR t.5,p.6),p),price_order,token_order)) AS records`)
	project("records", `arrayFilter((r,n)->r.1='' OR n=1,records,arrayEnumerateUniq(records.1)) AS calls`)
	inner = withUsageAncestors(inner, "r.4.6")
	project("ancestors", `
		arrayMap((r,i)->isNotNull(r.3) AND NOT has(ancestors.2,i),calls,arrayEnumerate(calls)) AS priced,
		arrayMap((r,i)->r.6 OR (r.5 AND r.4.6 AND isNull(r.3)
			AND NOT has(ancestors.2,i) AND NOT has(ancestors.3,i)),calls,arrayEnumerate(calls)) AS missing,
		arrayFilter((r,i)->NOT has(ancestors.3,i),calls,arrayEnumerate(calls)) AS token_calls`)
	// Only selected complete prices cover missing children. Walk their
	// parent links in powers of two. At the same time, suppress a wrapper's
	// missing marker if a more specific missing child is present.
	project("parents", `arrayFold((s,step) -> (
			arrayMap(i -> s.1[i],s.1),
			arrayDistinct(arrayConcat(s.2,arrayMap(i -> s.1[i],s.2))),
			arrayMap((v,i) -> v OR s.3[i],s.3,s.1)
		),
		range(toUInt64(ceil(log2(length(calls)+1)))),
		(parents,
		 arrayDistinct(arrayFilter((p,m)->m,parents,missing)),
		 arrayMap(p -> priced[p] AND NOT calls.6[p],parents))
	) AS coverage`)
	project("calls,priced,missing,coverage", `
		toFloat64(arraySum((r,p)->if(p,ifNull(r.3,0),0),calls,priced)) AS cost,
		arrayCount(p->p,priced) AS priced_spans,
		arrayCount((m,i)->m AND NOT has(coverage.2,i) AND NOT coverage.3[i],missing,arrayEnumerate(calls)) AS unpriced_spans`)
	project("token_calls", `
		toFloat64(arraySum(token_calls.4.1)) AS input_tokens,
		toFloat64(arraySum(token_calls.4.2)) AS output_tokens,
		toFloat64(arraySum(token_calls.4.3)) AS cached_tokens,
		toFloat64(arraySum(token_calls.4.4)) AS reasoning_tokens,
		toFloat64(arraySum(token_calls.4.5)) AS reported_tokens`)
	return inner
}

// withUsageAncestors expects one sorted calls array per trace. The first
// three fields are span ID, parent ID and nullable price. The last fields
// differ between alerts and token rollups. hasUsage is a fixed SQL
// expression on a tuple r, never a filter supplied by a user.
func withUsageAncestors(inner, hasUsage string) string {
	return fmt.Sprintf(`SELECT *, arrayFold((s,step) -> (
				arrayMap(i -> s.1[i],s.1),
				arrayDistinct(arrayConcat(s.2,arrayMap(i -> s.1[i],s.2))),
				arrayDistinct(arrayConcat(s.3,arrayMap(i -> s.1[i],s.3)))
			),
			range(toUInt64(ceil(log2(length(calls)+1)))),
			(parents,
			 arrayDistinct(arrayFilter((p,r) -> isNotNull(r.3),parents,calls)),
			 arrayDistinct(arrayFilter((p,r) -> %s,parents,calls)))
		) AS ancestors FROM (
			SELECT *, arrayMap(r->if(r.2='',toUInt64(0),indexOfAssumeSorted(calls.1,r.2)),calls) AS parents
			FROM (%s)
		)`, hasUsage, inner)
}
