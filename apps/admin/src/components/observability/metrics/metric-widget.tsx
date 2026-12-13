import { useMemo, useRef, useState, type ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { SkelBlock } from '@everstack/ui/rows'
import { cn } from '@everstack/utils/functions/cn'
import {
  useMetricSeries,
  useMetricSeriesList,
  useMetricsBreakdown,
  useMetricsDashboard,
  useMetricsTable,
  type MetricsQueryFilters,
} from '@/hooks/observability/use-metrics'
import { useOutcomeDashboard } from '@/hooks/observability/use-outcomes'
import { formatProviderName } from '../../providers/provider-icon'
import {
  DIMENSIONS,
  METRICS,
  OTHER_SERIES,
  REQUEST_KIND_LABELS,
  type DimensionId,
  type MetricId,
  type RequestKind,
} from './catalog'
import type { Granularity } from './buckets'
import { deltaBadge } from './delta'
import { formatByUnit, formatMaybe, formatPerMinute } from './format'
import { KpiChartCard } from './kpi-chart-card'
import { MetricMultiChart } from './metric-multi-chart'
import { isEmptyModel, seriesModel, type ChartLine } from './series-model'
import { readStat, statDef, type StatId } from './stats'
import {
  DeltaPill,
  WidgetError,
  WidgetTitle,
  lineColor,
  useTimeChartOption,
  widgetState,
  type ChartMode,
  type DrawnLine,
} from './time-chart'
import { TopNCard } from './top-n-card'
import { MetricsTableCard } from './metrics-table-card'
import { nextSort, type TableSort } from './table-model'
import { windowMs } from './time-window'
import {
  DEFAULT_TABLE_LIMIT,
  DEFAULT_TOPN_LIMIT,
  rowDrill,
  widgetInfo,
  type GroupedWidget,
  type KpiWidget,
  type RowDrill,
  type StatWidget,
  type TableWidget,
  type TimeseriesWidget,
  type TopNWidget,
  type WidgetSpec,
} from './widgets'

const { Card, CardContent, useChartMode, semantic, brandPalette } = ui

export type TraceLinkParams = Partial<
  Record<'statusCode' | 'query' | 'sessionId' | 'userId' | 'metadata' | 'environment' | 'from' | 'to', string>
>

/** Dimensions that are also page filters. */
export type FilterDimension = 'model' | 'provider' | 'environment' | 'kind'

/** What every widget needs from the page; specs stay plain data. */
export type WidgetContext = {
  filters: MetricsQueryFilters
  granularity: Granularity
  providerKeyNames: Record<string, { name: string; provider: string }>
  openTraces: (params: TraceLinkParams) => void
  setFilter: (dim: FilterDimension, value: string) => void
  /** The page clock; chart buckets ending after it are still filling. */
  nowMs: number
}

export function MetricWidget({ spec, ctx }: { spec: WidgetSpec; ctx: WidgetContext }) {
  switch (spec.viz) {
    case 'kpi':
      return <KpiWidgetView spec={spec} ctx={ctx} />
    case 'timeseries':
      return <TimeseriesWidgetView spec={spec} ctx={ctx} />
    case 'grouped':
      return <GroupedWidgetView spec={spec} ctx={ctx} />
    case 'topn':
      return <TopNWidgetView spec={spec} ctx={ctx} />
    case 'stat':
      return <StatWidgetView spec={spec} ctx={ctx} />
    case 'table':
      return <TableWidgetView spec={spec} ctx={ctx} />
  }
}

function kpiColor(metric: MetricId, mode: ChartMode): string {
  const m = METRICS[metric]
  if (m.unit === 'percent' || metric === 'error_count') return semantic(mode).error
  if (m.unit === 'usd') return semantic(mode).success
  if (m.unit === 'ms') return brandPalette(mode)[6] ?? semantic(mode).info
  return semantic(mode).info
}

/**
 * The dashboard is always asked for the previous period, so headline values
 * always carry a delta. A placeholder without a previous message (a response
 * still loading for new filters) would mark everything "new"; skip it.
 */
function showDelta(isPlaceholder: boolean, hasPrevious: boolean): boolean {
  return hasPrevious || !isPlaceholder
}

function minutesOf(w: { start: string; end: string } | undefined): number {
  return w ? windowMs(w) / 60_000 : 0
}

function KpiWidgetView({ spec, ctx }: { spec: KpiWidget; ctx: WidgetContext }) {
  const mode = useChartMode()
  const def = METRICS[spec.metric]
  const dash = useMetricsDashboard(ctx.filters)
  const series = useMetricSeries(ctx.filters, {
    metric: spec.metric,
    granularity: ctx.granularity,
    compare: true,
  })

  const d = dash.data
  const minutes = minutesOf(d?.window)
  const value = readStat(spec.metric, d?.response.dashboard, minutes)
  const previous = d?.response.previous
    ? readStat(spec.metric, d.response.previous, minutes)
    : undefined
  const badge = showDelta(dash.isPlaceholderData, !!d?.response.previous)
    ? deltaBadge(value, previous, def.lowerIsBetter)
    : null

  const model = useMemo(
    () =>
      series.data
        ? seriesModel(series.data.response, series.data.window, { withPrevious: ctx.filters.compare })
        : null,
    [series.data, ctx.filters.compare],
  )
  const lines = useMemo<DrawnLine[] | null>(() => {
    if (!model) return null
    const color = kpiColor(spec.metric, mode)
    return model.lines.map((l, i) => ({
      ...l,
      name: l.previous ? 'Previous' : 'Current',
      color: l.previous ? lineColor(l, i, mode) : color,
    }))
  }, [model, spec.metric, mode])
  const option = useTimeChartOption(lines, model?.axis ?? null, def.unit, false, ctx.nowMs, !spec.large)

  const stepMs = model?.axis.stepMs
  const starts = model?.axis.starts
  const bucketRange =
    starts && starts.length > 0
      ? { first: starts[0]!, last: starts[starts.length - 1]! }
      : undefined
  const onBucketClick =
    spec.drill === 'errors' && stepMs
      ? (bucketStart: number) =>
          ctx.openTraces({
            statusCode: 'ERROR',
            from: new Date(bucketStart).toISOString(),
            to: new Date(bucketStart + stepMs).toISOString(),
          })
      : undefined

  return (
    <KpiChartCard
      title={spec.title}
      info={widgetInfo(spec)}
      value={value == null ? undefined : formatMaybe(def.unit, value)}
      valueState={d ? 'ready' : dash.isError ? 'error' : 'loading'}
      badge={badge}
      chartState={widgetState({
        isPending: series.isPending,
        isError: series.isError,
        hasData: !!model,
        isEmpty: !model || isEmptyModel(model.lines, model.zeroFilled),
      })}
      option={option}
      large={spec.large}
      height={spec.large ? 252 : 152}
      onRetryValue={() => void dash.refetch()}
      onRetryChart={() => void series.refetch()}
      stepMs={stepMs}
      bucketRange={bucketRange}
      onBucketClick={onBucketClick}
    />
  )
}

function TimeseriesWidgetView({ spec, ctx }: { spec: TimeseriesWidget; ctx: WidgetContext }) {
  const mode = useChartMode()
  const unit = METRICS[spec.metrics[0]!].unit
  const withPrevious = ctx.filters.compare && !!spec.compare && spec.metrics.length === 1
  const results = useMetricSeriesList(
    ctx.filters,
    spec.metrics.map((metric) => ({
      metric,
      granularity: ctx.granularity,
      compare: spec.compare && spec.metrics.length === 1,
    })),
  )

  const datas = useLastComplete(useShallowStable(results.map((r) => r.data)))
  const allData = datas.every((x) => !!x)
  const anyError = results.some((r) => r.isError && !r.data)
  const lines = useMemo<DrawnLine[] | null>(() => {
    if (!datas.every((x) => !!x)) return null
    const out: DrawnLine[] = []
    datas.forEach((data, mi) => {
      const metric = spec.metrics[mi]!
      const model = seriesModel(data!.response, data!.window, { withPrevious })
      for (const l of model.lines) {
        const current = !l.previous
        out.push({
          ...l,
          name: current ? METRICS[metric].label : `${METRICS[metric].label} (previous)`,
          color: lineColor(l, mi, mode),
        })
      }
    })
    return out
  }, [datas, withPrevious, mode, spec.metrics])
  const first = datas[0]
  const axis = useMemo(
    () => (first ? seriesModel(first.response, first.window).axis : null),
    [first],
  )
  const zeroFilled = datas.every((x) => x?.response.zeroFilled)

  return (
    <MetricMultiChart
      title={spec.title}
      info={widgetInfo(spec)}
      unit={unit}
      lines={lines ?? []}
      axis={axis}
      nowMs={ctx.nowMs}
      state={
        anyError
          ? 'error'
          : widgetState({
              isPending: !allData,
              isError: false,
              hasData: !!lines,
              isEmpty: !lines || isEmptyModel(lines, zeroFilled),
            })
      }
      onRetry={() => results.forEach((r) => r.isError && void r.refetch())}
    />
  )
}

function groupLabel(
  dim: DimensionId,
  key: string,
  keyNames: WidgetContext['providerKeyNames'],
): string {
  if (dim === 'provider_api_key_id') return keyNames[key]?.name ?? key
  return key
}

/**
 * useQueries starts a fresh observer when a key changes, so unlike useQuery
 * it has no previous data to show while the next window loads. Keep the last
 * complete set instead; each entry carries its own window, so the axis stays
 * consistent with the data.
 */
function useLastComplete<T>(items: (T | undefined)[]): (T | undefined)[] {
  const ref = useRef<(T | undefined)[] | null>(null)
  if (items.every((x) => x !== undefined)) {
    ref.current = items
    return items
  }
  return ref.current && ref.current.length === items.length ? ref.current : items
}

/** The same array instance while its items are identical, for memo deps. */
function useShallowStable<T>(items: T[]): T[] {
  const ref = useRef(items)
  const prev = ref.current
  if (prev.length !== items.length || prev.some((x, i) => x !== items[i])) {
    ref.current = items
  }
  return ref.current
}

function GroupedWidgetView({ spec, ctx }: { spec: GroupedWidget; ctx: WidgetContext }) {
  const mode = useChartMode()
  const def = METRICS[spec.metric]
  const q = useMetricSeries(ctx.filters, {
    metric: spec.metric,
    groupBy: spec.groupBy,
    granularity: ctx.granularity,
    limit: spec.limit,
  })
  const model = useMemo(
    () => (q.data ? seriesModel(q.data.response, q.data.window) : null),
    [q.data],
  )
  const keyNames = ctx.providerKeyNames
  const lines = useMemo<DrawnLine[] | null>(
    () =>
      model
        ? model.lines.map((l: ChartLine, i) => ({
            ...l,
            name: l.key === OTHER_SERIES ? 'Other' : groupLabelFor(spec.groupBy, l.key, keyNames),
            color: lineColor(l, i, mode),
          }))
        : null,
    [model, spec.groupBy, keyNames, mode],
  )

  return (
    <MetricMultiChart
      title={spec.title}
      info={widgetInfo(spec)}
      unit={def.unit}
      stacked={def.additive}
      lines={lines ?? []}
      axis={model?.axis ?? null}
      nowMs={ctx.nowMs}
      state={widgetState({
        isPending: q.isPending,
        isError: q.isError,
        hasData: !!model,
        isEmpty: !model || model.lines.length === 0 || isEmptyModel(model.lines, model.zeroFilled),
      })}
      onRetry={() => void q.refetch()}
    />
  )
}

function groupLabelFor(dim: DimensionId, key: string, keyNames: WidgetContext['providerKeyNames']): string {
  if (dim === 'kind') return REQUEST_KIND_LABELS[key as RequestKind] ?? key
  if (dim === 'provider') return formatProviderName(key)
  return groupLabel(dim, key, keyNames)
}

/** Traces-page filters for one group, plus errors-only when the metric counts errors. */
function traceLink(dim: DimensionId, metric: MetricId, key: string): TraceLinkParams | null {
  const errors = metric === 'error_count' ? { statusCode: 'ERROR' } : {}
  switch (dim) {
    case 'trace_name':
      return { query: key, ...errors }
    case 'session':
      return { sessionId: key, ...errors }
    case 'user':
      return { userId: key, ...errors }
    case 'environment':
      return { environment: key, ...errors }
    case 'provider_api_key_id':
      return { metadata: `provider.api_key_id=${key}`, ...errors }
    default:
      return null
  }
}

/** The click handler for rows of a dimension, or undefined when rows do nothing. */
function rowClick(
  ctx: WidgetContext,
  dim: DimensionId,
  drill: RowDrill | null,
  metric: MetricId,
): ((key: string) => void) | undefined {
  if (drill === 'filter') {
    if (dim === 'model' || dim === 'provider' || dim === 'environment' || dim === 'kind') {
      return (key) => ctx.setFilter(dim, key)
    }
    return undefined
  }
  if (drill === 'traces' && traceLink(dim, metric, '') !== null) {
    return (key) => {
      const params = traceLink(dim, metric, key)
      if (params) ctx.openTraces(params)
    }
  }
  return undefined
}

/** Hover text for a clickable row; literal per dimension. */
const DRILL_HINT: Partial<Record<DimensionId, Partial<Record<RowDrill, string>>>> = {
  model: { filter: 'Filter the page to this model' },
  provider: { filter: 'Filter the page to this provider' },
  environment: { filter: 'Filter the page to this environment', traces: 'Open traces in this environment' },
  kind: { filter: 'Filter the page to this kind' },
  user: { traces: 'Open traces for this user' },
  session: { traces: 'Open traces for this session' },
  trace_name: { traces: 'Open traces with this name' },
  provider_api_key_id: { traces: 'Open traces that used this key' },
}

function TopNWidgetView({ spec, ctx }: { spec: TopNWidget; ctx: WidgetContext }) {
  const def = METRICS[spec.metric]
  const q = useMetricsBreakdown(ctx.filters, spec.metric, spec.groupBy, spec.limit ?? DEFAULT_TOPN_LIMIT)
  const rows = q.data?.rows ?? []
  const drill = rowDrill(spec)
  const onRowClick = rowClick(ctx, spec.groupBy, drill, spec.metric)
  const keyNames = ctx.providerKeyNames

  return (
    <TopNCard
      title={spec.title}
      info={widgetInfo(spec)}
      state={widgetState({
        isPending: q.isPending,
        isError: q.isError,
        hasData: !!q.data,
        isEmpty: rows.length === 0,
      })}
      rows={rows}
      totalGroups={q.data?.totalGroups}
      // A placeholder may be the compare-off response, whose rows have no
      // previous values; it would show every row as "new".
      compare={ctx.filters.compare && !q.isPlaceholderData}
      lowerIsBetter={def.lowerIsBetter}
      valueFormatter={(v) => formatByUnit(def.unit, v)}
      labelFormatter={(key) => groupLabelFor(spec.groupBy, key, keyNames)}
      onRowClick={onRowClick}
      drillHint={drill ? DRILL_HINT[spec.groupBy]?.[drill] : undefined}
      onRetry={() => void q.refetch()}
    />
  )
}

function TableWidgetView({ spec, ctx }: { spec: TableWidget; ctx: WidgetContext }) {
  const [sort, setSort] = useState<TableSort>({
    by: spec.sortBy ?? spec.metrics[0]!,
    ascending: false,
  })
  const limit = spec.limit ?? DEFAULT_TABLE_LIMIT
  const q = useMetricsTable(ctx.filters, {
    groupBy: spec.groupBy,
    metrics: spec.metrics,
    sortBy: sort.by,
    ascending: sort.ascending,
    limit,
  })
  const rows = q.data?.rows ?? []
  const drill = rowDrill(spec)
  const keyNames = ctx.providerKeyNames
  const firstMetric = spec.metrics[0]!

  return (
    <MetricsTableCard
      title={spec.title}
      info={widgetInfo(spec)}
      state={widgetState({
        isPending: q.isPending,
        isError: q.isError,
        hasData: !!q.data,
        isEmpty: rows.length === 0,
      })}
      keyLabel={DIMENSIONS[spec.groupBy].label}
      metrics={spec.metrics}
      rows={rows}
      totalGroups={q.data ? Number(q.data.totalGroups) : undefined}
      sort={sort}
      onSort={(m) => setSort((prev) => nextSort(prev, m))}
      compare={ctx.filters.compare}
      expectedRows={limit}
      updating={q.isPlaceholderData && q.isFetching}
      rowLabel={(key) => groupLabelFor(spec.groupBy, key, keyNames)}
      rowProvider={(row) =>
        spec.groupBy === 'provider' ? row.key : row.provider || undefined
      }
      drillHint={drill ? DRILL_HINT[spec.groupBy]?.[drill] : undefined}
      drillKind={drill ?? undefined}
      onRowClick={rowClick(ctx, spec.groupBy, drill, firstMetric)}
      onRetry={() => void q.refetch()}
    />
  )
}

/**
 * Tiles sit four to a row on a 12-column grid; a short last row spreads its
 * tiles across the full width instead of leaving a hole.
 */
const STAT_SPAN: Record<number, string> = {
  1: 'md:col-span-12',
  2: 'md:col-span-6',
  3: 'md:col-span-4',
  4: 'md:col-span-3',
}

function statSpan(index: number, count: number): string {
  const lastRow = count % 4
  const inLastRow = lastRow > 0 && index >= count - lastRow
  return STAT_SPAN[inLastRow ? lastRow : 4]!
}

function StatWidgetView({ spec, ctx }: { spec: StatWidget; ctx: WidgetContext }) {
  return spec.stats.includes('win_rate') ? (
    <StatRowWithWinRate spec={spec} ctx={ctx} />
  ) : (
    <StatRow stats={spec.stats} ctx={ctx} />
  )
}

/** Only rows that show win rate ask the outcomes API. */
function StatRowWithWinRate({ spec, ctx }: { spec: StatWidget; ctx: WidgetContext }) {
  const outcomes = useOutcomeDashboard({
    startTime: ctx.filters.startTime,
    endTime: ctx.filters.endTime,
  })
  const rates = outcomes.data?.verdictRates
  const judged = rates ? Number(rates.sampleSize) : 0
  // Most tenants judge no outcomes; a permanent "No data" tile is noise.
  const stats = spec.stats.filter((id) => id !== 'win_rate' || judged > 0)
  return (
    <StatRow
      stats={stats}
      ctx={ctx}
      winRate={
        <StatTile
          label="Win rate"
          info={WIN_RATE_INFO}
          state="ready"
          value={formatMaybe('percent', rates?.winRate)}
          sub={`${judged} judged`}
          badge={null}
          onRetry={() => void outcomes.refetch()}
        />
      }
    />
  )
}

function StatRow({
  stats,
  ctx,
  winRate,
}: {
  stats: StatWidget['stats']
  ctx: WidgetContext
  winRate?: ReactNode
}) {
  return (
    <div className="grid grid-cols-2 gap-2 md:grid-cols-12">
      {stats.map((id, i) => (
        <div key={id} className={cn('min-w-0', statSpan(i, stats.length))}>
          {id === 'win_rate' ? winRate : <DashboardStatTile id={id} ctx={ctx} />}
        </div>
      ))}
    </div>
  )
}

function DashboardStatTile({ id, ctx }: { id: StatId; ctx: WidgetContext }) {
  const def = statDef(id)
  const dash = useMetricsDashboard(ctx.filters)
  const d = dash.data
  const minutes = minutesOf(d?.window)
  const value = readStat(id, d?.response.dashboard, minutes)
  const previous = d?.response.previous ? readStat(id, d.response.previous, minutes) : undefined
  const text =
    id === 'requests_per_min' && typeof value === 'number'
      ? formatPerMinute(value)
      : formatMaybe(def.unit, value)
  return (
    <StatTile
      label={def.label}
      info={def.definition}
      state={d ? 'ready' : dash.isError ? 'error' : 'loading'}
      value={text}
      badge={
        showDelta(dash.isPlaceholderData, !!d?.response.previous)
          ? deltaBadge(value, previous, def.lowerIsBetter)
          : null
      }
      onRetry={() => void dash.refetch()}
    />
  )
}

const WIN_RATE_INFO =
  'Share of judged agent outcomes rated a win in the window. Not affected by the model, provider and environment filters.'

function StatTile({
  label,
  info,
  state,
  value,
  sub,
  badge,
  onRetry,
}: {
  label: string
  info: string
  state: 'loading' | 'error' | 'ready'
  value: string
  sub?: string
  badge: ReturnType<typeof deltaBadge>
  onRetry: () => void
}) {
  return (
    <Card className="h-full border-brand-main-700 bg-brand-main-950/80 rounded">
      <CardContent className="px-3">
        <WidgetTitle title={label} info={info} />
        <div className="mt-1 flex min-h-6 flex-wrap items-center gap-x-2 gap-y-1">
          {state === 'loading' ? (
            <SkelBlock className="h-5 w-16" />
          ) : state === 'error' ? (
            <WidgetError compact onRetry={onRetry} />
          ) : (
            <>
              <span className="font-mono text-lg font-semibold text-white light:text-brand-main-50">
                {value}
              </span>
              <DeltaPill badge={badge} />
              {sub && (
                <span className="text-[10px] text-brand-main-450">{sub}</span>
              )}
            </>
          )}
        </div>
      </CardContent>
    </Card>
  )
}

/** Labels for the show/hide menu. */
export function widgetMenuLabel(spec: WidgetSpec): string {
  if (spec.viz === 'grouped' || spec.viz === 'topn') {
    return spec.title || `${METRICS[spec.metric].label} by ${DIMENSIONS[spec.groupBy].label}`
  }
  return spec.title
}
