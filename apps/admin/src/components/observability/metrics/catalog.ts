/**
 * Single client-side source of truth for what each metric means and how it is
 * shown. Widget specs refer to metrics and dimensions by id only, so a custom
 * dashboard built later from the same specs inherits labels, units, colours of
 * deltas and info text from here.
 *
 * Two populations are never mixed in one number (see observability.proto):
 * requests are one per trace, LLM calls are one per upstream model call.
 */

export type Population = 'request' | 'llm_call'

export type Unit =
  | 'count'
  | 'ms'
  | 'usd'
  | 'percent'
  | 'tokens'
  | 'tokens_per_sec'

export type MetricId =
  | 'request_count'
  | 'error_count'
  | 'error_rate'
  | 'avg_latency_ms'
  | 'p50_latency_ms'
  | 'p95_latency_ms'
  | 'p99_latency_ms'
  | 'total_cost'
  | 'cost_per_request'
  | 'total_tokens'
  | 'input_tokens'
  | 'output_tokens'
  | 'cached_tokens'
  | 'reasoning_tokens'
  | 'tokens_per_request'
  | 'active_users'
  | 'active_sessions'
  | 'agent_turn_count'
  | 'avg_agent_turn_ms'
  | 'llm_call_count'
  | 'llm_error_count'
  | 'llm_error_rate'
  | 'llm_avg_latency_ms'
  | 'llm_p50_latency_ms'
  | 'llm_p95_latency_ms'
  | 'ttft_p50'
  | 'ttft_p95'
  | 'output_tokens_per_sec'

export type MetricDef = {
  label: string
  /** Table column header; the full label and definition sit in its tooltip. */
  column: string
  population: Population
  unit: Unit
  /** true: a rise is bad. false: a rise is good. null: neither. */
  lowerIsBetter: boolean | null
  /**
   * Groups add up to the total, so grouped charts stack and the server sends
   * the tail as "other". Mirrors Summable in metrics_engine.go. Distinct
   * counts are zero-filled but not additive: one user can appear in two
   * groups.
   */
  additive: boolean
  definition: string
}

export const POPULATION_DEFINITION: Record<Population, string> = {
  request:
    'Counts requests: one per trace (a gateway API call, an agent run, a workflow run or an SDK trace).',
  llm_call:
    'Counts LLM calls: one per upstream model call. A request can make none, one or many.',
}
const REQ = POPULATION_DEFINITION.request
const LLM = POPULATION_DEFINITION.llm_call

export const METRICS: Record<MetricId, MetricDef> = {
  request_count: {
    label: 'Requests',
    column: 'Requests',
    population: 'request',
    unit: 'count',
    lowerIsBetter: null,
    additive: true,
    definition: `Number of requests in the window. ${REQ}`,
  },
  error_count: {
    label: 'Errors',
    column: 'Errors',
    population: 'request',
    unit: 'count',
    lowerIsBetter: true,
    additive: true,
    definition: `Requests in which any step failed, the same rule the Traces list uses. ${REQ}`,
  },
  error_rate: {
    label: 'Error rate',
    column: 'Error rate',
    population: 'request',
    unit: 'percent',
    lowerIsBetter: true,
    additive: false,
    definition: `Share of requests in which any step failed. ${REQ}`,
  },
  avg_latency_ms: {
    label: 'Avg latency',
    column: 'Avg',
    population: 'request',
    unit: 'ms',
    lowerIsBetter: true,
    additive: false,
    definition: `Mean end-to-end duration of a request. ${REQ}`,
  },
  p50_latency_ms: {
    label: 'P50 latency',
    column: 'P50',
    population: 'request',
    unit: 'ms',
    lowerIsBetter: true,
    additive: false,
    definition: `Median end-to-end duration of a request. ${REQ}`,
  },
  p95_latency_ms: {
    label: 'P95 latency',
    column: 'P95',
    population: 'request',
    unit: 'ms',
    lowerIsBetter: true,
    additive: false,
    definition: `95th percentile end-to-end duration of a request. ${REQ}`,
  },
  p99_latency_ms: {
    label: 'P99 latency',
    column: 'P99',
    population: 'request',
    unit: 'ms',
    lowerIsBetter: true,
    additive: false,
    definition: `99th percentile end-to-end duration of a request. ${REQ}`,
  },
  total_cost: {
    label: 'Cost',
    column: 'Cost',
    population: 'request',
    unit: 'usd',
    lowerIsBetter: true,
    additive: true,
    definition: `Known model cost estimates in USD. Missing prices are excluded from the subtotal. Model and provider groups include the cost of earlier attempts on requests they served. ${REQ}`,
  },
  cost_per_request: {
    label: 'Cost per request',
    column: 'Cost/req',
    population: 'request',
    unit: 'usd',
    lowerIsBetter: true,
    additive: false,
    definition: `Model cost estimates divided by the number of requests. Available when all measured calls have prices. ${REQ}`,
  },
  total_tokens: {
    label: 'Tokens',
    column: 'Tokens',
    population: 'request',
    unit: 'tokens',
    lowerIsBetter: null,
    additive: true,
    definition: `Input plus output tokens across requests. ${REQ}`,
  },
  input_tokens: {
    label: 'Input tokens',
    column: 'Input',
    population: 'request',
    unit: 'tokens',
    lowerIsBetter: null,
    additive: true,
    definition: `Prompt tokens sent to models, including cached ones. ${REQ}`,
  },
  output_tokens: {
    label: 'Output tokens',
    column: 'Output',
    population: 'request',
    unit: 'tokens',
    lowerIsBetter: null,
    additive: true,
    definition: `Tokens generated by models, including reasoning tokens. ${REQ}`,
  },
  cached_tokens: {
    label: 'Cached tokens',
    column: 'Cached',
    population: 'request',
    unit: 'tokens',
    lowerIsBetter: null,
    additive: true,
    definition: `Input tokens served from the provider's prompt cache. ${REQ}`,
  },
  reasoning_tokens: {
    label: 'Reasoning tokens',
    column: 'Reasoning',
    population: 'request',
    unit: 'tokens',
    lowerIsBetter: null,
    additive: true,
    definition: `Output tokens spent on model reasoning. ${REQ}`,
  },
  tokens_per_request: {
    label: 'Tokens per request',
    column: 'Tokens/req',
    population: 'request',
    unit: 'tokens',
    lowerIsBetter: null,
    additive: false,
    definition: `Input plus output tokens divided by the number of requests. ${REQ}`,
  },
  active_users: {
    label: 'Active users',
    column: 'Users',
    population: 'request',
    unit: 'count',
    lowerIsBetter: false,
    additive: false,
    definition: `Distinct end users seen on requests. ${REQ}`,
  },
  active_sessions: {
    label: 'Active sessions',
    column: 'Sessions',
    population: 'request',
    unit: 'count',
    lowerIsBetter: false,
    additive: false,
    definition: `Distinct sessions seen on requests. ${REQ}`,
  },
  agent_turn_count: {
    label: 'Agent turns',
    column: 'Turns',
    population: 'request',
    unit: 'count',
    lowerIsBetter: null,
    additive: true,
    definition: `Agent turns taken inside requests. ${REQ}`,
  },
  avg_agent_turn_ms: {
    label: 'Avg turn time',
    column: 'Avg turn',
    population: 'request',
    unit: 'ms',
    lowerIsBetter: true,
    additive: false,
    definition: `Mean duration of one agent turn. ${REQ}`,
  },
  llm_call_count: {
    label: 'LLM calls',
    column: 'LLM calls',
    population: 'llm_call',
    unit: 'count',
    lowerIsBetter: null,
    additive: true,
    definition: `Number of upstream model calls. ${LLM}`,
  },
  llm_error_count: {
    label: 'LLM errors',
    column: 'LLM errors',
    population: 'llm_call',
    unit: 'count',
    lowerIsBetter: true,
    additive: true,
    definition: `Model calls that failed. ${LLM}`,
  },
  llm_error_rate: {
    label: 'LLM error rate',
    column: 'LLM error rate',
    population: 'llm_call',
    unit: 'percent',
    lowerIsBetter: true,
    additive: false,
    definition: `Share of model calls that failed. ${LLM}`,
  },
  llm_avg_latency_ms: {
    label: 'LLM avg latency',
    column: 'LLM avg',
    population: 'llm_call',
    unit: 'ms',
    lowerIsBetter: true,
    additive: false,
    definition: `Mean duration of one model call. ${LLM}`,
  },
  llm_p50_latency_ms: {
    label: 'LLM P50 latency',
    column: 'LLM P50',
    population: 'llm_call',
    unit: 'ms',
    lowerIsBetter: true,
    additive: false,
    definition: `Median duration of one model call. ${LLM}`,
  },
  llm_p95_latency_ms: {
    label: 'LLM P95 latency',
    column: 'LLM P95',
    population: 'llm_call',
    unit: 'ms',
    lowerIsBetter: true,
    additive: false,
    definition: `95th percentile duration of one model call. ${LLM}`,
  },
  ttft_p50: {
    label: 'TTFT P50',
    column: 'TTFT P50',
    population: 'llm_call',
    unit: 'ms',
    lowerIsBetter: true,
    additive: false,
    definition: `Median time to first token, over streaming model calls that reported one. ${LLM}`,
  },
  ttft_p95: {
    label: 'TTFT P95',
    column: 'TTFT P95',
    population: 'llm_call',
    unit: 'ms',
    lowerIsBetter: true,
    additive: false,
    definition: `95th percentile time to first token, over streaming model calls that reported one. ${LLM}`,
  },
  output_tokens_per_sec: {
    label: 'Output tokens/sec',
    column: 'Tokens/s',
    population: 'llm_call',
    unit: 'tokens_per_sec',
    lowerIsBetter: false,
    additive: false,
    definition: `Output tokens per second of model time, over model calls that reported output tokens. ${LLM}`,
  },
}

export type DimensionId =
  | 'model'
  | 'provider'
  | 'environment'
  | 'trace_name'
  | 'kind'
  | 'user'
  | 'session'
  | 'provider_api_key_id'
  | 'error_type'
  | 'status_code'

export type DimensionDef = {
  label: string
  populations: readonly Population[]
}

export const DIMENSIONS: Record<DimensionId, DimensionDef> = {
  model: { label: 'Model', populations: ['request', 'llm_call'] },
  provider: { label: 'Provider', populations: ['request', 'llm_call'] },
  environment: { label: 'Environment', populations: ['request', 'llm_call'] },
  trace_name: { label: 'Trace name', populations: ['request'] },
  kind: { label: 'Kind', populations: ['request'] },
  user: { label: 'User', populations: ['request'] },
  session: { label: 'Session', populations: ['request'] },
  provider_api_key_id: {
    label: 'Provider key',
    populations: ['request', 'llm_call'],
  },
  error_type: { label: 'Error type', populations: ['llm_call'] },
  status_code: { label: 'Status code', populations: ['llm_call'] },
}

/** Server-side caps from GetMetricsTimeSeriesRequest / GetMetricsBreakdownRequest / GetMetricsTableRequest. */
export const MAX_SERIES_LIMIT = 25
export const MAX_BREAKDOWN_LIMIT = 50
export const MAX_TABLE_LIMIT = 50
export const MAX_TABLE_METRICS = 10

/** The series the server uses for groups beyond the limit (additive metrics). */
export const OTHER_SERIES = 'other'

export function isMetricId(id: string): id is MetricId {
  return Object.prototype.hasOwnProperty.call(METRICS, id)
}

export function isDimensionId(id: string): id is DimensionId {
  return Object.prototype.hasOwnProperty.call(DIMENSIONS, id)
}

export function supportsGroupBy(metric: MetricId, dim: DimensionId): boolean {
  return DIMENSIONS[dim].populations.includes(METRICS[metric].population)
}

/** Request kinds, in the order the kind filter lists them. */
export const REQUEST_KINDS = ['gateway', 'agent', 'workflow', 'sandbox', 'llm', 'other'] as const
export type RequestKind = (typeof REQUEST_KINDS)[number]

export const REQUEST_KIND_LABELS: Record<RequestKind, string> = {
  gateway: 'Gateway',
  agent: 'Agent runs',
  workflow: 'Workflows',
  sandbox: 'Sandbox',
  llm: 'SDK traces',
  other: 'Other',
}
