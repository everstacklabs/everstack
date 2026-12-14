/**
 * What an alert rule can watch, and how a metric key reads in the console.
 *
 * Two kinds of metric:
 * - gateway metrics, computed from traffic (error rate, latency, cost...);
 * - score metrics, `score.<aggregation>.<score name>`, computed from the
 *   scores the tenant records (evals, the API, annotations). The evaluator
 *   parses these in internal/alerts/evaluator.go (scoreMetricSelectExpr).
 */

export type GatewayMetric = { value: string; label: string; unit: string }

export const METRIC_GROUPS: { label: string; metrics: GatewayMetric[] }[] = [
    {
        label: 'Errors',
        metrics: [
            { value: 'error_rate', label: 'Error Rate', unit: '0–1 ratio' },
            { value: 'error_count', label: 'Error Count', unit: 'count' },
        ],
    },
    {
        label: 'Latency',
        metrics: [
            { value: 'avg_latency_ms', label: 'Average Latency', unit: 'ms' },
            { value: 'p50_latency_ms', label: 'P50 Latency', unit: 'ms' },
            { value: 'p95_latency_ms', label: 'P95 Latency', unit: 'ms' },
            { value: 'p99_latency_ms', label: 'P99 Latency', unit: 'ms' },
            { value: 'max_latency_ms', label: 'Max Latency', unit: 'ms' },
        ],
    },
    {
        label: 'Throughput',
        metrics: [
            { value: 'request_count', label: 'Request Count', unit: 'count' },
            { value: 'requests_per_minute', label: 'Requests / min', unit: 'rpm' },
        ],
    },
    {
        label: 'Cost',
        metrics: [
            { value: 'total_cost', label: 'Total Cost', unit: 'USD' },
            { value: 'avg_cost_per_request', label: 'Avg Cost / Request', unit: 'USD' },
            { value: 'cost_savings', label: 'Cost Savings (cache)', unit: 'USD' },
        ],
    },
    {
        label: 'Tokens',
        metrics: [
            { value: 'total_tokens', label: 'Total Tokens', unit: 'count' },
            { value: 'input_tokens', label: 'Input Tokens', unit: 'count' },
            { value: 'output_tokens', label: 'Output Tokens', unit: 'count' },
            { value: 'avg_tokens_per_request', label: 'Avg Tokens / Request', unit: 'count' },
        ],
    },
    {
        label: 'Cache',
        metrics: [{ value: 'cache_hit_rate', label: 'Cache Hit Rate', unit: '0–1 ratio' }],
    },
]

export const GATEWAY_METRICS: GatewayMetric[] = METRIC_GROUPS.flatMap(g => g.metrics)

/** Built-in rules use a few gateway metrics the picker does not offer. */
const EXTRA_GATEWAY_LABELS: Record<string, GatewayMetric> = {
    hourly_cost: { value: 'hourly_cost', label: 'Window Cost', unit: 'USD' },
    token_count: { value: 'token_count', label: 'Total Tokens', unit: 'count' },
    carbon_emissions: { value: 'carbon_emissions', label: 'Carbon Emissions', unit: 'g CO₂e' },
}

export function gatewayMetric(value: string): GatewayMetric | undefined {
    return GATEWAY_METRICS.find(m => m.value === value) ?? EXTRA_GATEWAY_LABELS[value]
}

// ─── Score metrics ──────────────────────────────────────────────────

export type ScoreAggregation = 'avg' | 'min' | 'max' | 'rate_true' | 'rate_false' | 'count'

/** How a score is stored: otel_trace_scores.DataType. */
export type ScoreKind = 'NUMERIC' | 'BOOLEAN' | 'CATEGORICAL'

export const SCORE_AGGREGATIONS: {
    value: ScoreAggregation
    label: string
    /** Read in a sentence: "Alert when <phrase> <score> is above ...". */
    phrase: string
    unit: string
    kinds: ScoreKind[]
}[] = [
    { value: 'avg', label: 'Average', phrase: 'average', unit: 'score', kinds: ['NUMERIC'] },
    { value: 'min', label: 'Minimum', phrase: 'lowest', unit: 'score', kinds: ['NUMERIC'] },
    { value: 'max', label: 'Maximum', phrase: 'highest', unit: 'score', kinds: ['NUMERIC'] },
    { value: 'rate_true', label: 'Share true', phrase: 'share true of', unit: '0–1 ratio', kinds: ['BOOLEAN'] },
    { value: 'rate_false', label: 'Share false', phrase: 'share false of', unit: '0–1 ratio', kinds: ['BOOLEAN'] },
    { value: 'count', label: 'Count', phrase: 'count of', unit: 'count', kinds: ['NUMERIC', 'BOOLEAN', 'CATEGORICAL'] },
]

export type ScoreMetric = { aggregation: ScoreAggregation; name: string }

/** Parses `score.<aggregation>.<name>`; the name may itself contain dots. */
export function parseScoreMetric(metric: string): ScoreMetric | null {
    if (!metric.startsWith('score.')) return null
    const rest = metric.slice('score.'.length)
    const dot = rest.indexOf('.')
    if (dot < 0) return null
    const aggregation = rest.slice(0, dot)
    const name = rest.slice(dot + 1)
    if (!name || !SCORE_AGGREGATIONS.some(a => a.value === aggregation)) return null
    return { aggregation: aggregation as ScoreAggregation, name }
}

export function scoreMetricKey({ aggregation, name }: ScoreMetric): string {
    return `score.${aggregation}.${name.trim()}`
}

/** A stored data type ("NUMERIC", "boolean", "") as a kind, if known. */
export function scoreKind(dataType: string | undefined): ScoreKind | undefined {
    const t = (dataType ?? '').trim().toUpperCase()
    if (t.includes('BOOL')) return 'BOOLEAN'
    if (t.includes('NUM')) return 'NUMERIC'
    if (t.includes('CAT')) return 'CATEGORICAL'
    return undefined
}

/** The aggregations that make sense for a score; all of them when its kind is unknown. */
export function aggregationsFor(kind: ScoreKind | undefined) {
    return kind ? SCORE_AGGREGATIONS.filter(a => a.kinds.includes(kind)) : SCORE_AGGREGATIONS
}

/** The aggregation to start a score on: the first that fits its kind. */
export function defaultAggregation(kind: ScoreKind | undefined): ScoreAggregation {
    return kind === 'BOOLEAN' ? 'rate_true' : kind === 'CATEGORICAL' ? 'count' : 'avg'
}

// ─── Reading a metric ───────────────────────────────────────────────

/** A metric key in words, with the unit its threshold is in. */
export function describeMetric(metric: string): { label: string; unit: string } {
    const score = parseScoreMetric(metric)
    if (score) {
        const agg = SCORE_AGGREGATIONS.find(a => a.value === score.aggregation)!
        return { label: `${agg.phrase} ${score.name}`, unit: agg.unit }
    }
    const gateway = gatewayMetric(metric)
    if (gateway) return { label: gateway.label.toLowerCase(), unit: gateway.unit }
    return { label: metric, unit: '' }
}
