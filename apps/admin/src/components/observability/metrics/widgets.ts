/**
 * Widget specs: plain, serialisable data that says what a widget shows. The
 * built-in tabs are arrays of specs rendered by one grid, and a user-built
 * dashboard is meant to be the same thing stored per user, so nothing in a
 * spec may be a function or a component.
 */
import {
  DIMENSIONS,
  MAX_BREAKDOWN_LIMIT,
  MAX_SERIES_LIMIT,
  MAX_TABLE_LIMIT,
  MAX_TABLE_METRICS,
  METRICS,
  POPULATION_DEFINITION,
  isMetricId,
  supportsGroupBy,
  type DimensionId,
  type MetricId,
  type Population,
} from './catalog'
import { isStatId, type StatId } from './stats'

export type WidgetSize = 'full' | 'half' | 'third' | 'quarter'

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

/**
 * What clicking a row does: narrow this page to the group, or open the
 * Traces page filtered to it.
 */
export type RowDrill = 'filter' | 'traces'

/** Several metrics side by side for the top groups of one dimension. */
export type TableWidget = WidgetBase & {
  viz: 'table'
  groupBy: DimensionId
  /** Columns, in order; every one must be valid for groupBy. */
  metrics: MetricId[]
  /** Initial ranking; one of metrics, defaults to the first. */
  sortBy?: MetricId
  limit?: number
  /** Defaults to what the dimension supports (see defaultDrill). */
  drill?: RowDrill
}

export type WidgetSpec =
  | KpiWidget
  | TimeseriesWidget
  | GroupedWidget
  | TopNWidget
  | StatWidget
  | TableWidget

/** Dimensions that are also page filters. */
const FILTER_DIMENSIONS: readonly DimensionId[] = ['model', 'provider', 'environment', 'kind']
/** Dimensions the Traces page can filter by. */
const TRACE_DIMENSIONS: readonly DimensionId[] = [
  'user',
  'session',
  'trace_name',
  'environment',
  'provider_api_key_id',
]

export function canDrill(dim: DimensionId, drill: RowDrill): boolean {
  return (drill === 'filter' ? FILTER_DIMENSIONS : TRACE_DIMENSIONS).includes(dim)
}

/** A page filter when the dimension is one, else Traces, else nothing. */
export function defaultDrill(dim: DimensionId): RowDrill | null {
  if (canDrill(dim, 'filter')) return 'filter'
  if (canDrill(dim, 'traces')) return 'traces'
  return null
}

export function rowDrill(spec: { groupBy: DimensionId; drill?: RowDrill }): RowDrill | null {
  return spec.drill ?? defaultDrill(spec.groupBy)
}

export const DEFAULT_TABLE_LIMIT = 10

export type MetricsTab = 'overview' | 'requests' | 'performance' | 'costs'

export const TAB_LABELS: Record<MetricsTab, string> = {
  overview: 'Overview',
  requests: 'Traffic & errors',
  performance: 'Performance',
  costs: 'Usage & cost',
}

export const DEFAULT_TOPN_LIMIT = 5

const MODEL_TABLE: Omit<TableWidget, 'id'> = {
  title: 'Models',
  viz: 'table',
  groupBy: 'model',
  metrics: [
    'request_count',
    'total_cost',
    'cost_per_request',
    'llm_call_count',
    'llm_error_rate',
    'llm_p50_latency_ms',
    'llm_p95_latency_ms',
    'ttft_p95',
    'output_tokens_per_sec',
  ],
  sortBy: 'total_cost',
  size: 'full',
}

export const TAB_WIDGETS: Record<MetricsTab, WidgetSpec[]> = {
  overview: [
    { id: 'overview.requests', title: 'Requests', viz: 'kpi', metric: 'request_count', size: 'quarter' },
    { id: 'overview.error_rate', title: 'Error rate', viz: 'kpi', metric: 'error_rate', size: 'quarter', drill: 'errors' },
    { id: 'overview.cost', title: 'Cost', viz: 'kpi', metric: 'total_cost', size: 'quarter' },
    { id: 'overview.model_p95_latency', title: 'Model latency P95', viz: 'kpi', metric: 'llm_p95_latency_ms', size: 'quarter' },
    { id: 'overview.models', ...MODEL_TABLE },
    { id: 'overview.requests_by_kind', title: 'Requests by kind', viz: 'grouped', metric: 'request_count', groupBy: 'kind', size: 'half' },
    { id: 'overview.cost_by_provider', title: 'Cost by provider', viz: 'grouped', metric: 'total_cost', groupBy: 'provider', size: 'half' },
    { id: 'overview.traces_by_cost', title: 'Trace names by cost', viz: 'topn', metric: 'total_cost', groupBy: 'trace_name', size: 'third' },
    { id: 'overview.traces_by_errors', title: 'Trace names by errors', viz: 'topn', metric: 'error_count', groupBy: 'trace_name', size: 'third' },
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
    { id: 'requests.by_environment', title: 'Requests by environment', viz: 'grouped', metric: 'request_count', groupBy: 'environment', size: 'half' },
    { id: 'requests.error_rate', title: 'Error rate over time', viz: 'timeseries', metrics: ['error_rate'], compare: true, size: 'half' },
    { id: 'requests.errors_by_kind', title: 'Errors by kind', viz: 'grouped', metric: 'error_count', groupBy: 'kind', size: 'half' },
    { id: 'requests.llm_errors_by_provider', title: 'LLM errors by provider', viz: 'grouped', metric: 'llm_error_count', groupBy: 'provider', size: 'half' },
    { id: 'requests.llm_errors_by_type', title: 'LLM errors by error type', viz: 'topn', metric: 'llm_error_count', groupBy: 'error_type', size: 'third' },
    { id: 'requests.llm_errors_by_status', title: 'LLM errors by status code', viz: 'topn', metric: 'llm_error_count', groupBy: 'status_code', size: 'third' },
    { id: 'requests.llm_errors_by_model', title: 'LLM errors by model', viz: 'topn', metric: 'llm_error_count', groupBy: 'model', size: 'third' },
  ],
  performance: [
    {
      id: 'performance.stats',
      title: 'Latency stats',
      viz: 'stat',
      size: 'full',
      stats: [
        'llm_p50_latency_ms',
        'llm_p95_latency_ms',
        'ttft_p50',
        'ttft_p95',
        'output_tokens_per_sec',
        'avg_agent_turn_ms',
        'agent_turn_count',
        'win_rate',
      ],
    },
    { id: 'performance.model_latency', title: 'Model latency', viz: 'timeseries', metrics: ['llm_p50_latency_ms', 'llm_p95_latency_ms'], size: 'third' },
    { id: 'performance.ttft', title: 'Time to first token', viz: 'timeseries', metrics: ['ttft_p50', 'ttft_p95'], size: 'third' },
    { id: 'performance.p95_by_kind', title: 'Request latency P95 by kind', viz: 'grouped', metric: 'p95_latency_ms', groupBy: 'kind', limit: 6, size: 'third' },
    {
      id: 'performance.kinds',
      title: 'Request kinds',
      viz: 'table',
      groupBy: 'kind',
      metrics: ['request_count', 'p50_latency_ms', 'p95_latency_ms', 'p99_latency_ms', 'error_rate'],
      limit: 6,
      size: 'full',
    },
    { id: 'performance.models', ...MODEL_TABLE },
    {
      id: 'performance.providers',
      title: 'Providers',
      viz: 'table',
      groupBy: 'provider',
      metrics: [
        'request_count',
        'total_cost',
        'llm_call_count',
        'llm_error_rate',
        'llm_p50_latency_ms',
        'llm_p95_latency_ms',
        'ttft_p95',
        'output_tokens_per_sec',
      ],
      sortBy: 'llm_call_count',
      size: 'full',
    },
  ],
  costs: [
    {
      id: 'costs.stats',
      title: 'Usage stats',
      viz: 'stat',
      size: 'full',
      stats: ['total_cost', 'cost_per_request', 'cost_per_1k_tokens', 'cache_share', 'total_tokens', 'input_tokens', 'output_tokens', 'reasoning_tokens'],
    },
    { id: 'costs.cost_by_model', title: 'Cost by model', viz: 'grouped', metric: 'total_cost', groupBy: 'model', size: 'half' },
    { id: 'costs.token_usage', title: 'Token usage', viz: 'timeseries', metrics: ['input_tokens', 'output_tokens', 'cached_tokens'], size: 'half' },
    { id: 'costs.cost_per_request', title: 'Cost per request over time', viz: 'timeseries', metrics: ['cost_per_request'], compare: true, size: 'half' },
    { id: 'costs.tokens_per_request', title: 'Tokens per request over time', viz: 'timeseries', metrics: ['tokens_per_request'], compare: true, size: 'half' },
    {
      id: 'costs.trace_names',
      title: 'Trace names',
      viz: 'table',
      groupBy: 'trace_name',
      metrics: ['request_count', 'error_rate', 'p95_latency_ms', 'total_cost', 'cost_per_request'],
      sortBy: 'total_cost',
      size: 'full',
    },
    {
      id: 'costs.users',
      title: 'Users',
      viz: 'table',
      groupBy: 'user',
      metrics: ['request_count', 'total_cost', 'total_tokens', 'error_rate'],
      sortBy: 'total_cost',
      limit: 6,
      size: 'half',
    },
    { id: 'costs.active_users', title: 'Active users over time', viz: 'timeseries', metrics: ['active_users'], compare: true, size: 'half' },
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
    case 'table': {
      const dim = DIMENSIONS[spec.groupBy].label.toLowerCase()
      const sortBy = METRICS[spec.sortBy ?? spec.metrics[0]!].label.toLowerCase()
      const populations = [...new Set(spec.metrics.map((m) => METRICS[m].population))]
      return `One row per ${dim}, the top ones by ${sortBy}. ${populations
        .map((p: Population) => POPULATION_DEFINITION[p])
        .join(' ')} Hover a column for its definition.`
    }
    case 'stat':
      return undefined
  }
}

/**
 * Problems with a spec, empty when the server will accept it. A user-built
 * dashboard is checked with this before it is saved or drawn.
 */
export function validateWidgetSpec(spec: WidgetSpec): string[] {
  const errors: string[] = []
  const pairs = (metric: string, dim: DimensionId) => {
    if (!isMetricId(metric)) errors.push(`unknown metric ${metric}`)
    else if (!supportsGroupBy(metric, dim)) {
      errors.push(`${metric} cannot be split by ${dim}`)
    }
  }
  switch (spec.viz) {
    case 'kpi':
      if (!isMetricId(spec.metric)) errors.push(`unknown metric ${spec.metric}`)
      break
    case 'timeseries': {
      if (spec.metrics.length === 0) errors.push('no metrics')
      const unknown = spec.metrics.filter((m) => !isMetricId(m))
      for (const m of unknown) errors.push(`unknown metric ${m}`)
      if (unknown.length === 0 && spec.metrics.length > 0) {
        if (new Set(spec.metrics.map((m) => METRICS[m].unit)).size > 1) errors.push('metrics have different units')
        if (new Set(spec.metrics.map((m) => METRICS[m].population)).size > 1) errors.push('metrics count different things')
      }
      break
    }
    case 'grouped':
      pairs(spec.metric, spec.groupBy)
      if (spec.limit !== undefined && (spec.limit < 1 || spec.limit > MAX_SERIES_LIMIT)) errors.push(`limit must be 1 to ${MAX_SERIES_LIMIT}`)
      break
    case 'topn':
      pairs(spec.metric, spec.groupBy)
      if (spec.limit !== undefined && (spec.limit < 1 || spec.limit > MAX_BREAKDOWN_LIMIT)) errors.push(`limit must be 1 to ${MAX_BREAKDOWN_LIMIT}`)
      break
    case 'stat':
      for (const id of spec.stats) {
        if (id !== 'win_rate' && !isStatId(id)) errors.push(`unknown stat ${id}`)
      }
      break
    case 'table':
      if (spec.metrics.length < 1 || spec.metrics.length > MAX_TABLE_METRICS) errors.push(`a table needs 1 to ${MAX_TABLE_METRICS} metrics`)
      if (new Set(spec.metrics).size !== spec.metrics.length) errors.push('metrics repeat')
      for (const m of spec.metrics) pairs(m, spec.groupBy)
      if (spec.sortBy !== undefined && !spec.metrics.includes(spec.sortBy)) errors.push(`sortBy ${spec.sortBy} is not a column`)
      if (spec.limit !== undefined && (spec.limit < 1 || spec.limit > MAX_TABLE_LIMIT)) errors.push(`limit must be 1 to ${MAX_TABLE_LIMIT}`)
      if (spec.drill !== undefined && !canDrill(spec.groupBy, spec.drill)) errors.push(`rows of ${spec.groupBy} cannot drill to ${spec.drill}`)
      break
  }
  return errors
}
