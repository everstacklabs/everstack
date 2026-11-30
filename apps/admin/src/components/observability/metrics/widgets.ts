/**
 * Widget specs: plain, serialisable data that says what a widget shows. The
 * built-in tabs are arrays of specs rendered by one grid, and a user-built
 * dashboard is meant to be the same thing stored per user, so nothing in a
 * spec may be a function or a component.
 */
import {
  DIMENSIONS,
  METRICS,
  POPULATION_DEFINITION,
  type DimensionId,
  type MetricId,
} from './catalog'
import type { StatId } from './stats'

export type WidgetSize = 'full' | 'half' | 'third'

/** A stat tile that is not read from the metrics dashboard message. */
export type ExternalStatId = 'win_rate'

type WidgetBase = {
  /** Stable and unique across tabs; keys the show/hide preference. */
  id: string
  title: string
  size?: WidgetSize
}

/** Headline value (from the dashboard) with delta and a sparkline of the metric. */
export type KpiWidget = WidgetBase & {
  viz: 'kpi'
  metric: MetricId
  large?: boolean
  /** Clicking a bucket opens its errored traces. */
  drill?: 'errors'
}

/** One or more metrics sharing a unit, over time. */
export type TimeseriesWidget = WidgetBase & {
  viz: 'timeseries'
  metrics: MetricId[]
  /** Overlay the previous period when compare is on (single-metric charts). */
  compare?: boolean
}

/** One metric split by a dimension: stacked when it adds up, lines when not. */
export type GroupedWidget = WidgetBase & {
  viz: 'grouped'
  metric: MetricId
  groupBy: DimensionId
  limit?: number
}

/** A ranked breakdown of one metric by one dimension. */
export type TopNWidget = WidgetBase & {
  viz: 'topn'
  metric: MetricId
  groupBy: DimensionId
  limit?: number
}

/** A row of number tiles. */
export type StatWidget = WidgetBase & {
  viz: 'stat'
  stats: Array<StatId | ExternalStatId>
}

export type WidgetSpec =
  | KpiWidget
  | TimeseriesWidget
  | GroupedWidget
  | TopNWidget
  | StatWidget

export type MetricsTab = 'overview' | 'requests' | 'performance' | 'costs'

export const TAB_LABELS: Record<MetricsTab, string> = {
  overview: 'Overview',
  requests: 'Traffic & errors',
  performance: 'Performance',
  costs: 'Usage & cost',
}

export const DEFAULT_TOPN_LIMIT = 5

export const TAB_WIDGETS: Record<MetricsTab, WidgetSpec[]> = {
  overview: [
    { id: 'overview.requests', title: 'Requests', viz: 'kpi', metric: 'request_count', size: 'full', large: true },
    { id: 'overview.error_rate', title: 'Error rate', viz: 'kpi', metric: 'error_rate', size: 'third', drill: 'errors' },
    { id: 'overview.cost', title: 'Cost', viz: 'kpi', metric: 'total_cost', size: 'third' },
    { id: 'overview.tokens', title: 'Tokens', viz: 'kpi', metric: 'total_tokens', size: 'third' },
    { id: 'overview.p95_latency', title: 'P95 latency', viz: 'kpi', metric: 'p95_latency_ms', size: 'third' },
    { id: 'overview.llm_calls', title: 'LLM calls', viz: 'kpi', metric: 'llm_call_count', size: 'third' },
    { id: 'overview.requests_by_kind', title: 'Requests by kind', viz: 'grouped', metric: 'request_count', groupBy: 'kind', size: 'third' },
    { id: 'overview.models_by_cost', title: 'Models by cost', viz: 'topn', metric: 'total_cost', groupBy: 'model', size: 'third' },
    { id: 'overview.traces_by_requests', title: 'Trace names by requests', viz: 'topn', metric: 'request_count', groupBy: 'trace_name', size: 'third' },
    { id: 'overview.models_by_errors', title: 'Models by errors', viz: 'topn', metric: 'error_count', groupBy: 'model', size: 'third' },
    { id: 'overview.users_by_cost', title: 'Users by cost', viz: 'topn', metric: 'total_cost', groupBy: 'user', size: 'third' },
    { id: 'overview.sessions_by_cost', title: 'Sessions by cost', viz: 'topn', metric: 'total_cost', groupBy: 'session', size: 'third' },
    { id: 'overview.keys_by_cost', title: 'Provider keys by cost', viz: 'topn', metric: 'total_cost', groupBy: 'provider_api_key_id', size: 'third' },
  ],
  requests: [
    {
      id: 'requests.stats',
      title: 'Traffic stats',
      viz: 'stat',
      size: 'full',
      stats: ['request_count', 'requests_per_min', 'error_count', 'error_rate', 'llm_call_count', 'llm_error_rate', 'active_users', 'active_sessions'],
    },
    { id: 'requests.volume', title: 'Request volume', viz: 'timeseries', metrics: ['request_count'], compare: true, size: 'full' },
    { id: 'requests.error_rate', title: 'Error rate over time', viz: 'timeseries', metrics: ['error_rate'], compare: true, size: 'half' },
    { id: 'requests.by_environment', title: 'Requests by environment', viz: 'grouped', metric: 'request_count', groupBy: 'environment', size: 'half' },
    { id: 'requests.llm_error_rate_by_provider', title: 'LLM error rate by provider', viz: 'grouped', metric: 'llm_error_rate', groupBy: 'provider', size: 'full' },
    { id: 'requests.llm_errors_by_type', title: 'LLM errors by error type', viz: 'topn', metric: 'llm_error_count', groupBy: 'error_type', size: 'half' },
    { id: 'requests.llm_errors_by_status', title: 'LLM errors by status code', viz: 'topn', metric: 'llm_error_count', groupBy: 'status_code', size: 'half' },
  ],
  performance: [
    {
      id: 'performance.stats',
      title: 'Latency stats',
      viz: 'stat',
      size: 'full',
      stats: [
        'avg_latency_ms',
        'p50_latency_ms',
        'p95_latency_ms',
        'p99_latency_ms',
        'llm_p50_latency_ms',
        'llm_p95_latency_ms',
        'ttft_p50',
        'ttft_p95',
        'output_tokens_per_sec',
        'agent_turn_count',
        'avg_agent_turn_ms',
        'win_rate',
      ],
    },
    { id: 'performance.latency_percentiles', title: 'Request latency percentiles', viz: 'timeseries', metrics: ['p50_latency_ms', 'p95_latency_ms', 'p99_latency_ms'], size: 'full' },
    { id: 'performance.llm_p95_by_model', title: 'LLM latency P95 by model', viz: 'grouped', metric: 'llm_p95_latency_ms', groupBy: 'model', size: 'half' },
    { id: 'performance.llm_p95_by_provider', title: 'LLM latency P95 by provider', viz: 'grouped', metric: 'llm_p95_latency_ms', groupBy: 'provider', size: 'half' },
    { id: 'performance.ttft', title: 'Time to first token', viz: 'timeseries', metrics: ['ttft_p50', 'ttft_p95'], size: 'half' },
    { id: 'performance.tokens_per_sec_by_model', title: 'Output tokens/sec by model', viz: 'grouped', metric: 'output_tokens_per_sec', groupBy: 'model', size: 'half' },
  ],
  costs: [
    {
      id: 'costs.stats',
      title: 'Usage stats',
      viz: 'stat',
      size: 'full',
      stats: ['total_cost', 'cost_per_request', 'cost_per_1k_tokens', 'total_tokens', 'input_tokens', 'output_tokens', 'cached_tokens', 'reasoning_tokens'],
    },
    { id: 'costs.cost_by_model', title: 'Cost by model', viz: 'grouped', metric: 'total_cost', groupBy: 'model', size: 'half' },
    { id: 'costs.cost_by_provider', title: 'Cost by provider', viz: 'grouped', metric: 'total_cost', groupBy: 'provider', size: 'half' },
    { id: 'costs.token_usage', title: 'Token usage', viz: 'timeseries', metrics: ['input_tokens', 'output_tokens', 'cached_tokens'], size: 'full' },
    { id: 'costs.cost_per_request', title: 'Cost per request over time', viz: 'timeseries', metrics: ['cost_per_request'], compare: true, size: 'third' },
    { id: 'costs.tokens_per_request', title: 'Tokens per request over time', viz: 'timeseries', metrics: ['tokens_per_request'], compare: true, size: 'third' },
    { id: 'costs.active_users', title: 'Active users over time', viz: 'timeseries', metrics: ['active_users'], compare: true, size: 'third' },
    { id: 'costs.users_by_cost', title: 'Users by cost', viz: 'topn', metric: 'total_cost', groupBy: 'user', size: 'third' },
    { id: 'costs.sessions_by_cost', title: 'Sessions by cost', viz: 'topn', metric: 'total_cost', groupBy: 'session', size: 'third' },
    { id: 'costs.keys_by_cost', title: 'Provider keys by cost', viz: 'topn', metric: 'total_cost', groupBy: 'provider_api_key_id', size: 'third' },
  ],
}

export const WIDGET_VISIBILITY_KEY = 'metrics.board.widgets.v2'

export type WidgetVisibility = Record<string, boolean>

/** Absent ids are visible, so new widgets show up for existing users. */
export function isWidgetVisible(visibility: WidgetVisibility, id: string): boolean {
  return visibility[id] !== false
}

/** Parses the stored preference; anything malformed is ignored. */
export function parseWidgetVisibility(raw: string | null): WidgetVisibility {
  if (!raw) return {}
  try {
    const parsed: unknown = JSON.parse(raw)
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {}
    const out: WidgetVisibility = {}
    for (const [k, v] of Object.entries(parsed)) if (typeof v === 'boolean') out[k] = v
    return out
  } catch {
    return {}
  }
}

function joinLabels(labels: string[]): string {
  if (labels.length <= 1) return labels[0] ?? ''
  return `${labels.slice(0, -1).join(', ')} and ${labels[labels.length - 1]}`
}

/** Info-tooltip text for a chart widget, composed from the catalog. */
export function widgetInfo(spec: WidgetSpec): string | undefined {
  switch (spec.viz) {
    case 'kpi':
      return METRICS[spec.metric].definition
    case 'timeseries': {
      if (spec.metrics.length === 1) return METRICS[spec.metrics[0]!].definition
      const first = METRICS[spec.metrics[0]!]
      return `${joinLabels(spec.metrics.map((m) => METRICS[m].label))} per bucket. ${POPULATION_DEFINITION[first.population]}`
    }
    case 'grouped': {
      const m = METRICS[spec.metric]
      const dim = DIMENSIONS[spec.groupBy].label.toLowerCase()
      const tail = m.additive
        ? 'Smaller groups are summed as other.'
        : 'Only the largest groups are shown.'
      return `${m.definition} Split by ${dim}; samples without a ${dim} are left out. ${tail}`
    }
    case 'topn': {
      const m = METRICS[spec.metric]
      return `${m.definition} Ranked by ${DIMENSIONS[spec.groupBy].label.toLowerCase()}.`
    }
    case 'stat':
      return undefined
  }
}
