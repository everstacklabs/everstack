package traces

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/everstacklabs/everstack/internal/query"
	"github.com/everstacklabs/everstack/internal/telemetry/modelusage"
)

// AttributeSpans annotates the query result, preserving the stored spans.
// In particular, "catalog.read" identifies a current-rate estimate on an
// older call, which cannot establish a historical invoice amount.
func AttributeSpans(spans []query.SpanReadModel) modelusage.Total {
	calls := make([]modelusage.Span, len(spans))
	for i, s := range spans {
		calls[i] = modelusage.Span{ID: s.SpanID, Parent: s.ParentSpanID, Name: s.SpanName, Attrs: s.SpanAttributes}
	}
	return modelusage.Attribute(calls)
}

func applyUsage(trace *query.TraceReadModel, u modelusage.Total) {
	trace.TotalCost, trace.TotalSavings = u.USD, u.Savings
	trace.PricedSpanCount, trace.UnpricedSpanCount = u.Priced, u.Unpriced
	trace.InputTokens, trace.OutputTokens, trace.TotalTokens = u.Input, u.Output, u.Tokens
	trace.CachedTokens, trace.ReasoningTokens = u.Cached, u.Reasoning
}

type usageMapping struct{ keys, aliases []string }

func usageKeys(mappings map[string][]string) ([]string, []usageMapping) {
	keys := modelusage.SelectKeys()
	var extra []usageMapping
	for field, standard := range map[string][]string{
		"cost": modelusage.CostKeys, "model": modelusage.ModelKeys, "provider": modelusage.ProviderKeys,
		"input_tokens": modelusage.InputKeys, "output_tokens": modelusage.OutputKeys, "total_tokens": modelusage.TotalKeys,
		"cache_read_tokens": modelusage.ReadKeys, "cache_write_tokens": modelusage.WriteKeys, "reasoning_tokens": modelusage.ReasoningKeys,
	} {
		aliases := withExtra(nil, mappings[field])
		if len(aliases) > 0 {
			extra = append(extra, usageMapping{standard, aliases})
			keys = append(keys, aliases...)
		}
	}
	return keys, extra
}

// LoadTraceUsage fills a batch of analytics rows without loading their span
// payloads. Retain both time bounds and the guarded tenant fallback.
func LoadTraceUsage(ctx context.Context, conn clickhouse.Conn, traces []query.TraceReadModel, tenant string, start, end *time.Time) error {
	window, args := tenantBridgeFilter(tenant)
	if start != nil {
		window += " AND Timestamp >= fromUnixTimestamp64Nano(?)"
		args = append(args, start.UnixNano())
	}
	if end != nil {
		window += " AND Timestamp <= fromUnixTimestamp64Nano(?)"
		args = append(args, end.UnixNano())
	}
	return loadUsage(ctx, conn, traces, window, args, nil)
}

// loadUsage fetches just the identities and usage attributes for this page,
// constrained by the same tenant and time predicate as the parent query.
// Processing one trace at a time avoids retaining all graphs in a long range
// or loading payloads to price calls. All spans participate in ancestry.
func loadUsage(ctx context.Context, conn clickhouse.Conn, traces []query.TraceReadModel, window string, args []any, mappings map[string][]string) error {
	if len(traces) == 0 {
		return nil
	}
	ids := make([]string, len(traces))
	byID := make(map[string]*query.TraceReadModel, len(traces))
	for i := range traces {
		t := &traces[i]
		applyUsage(t, modelusage.Total{})
		ids[i] = t.TraceID
		byID[t.TraceID] = t
	}
	keys, extra := usageKeys(mappings)
	// All dynamic keys passed withExtra's identifier validation.
	keySQL := "'" + strings.Join(keys, "','") + "'"
	sqlQuery := `SELECT TraceId, SpanId, ParentSpanId, SpanName,
		mapFilter((k,v) -> k IN (` + keySQL + `), SpanAttributes)
		FROM otel_traces WHERE (` + window + `) AND TraceId IN (?)
		ORDER BY TraceId, Timestamp, SpanId`
	rows, err := conn.Query(ctx, sqlQuery, append(append([]any{}, args...), ids)...)
	if err != nil {
		return fmt.Errorf("load trace usage: %w", err)
	}
	defer rows.Close()
	var current string
	var calls []modelusage.Span
	flush := func() {
		if trace := byID[current]; trace != nil {
			applyUsage(trace, modelusage.Attribute(calls))
		}
		calls = nil
	}
	for rows.Next() {
		var id string
		var s modelusage.Span
		if err := rows.Scan(&id, &s.ID, &s.Parent, &s.Name, &s.Attrs); err != nil {
			return fmt.Errorf("scan trace usage: %w", err)
		}
		if current != id {
			flush()
			current = id
		}
		for _, m := range extra {
			if modelusage.First(s.Attrs, m.keys...) == "" {
				if v := modelusage.First(s.Attrs, m.aliases...); v != "" {
					s.Attrs[m.keys[0]] = v
				}
			}
		}
		calls = append(calls, s)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read trace usage: %w", err)
	}
	flush()
	return nil
}

// filterCost applies both bounds to the exact per-call subtotal before
// pagination. SQL cannot infer historical per-model prices. Scan candidate
// pages in the same time/id order and stop as soon as the page is full.
func (h *ListTracesHandler) filterCost(ctx context.Context, q *ListTracesQuery) ([]query.TraceReadModel, error) {
	candidates := *q
	candidates.MinCost, candidates.MaxCost = nil, nil
	candidates.Limit, candidates.Offset = 250, 0
	limit := q.Limit
	if limit <= 0 {
		limit = 100
	}
	skip := q.Offset
	result := make([]query.TraceReadModel, 0, limit)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		page, err := h.listPage(ctx, &candidates)
		if err != nil {
			return nil, err
		}
		for _, tr := range page {
			if tr.PricedSpanCount == 0 || (q.MinCost != nil && tr.TotalCost < *q.MinCost) || (q.MaxCost != nil && tr.TotalCost > *q.MaxCost) {
				continue
			}
			if skip > 0 {
				skip--
				continue
			}
			result = append(result, tr)
			if len(result) == limit {
				return result, nil
			}
		}
		if len(page) < candidates.Limit {
			return result, nil
		}
		candidates.Offset += len(page)
	}
}
