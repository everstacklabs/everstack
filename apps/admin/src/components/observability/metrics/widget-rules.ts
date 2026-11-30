/**
 * Client mirror of the server's custom dashboard rules
 * (internal/query/handlers/traces/dashboard_widgets.go and the caps in
 * docs/design/observability-metrics-engine.md section 4), so the editor
 * cannot build a widget the server will refuse. The server stays the
 * authority; these only give a clear message first.
 */
import {
  DIMENSIONS,
  MAX_SERIES_LIMIT,
  METRICS,
  supportsGroupBy,
  type DimensionId,
  type MetricId,
  type Population,
} from './catalog'
import { statDef } from './stats'
import type { WidgetStatId } from './dashboard-widgets'
import type { WidgetSize, WidgetSpec } from './widgets'

export const MAX_DASHBOARD_WIDGETS = 24
export const MAX_DASHBOARDS_PER_USER = 50
export const MAX_DASHBOARD_NAME = 80
export const MAX_DASHBOARD_DESCRIPTION = 500
export const MAX_WIDGET_TITLE = 80
export const MAX_TIMESERIES_METRICS = 4
export const MAX_STAT_TILES = 12
export const MAX_WIDGET_LIMIT = MAX_SERIES_LIMIT

const WIDGET_ID_PATTERN = /^[A-Za-z0-9._-]{1,64}$/

export type Viz = WidgetSpec['viz']

export const VIZ_OPTIONS: ReadonlyArray<{ value: Viz; label: string }> = [
  { value: 'kpi', label: 'KPI' },
  { value: 'timeseries', label: 'Time series' },
  { value: 'grouped', label: 'Grouped over time' },
  { value: 'topn', label: 'Top list' },
  { value: 'stat', label: 'Stat tiles' },
]

export const SIZE_OPTIONS: ReadonlyArray<{ value: WidgetSize; label: string }> = [
  { value: 'full', label: 'Full width' },
  { value: 'half', label: 'Half width' },
  { value: 'third', label: 'One third' },
]

const ALL_METRICS = Object.keys(METRICS) as MetricId[]

/** Metrics with a time series but no headline value: no KPI, no stat tile. */
const WITHOUT_HEADLINE: ReadonlySet<MetricId> = new Set(['llm_avg_latency_ms'])

export function hasHeadline(metric: MetricId): boolean {
  return !WITHOUT_HEADLINE.has(metric)
}

/**
 * Metrics whose KPI may open errored traces. The drill filters traces by
 * the request-level error rule, so it is offered for request errors only.
 */
const DRILLABLE: ReadonlySet<MetricId> = new Set(['error_count', 'error_rate'])

export function supportsErrorDrill(metric: MetricId): boolean {
  return DRILLABLE.has(metric)
}

export const POPULATION_LABELS: Record<Population, string> = {
  request: 'Requests',
  llm_call: 'LLM calls',
}

/** Catalog metrics grouped by population, in catalog order. */
export function metricsByPopulation(
  filter: (metric: MetricId) => boolean = () => true,
): Array<{ population: Population; metrics: MetricId[] }> {
  return (['request', 'llm_call'] as const).map((population) => ({
    population,
    metrics: ALL_METRICS.filter((m) => METRICS[m].population === population && filter(m)),
  }))
}

/** The metrics a viz can show at all. */
export function metricAllowedForViz(viz: Viz, metric: MetricId): boolean {
  return viz === 'kpi' ? hasHeadline(metric) : viz !== 'stat'
}

export function dimensionsFor(metric: MetricId): DimensionId[] {
  return (Object.keys(DIMENSIONS) as DimensionId[]).filter((d) => supportsGroupBy(metric, d))
}

/** Every tile a stat widget can show, in display order. */
export const STAT_OPTIONS: readonly WidgetStatId[] = [
  ...ALL_METRICS.filter(hasHeadline),
  'requests_per_min',
  'cost_per_1k_tokens',
  'win_rate',
]

export function statLabel(id: WidgetStatId): string {
  return id === 'win_rate' ? 'Win rate' : statDef(id).label
}

/** Length in Unicode code points, as the server counts. */
export function runeLength(s: string): number {
  return [...s].length
}

export function validateDashboardName(name: string): string | null {
  const n = runeLength(name.trim())
  if (n === 0) return 'Enter a name.'
  if (n > MAX_DASHBOARD_NAME) return `Use at most ${MAX_DASHBOARD_NAME} characters.`
  return null
}

export function validateDashboardDescription(description: string): string | null {
  return runeLength(description.trim()) > MAX_DASHBOARD_DESCRIPTION
    ? `Use at most ${MAX_DASHBOARD_DESCRIPTION} characters.`
    : null
}

/**
 * One widget against the server's rules; null when valid. Editor-only
 * preferences (the errors drill on error metrics, one unit per time series,
 * no repeated tile) live in the draft helpers instead, so a widget the server
 * accepted never blocks a save.
 */
export function validateWidget(spec: WidgetSpec): string | null {
  if (!WIDGET_ID_PATTERN.test(spec.id)) {
    return 'Id must be 1 to 64 letters, digits, ".", "_" or "-".'
  }
  const t = runeLength(spec.title)
  if (t === 0 || t > MAX_WIDGET_TITLE) return `Title must be 1 to ${MAX_WIDGET_TITLE} characters.`
  switch (spec.viz) {
    case 'kpi':
      if (!hasHeadline(spec.metric)) return `${METRICS[spec.metric].label} has no headline value, so it cannot be a KPI.`
      return null
    case 'timeseries':
      if (spec.metrics.length === 0 || spec.metrics.length > MAX_TIMESERIES_METRICS) {
        return `Pick 1 to ${MAX_TIMESERIES_METRICS} metrics.`
      }
      return null
    case 'grouped':
    case 'topn':
      if (!supportsGroupBy(spec.metric, spec.groupBy)) {
        return `${METRICS[spec.metric].label} cannot be split by ${DIMENSIONS[spec.groupBy].label.toLowerCase()}.`
      }
      if (spec.limit !== undefined && (spec.limit < 0 || spec.limit > MAX_WIDGET_LIMIT || !Number.isInteger(spec.limit))) {
        return `Groups must be a whole number from 0 to ${MAX_WIDGET_LIMIT}.`
      }
      return null
    case 'stat':
      if (spec.stats.length === 0 || spec.stats.length > MAX_STAT_TILES) {
        return `Pick 1 to ${MAX_STAT_TILES} stats.`
      }
      if (spec.stats.some((s) => !STAT_OPTIONS.includes(s))) return 'One of the stats cannot be a tile.'
      return null
  }
}

/** The whole list: the cap, unique ids, then each widget, numbered like the server. */
export function validateWidgetList(specs: readonly WidgetSpec[]): string | null {
  if (specs.length > MAX_DASHBOARD_WIDGETS) {
    return `A dashboard can hold at most ${MAX_DASHBOARD_WIDGETS} widgets.`
  }
  const seen = new Set<string>()
  for (const [i, spec] of specs.entries()) {
    const err = validateWidget(spec)
    if (err) return `Widget ${i + 1}: ${err}`
    if (seen.has(spec.id)) return `Widget ${i + 1}: its id is used twice.`
    seen.add(spec.id)
  }
  return null
}

/** A short id not in `taken`. Avoids crypto.randomUUID, which plain http lacks. */
export function newWidgetId(taken: Iterable<string>): string {
  const used = new Set(taken)
  for (;;) {
    const id = `w-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`
    if (!used.has(id)) return id
  }
}

/** Copies specs with fresh ids, for "save tab as dashboard". */
export function cloneWidgets(specs: readonly WidgetSpec[]): WidgetSpec[] {
  const taken = new Set<string>()
  return specs.map((spec) => {
    const id = newWidgetId(taken)
    taken.add(id)
    return structuredCloneSpec({ ...spec, id })
  })
}

function structuredCloneSpec(spec: WidgetSpec): WidgetSpec {
  return JSON.parse(JSON.stringify(spec)) as WidgetSpec
}

// ─── Editor draft ─────────────────────────────────────────────────────

/** Every field the add/edit form shows, whatever the viz. */
export type WidgetDraft = {
  id: string
  title: string
  /** False until the user types a title, so the title follows the metric. */
  titleEdited: boolean
  viz: Viz
  size: WidgetSize
  metric: MetricId | null
  metrics: MetricId[]
  groupBy: DimensionId | null
  limit: number
  compare: boolean
  large: boolean
  drill: boolean
  stats: WidgetStatId[]
}

export function emptyDraft(id: string): WidgetDraft {
  return {
    id,
    title: '',
    titleEdited: false,
    viz: 'kpi',
    size: 'third',
    metric: null,
    metrics: [],
    groupBy: null,
    limit: 0,
    compare: false,
    large: false,
    drill: false,
    stats: [],
  }
}

export function draftFromSpec(spec: WidgetSpec): WidgetDraft {
  const d: WidgetDraft = {
    ...emptyDraft(spec.id),
    title: spec.title,
    titleEdited: true,
    viz: spec.viz,
    size: spec.size ?? 'full',
  }
  switch (spec.viz) {
    case 'kpi':
      return { ...d, metric: spec.metric, metrics: [spec.metric], large: !!spec.large, drill: spec.drill === 'errors' }
    case 'timeseries':
      return { ...d, metric: spec.metrics[0] ?? null, metrics: [...spec.metrics], compare: !!spec.compare }
    case 'grouped':
    case 'topn':
      return { ...d, metric: spec.metric, metrics: [spec.metric], groupBy: spec.groupBy, limit: spec.limit ?? 0 }
    case 'stat':
      return { ...d, stats: [...spec.stats] }
  }
}

/** A title from the chosen fields, used until the user types one. */
export function suggestTitle(d: WidgetDraft): string {
  switch (d.viz) {
    case 'kpi':
      return d.metric ? METRICS[d.metric].label : ''
    case 'timeseries':
      return d.metrics.length > 0 ? d.metrics.map((m) => METRICS[m].label).join(', ') : ''
    case 'grouped':
    case 'topn':
      if (!d.metric) return ''
      return d.groupBy
        ? `${METRICS[d.metric].label} by ${DIMENSIONS[d.groupBy].label.toLowerCase()}`
        : METRICS[d.metric].label
    case 'stat':
      return d.stats.length > 0 ? 'Stats' : ''
  }
}

function withTitle(d: WidgetDraft): WidgetDraft {
  if (d.titleEdited) return d
  return { ...d, title: suggestTitle(d).slice(0, MAX_WIDGET_TITLE) }
}

export function setDraftTitle(d: WidgetDraft, title: string): WidgetDraft {
  return { ...d, title, titleEdited: title.length > 0 }
}

/**
 * Changing the metric drops whatever no longer fits it: a dimension outside
 * its population and the errors drill on a non-error metric.
 */
export function setDraftMetric(d: WidgetDraft, metric: MetricId): WidgetDraft {
  return withTitle({
    ...d,
    metric,
    metrics: [metric],
    groupBy: d.groupBy && supportsGroupBy(metric, d.groupBy) ? d.groupBy : null,
    drill: d.drill && supportsErrorDrill(metric),
  })
}

export function setDraftGroupBy(d: WidgetDraft, groupBy: DimensionId): WidgetDraft {
  return withTitle({ ...d, groupBy })
}

/** Keeps the chosen metric where the new viz can show it. */
export function setDraftViz(d: WidgetDraft, viz: Viz): WidgetDraft {
  const carried = d.viz === 'timeseries' ? (d.metrics[0] ?? null) : d.metric
  const metric = carried && metricAllowedForViz(viz, carried) ? carried : null
  const next: WidgetDraft = {
    ...d,
    viz,
    metric,
    metrics: viz === 'timeseries' && d.viz === 'timeseries' ? d.metrics : metric ? [metric] : [],
    groupBy: metric && d.groupBy && supportsGroupBy(metric, d.groupBy) ? d.groupBy : null,
    drill: d.drill && !!metric && supportsErrorDrill(metric),
  }
  return withTitle(next)
}

/**
 * Metrics a time series can add next. One chart has one axis, so every line
 * must share the first metric's unit; the server does not require this.
 */
export function seriesMetricSelectable(d: WidgetDraft, metric: MetricId): boolean {
  if (d.metrics.includes(metric)) return true
  if (d.metrics.length >= MAX_TIMESERIES_METRICS) return false
  const first = d.metrics[0]
  return !first || METRICS[first].unit === METRICS[metric].unit
}

export function toggleDraftSeriesMetric(d: WidgetDraft, metric: MetricId): WidgetDraft {
  if (d.metrics.includes(metric)) {
    const metrics = d.metrics.filter((m) => m !== metric)
    return withTitle({ ...d, metrics, metric: metrics[0] ?? null })
  }
  if (!seriesMetricSelectable(d, metric)) return d
  const metrics = [...d.metrics, metric]
  return withTitle({ ...d, metrics, metric: metrics[0] ?? null })
}

export function toggleDraftStat(d: WidgetDraft, stat: WidgetStatId): WidgetDraft {
  if (d.stats.includes(stat)) return withTitle({ ...d, stats: d.stats.filter((s) => s !== stat) })
  if (d.stats.length >= MAX_STAT_TILES) return d
  return withTitle({ ...d, stats: [...d.stats, stat] })
}

/** Builds the spec the form describes, or says what is missing. */
export function draftToSpec(d: WidgetDraft): { spec: WidgetSpec } | { error: string } {
  const base = { id: d.id, title: d.title.trim(), size: d.size }
  let spec: WidgetSpec
  switch (d.viz) {
    case 'kpi':
      if (!d.metric) return { error: 'Pick a metric.' }
      spec = {
        ...base,
        viz: 'kpi',
        metric: d.metric,
        ...(d.large ? { large: true } : {}),
        ...(d.drill && supportsErrorDrill(d.metric) ? { drill: 'errors' as const } : {}),
      }
      break
    case 'timeseries':
      if (d.metrics.length === 0) return { error: 'Pick at least one metric.' }
      spec = { ...base, viz: 'timeseries', metrics: [...d.metrics], ...(d.compare ? { compare: true } : {}) }
      break
    case 'grouped':
    case 'topn':
      if (!d.metric) return { error: 'Pick a metric.' }
      if (!d.groupBy) return { error: 'Pick a dimension to split by.' }
      spec = {
        ...base,
        viz: d.viz,
        metric: d.metric,
        groupBy: d.groupBy,
        ...(d.limit > 0 ? { limit: d.limit } : {}),
      }
      break
    case 'stat':
      if (d.stats.length === 0) return { error: 'Pick at least one stat.' }
      spec = { ...base, viz: 'stat', stats: [...d.stats] }
      break
  }
  const err = validateWidget(spec)
  return err ? { error: err } : { spec }
}
