package traces

import (
	"fmt"
	"strings"

	"github.com/everstacklabs/everstack/internal/telemetry/modelusage"
)

// tokenTextSQL selects the first supplied value, including zero. The inputs
// are the shared alias lists or keys already checked by withExtra.
func tokenTextSQL(keys []string) string {
	if len(keys) == 0 {
		return "''"
	}
	parts := make([]string, 0, len(keys)+1)
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("nullIf(trimBoth(SpanAttributes['%s']),'')", k))
	}
	return "coalesce(" + strings.Join(parts, ",") + ",'')"
}

func cacheTokenKeys(keys []string, bare bool) []string {
	var selected []string
	for _, key := range keys {
		if strings.HasPrefix(key, "cache_") == bare {
			selected = append(selected, key)
		}
	}
	return selected
}

// tokenUsageSQL is the ClickHouse equivalent of modelusage.Tokens. A single
// tuple carries inclusive input, output, cache reads, reasoning, total and
// whether usage was reported (including malformed usage). Compute all fields
// together so a corrupt cache split cannot yield a partial token count.
//
// The single-element arrayMap stages bind each wide expression once. Expanding
// the same aliases for every check exceeds ClickHouse's query analyzer limits.
func tokenUsageSQL(inputExtra, outputExtra, totalExtra []string) string {
	fields := [][]string{
		inputTokensAttrs[:len(inputTokensAttrs)-1], {"input_tokens"}, // 1,2: inclusive, fresh
		withExtra(outputTokensAttrs, outputExtra),                                               // 3
		cacheTokenKeys(cacheReadTokensAttrs, false), cacheTokenKeys(cacheReadTokensAttrs, true), // 4,5
		cacheTokenKeys(cacheWriteTokensAttrs, false), cacheTokenKeys(cacheWriteTokensAttrs, true), // 6,7
		{"llm.tokens.cached"}, modelusage.HourWriteKeys, reasoningTokensAttrs, // 8,9,10
		withExtra(totalTokensAttrs, totalExtra), withExtra(nil, inputExtra), // 11,12
	}
	raw := make([]string, 0, len(fields))
	for _, keys := range fields {
		raw = append(raw, tokenTextSQL(keys))
	}
	// NULL means absent. A supplied invalid count is -1 and must not
	// fall through to an older alias. Whole-number OTLP doubles are valid.
	counts := `arrayMap(n -> multiIf(isNull(n),NULL,
			isFinite(n) AND n>=0 AND n<=2147483647 AND floor(n)=n,toInt64(n),-1),
		arrayMap(v -> if(v='',NULL,ifNull(toFloat64OrNull(v),-1)),[` + strings.Join(raw, ",") + `]))`

	// Only bare input excludes the cache. Without an input attribute, a
	// bare cache count still represents real input. The aggregate cached
	// count includes writes and is used only if no read split was present.
	parts := `arrayMap(a -> tuple(
		coalesce(a[1],a[2],a[12],0), ifNull(a[3],0),
		coalesce(a[4],a[5],a[8]-coalesce(a[6],a[7],0),0),
		coalesce(a[6],a[7],0), ifNull(a[9],0),
		greatest(ifNull(a[10],0),0), ifNull(a[11],0),
		isNull(a[1]) AND (isNotNull(a[2]) OR (isNull(a[12]) AND (
			(isNull(a[4]) AND isNotNull(a[5])) OR (isNull(a[6]) AND isNotNull(a[7])))))
	),[` + counts + `])`
	// p is (input, output, reads, writes, hour writes, reasoning, total, bare).
	return `arrayMap(p -> if(
		least(p.1,p.2,p.3,p.4,p.5)<0 OR p.5>p.4 OR (NOT p.8 AND p.3+p.4>p.1),
		tuple(0,0,0,0,0,1),
		tuple(p.1+if(p.8,p.3+p.4,0),p.2,p.3,if(p.6<=p.2,p.6,0),
			if(p.7>0,p.7,p.1+p.2+if(p.8,p.3+p.4,0)),
			toUInt8(p.1+p.2+p.3+p.4>0 OR p.7!=0))),` + parts + `)[1]`
}

func totalTokensSQL(extra ...string) string {
	return "tupleElement(" + tokenUsageSQL(nil, nil, extra) + ",5)"
}
func outputTokensSQL(extra ...string) string {
	return "tupleElement(" + tokenUsageSQL(nil, extra, nil) + ",2)"
}
