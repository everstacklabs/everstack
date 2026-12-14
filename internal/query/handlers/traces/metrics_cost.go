package traces

// MetricCostCoverage is populated for monetary metrics only. Sum the price
// evidence for the same requests as the value, including unpriced calls.
// Dropping requests in WHERE would also change denominators and rankings.
type MetricCostCoverage struct {
	PricedSpanCount   uint64 `json:"priced_span_count"`
	UnpricedSpanCount uint64 `json:"unpriced_span_count"`
}

func (c *MetricCostCoverage) available(name string) bool {
	return c.PricedSpanCount > 0 && (name == "total_cost" || c.UnpricedSpanCount == 0)
}

func isCostMetric(name string) bool {
	return name == "total_cost" || name == "cost_per_request"
}

const costCoverageColumns = "toUInt64(sum(priced_spans)), toUInt64(sum(unpriced_spans))"

func metricCoverageSQL(name string) string {
	if isCostMetric(name) {
		return ", " + costCoverageColumns
	}
	return ""
}

// A subtotal can be ranked and labelled as partial. A per-request average
// requires complete prices. Groups with no price never tie a measured zero.
func costHavingSQL(name string) string {
	switch name {
	case "total_cost":
		return " HAVING sum(priced_spans)>0"
	case "cost_per_request":
		return " HAVING sum(priced_spans)>0 AND sum(unpriced_spans)=0"
	}
	return ""
}

func (c *MetricCostCoverage) scanTargets(dest []any) []any {
	return append(dest, &c.PricedSpanCount, &c.UnpricedSpanCount)
}
