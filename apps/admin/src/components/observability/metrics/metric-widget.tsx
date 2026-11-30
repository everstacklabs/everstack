import { useMemo, useRef, type ReactNode } from 'react'
import {
  Activity,
  AlertTriangle,
  Clock,
  Coins,
  DollarSign,
  Hash,
  Trophy,
  Zap,
} from 'lucide-react'
import { ui } from '@everstack/ui'
import {
  useMetricSeries,
  useMetricSeriesList,
  useMetricsBreakdown,
  useMetricsDashboard,
  type MetricsQueryFilters,
} from '@/hooks/observability/use-metrics'
import { useOutcomeDashboard } from '@/hooks/observability/use-outcomes'
import { DIMENSIONS, METRICS, type DimensionId, type MetricId, type Unit } from './catalog'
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
import { windowMs } from './time-window'
import {
  DEFAULT_TOPN_LIMIT,
  widgetInfo,
  type GroupedWidget,
  type KpiWidget,
  type StatWidget,
  type TimeseriesWidget,
  type TopNWidget,
  type WidgetSpec,
} from './widgets'

const { Card, CardContent, useChartMode, semantic, brandPalette } = ui

export type TraceLinkParams = Partial<
  Record<'statusCode' | 'query' | 'sessionId' | 'userId' | 'metadata' | 'environment' | 'from' | 'to', string>
>

/** What every widget needs from the page; specs stay plain data. */
export type WidgetContext = {
  filters: MetricsQueryFilters
  granularity: Granularity
  providerKeyNames: Record<string, { name: string; provider: string }>
  openTraces: (params: TraceLinkParams) => void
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
 * Deltas only from a response that was asked for the previous period. Right
 * after Compare is switched on, the placeholder is the compare-off response,
 * which has no previous message and would mark everything "new".
 */
function showDelta(ctx: WidgetContext, isPlaceholder: boolean, hasPrevious: boolean): boolean {
  return ctx.filters.compare && (hasPrevious || !isPlaceholder)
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
  const badge = showDelta(ctx, dash.isPlaceholderData, !!d?.response.previous)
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
  const option = useTimeChartOption(lines, model?.axis ?? null, def.unit, false)

  const stepMs = model?.axis.stepMs
  const onEvents =
    spec.drill === 'errors' && stepMs
      ? {
          click: (params: { value?: unknown; data?: unknown }) => {
            if ((params.data as { originalTs?: number } | undefined)?.originalTs !== undefined) return
            const v = (params.data as { value?: unknown[] } | undefined)?.value
            const ts = Array.isArray(v) ? Number(v[0]) : NaN
            if (!Number.isFinite(ts)) return
            ctx.openTraces({
              statusCode: 'ERROR',
              from: new Date(ts).toISOString(),
              to: new Date(ts + stepMs).toISOString(),
            })
          },
        }
      : undefined

  return (
    <KpiChartCard
      title={spec.title}
      info={widgetInfo(spec)}
      value={formatMaybe(def.unit, value)}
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
      height={spec.large ? 252 : 168}
      onRetryValue={() => void dash.refetch()}
      onRetryChart={() => void series.refetch()}
      onEvents={onEvents}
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
            name: groupLabel(spec.groupBy, l.key, keyNames),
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

function traceLink(spec: TopNWidget, key: string): TraceLinkParams | null {
  const errors = spec.metric === 'error_count' ? { statusCode: 'ERROR' } : {}
  switch (spec.groupBy) {
    case 'model':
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

function TopNWidgetView({ spec, ctx }: { spec: TopNWidget; ctx: WidgetContext }) {
  const def = METRICS[spec.metric]
  const q = useMetricsBreakdown(ctx.filters, spec.metric, spec.groupBy, spec.limit ?? DEFAULT_TOPN_LIMIT)
  const rows = q.data?.rows ?? []
  const linkable = traceLink(spec, '') !== null
  const isKeys = spec.groupBy === 'provider_api_key_id'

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
      labelFormatter={isKeys ? (key) => ctx.providerKeyNames[key]?.name ?? key : undefined}
      onRowClick={
        linkable
          ? (key) => {
              const params = traceLink(spec, key)
              if (params) ctx.openTraces(params)
            }
          : undefined
      }
      onRetry={() => void q.refetch()}
    />
  )
}

const UNIT_ICON: Record<Unit, ReactNode> = {
  count: <Activity className="h-4 w-4" />,
  ms: <Clock className="h-4 w-4" />,
  usd: <DollarSign className="h-4 w-4" />,
  percent: <AlertTriangle className="h-4 w-4" />,
  tokens: <Hash className="h-4 w-4" />,
  tokens_per_sec: <Zap className="h-4 w-4" />,
}

function StatWidgetView({ spec, ctx }: { spec: StatWidget; ctx: WidgetContext }) {
  return (
    <div
      className={
        spec.stats.length > 8
          ? 'grid grid-cols-2 gap-2 md:grid-cols-3 xl:grid-cols-6'
          : 'grid grid-cols-2 gap-2 md:grid-cols-4'
      }
    >
      {spec.stats.map((id) =>
        id === 'win_rate' ? (
          <WinRateTile key={id} ctx={ctx} />
        ) : (
          <DashboardStatTile key={id} id={id} ctx={ctx} />
        ),
      )}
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
      icon={id === 'cost_per_1k_tokens' || id === 'cost_per_request' ? <Coins className="h-4 w-4" /> : UNIT_ICON[def.unit]}
      label={def.label}
      info={def.definition}
      state={d ? 'ready' : dash.isError ? 'error' : 'loading'}
      value={text}
      badge={
        showDelta(ctx, dash.isPlaceholderData, !!d?.response.previous)
          ? deltaBadge(value, previous, def.lowerIsBetter)
          : null
      }
      onRetry={() => void dash.refetch()}
    />
  )
}

const WIN_RATE_INFO =
  'Share of judged agent outcomes rated a win in the window. Not affected by the model, provider and environment filters.'

function WinRateTile({ ctx }: { ctx: WidgetContext }) {
  const q = useOutcomeDashboard({
    startTime: ctx.filters.startTime,
    endTime: ctx.filters.endTime,
  })
  const rates = q.data?.verdictRates
  const n = rates ? Number(rates.sampleSize) : 0
  return (
    <StatTile
      icon={<Trophy className="h-4 w-4" />}
      label={n > 0 ? `Win rate (n=${n})` : 'Win rate'}
      info={WIN_RATE_INFO}
      state={q.data ? 'ready' : q.isError ? 'error' : 'loading'}
      value={rates && n > 0 ? formatMaybe('percent', rates.winRate) : 'No data'}
      badge={null}
      onRetry={() => void q.refetch()}
    />
  )
}

function StatTile({
  icon,
  label,
  info,
  state,
  value,
  badge,
  onRetry,
}: {
  icon: ReactNode
  label: string
  info: string
  state: 'loading' | 'error' | 'ready'
  value: string
  badge: ReturnType<typeof deltaBadge>
  onRetry: () => void
}) {
  return (
    <Card className="border-brand-main-600 bg-brand-main-900/50 rounded">
      <CardContent>
        <div className="flex items-center gap-2 min-w-0">
          <div className="p-2.5 rounded bg-brand-secondary-600/20 border border-brand-secondary-500/30">
            <div className="text-brand-secondary-300">{icon}</div>
          </div>
          <div className="min-w-0 flex-1">
            <WidgetTitle title={label} info={info} />
            <div className="mt-0.5 flex items-center gap-2">
              {state === 'loading' ? (
                <div className="h-4 w-12 bg-brand-main-800/60 rounded animate-pulse" />
              ) : state === 'error' ? (
                <WidgetError compact onRetry={onRetry} />
              ) : (
                <>
                  <span className="text-sm font-semibold text-white light:text-brand-main-50">
                    {value}
                  </span>
                  <DeltaPill badge={badge} />
                </>
              )}
            </div>
          </div>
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
