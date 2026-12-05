import { useMemo } from 'react'
import { ui } from '@everstack/ui'
import { useOutcomeSeries } from '@/hooks/observability/use-outcomes'
import { bucketAxisTicks } from '../metrics/buckets'
import { KpiChartCard } from '../metrics/kpi-chart-card'
import { isEmptyModel, seriesModel } from '../metrics/series-model'
import { lineColor, useTimeChartOption, widgetState, type DrawnLine } from '../metrics/time-chart'
import { changeBadge, type OutcomesContext, type ValueState } from './outcome-ui'
import { formatScore, type ScoreChange, type ScoreDef } from './scores'

const { useChartMode, bucketAxis } = ui

/**
 * One score's value and change over its chart. The value comes from the
 * dashboard summary, the chart from its own time-series query, so each has
 * its own loading and error state, as on the Metrics page.
 */
export function ScoreChartCard({
  ctx,
  scoreName,
  aggregation,
  def,
  value,
  valueState,
  change,
  info,
  height,
  large,
  maxTicks,
  onRetryValue,
}: {
  ctx: OutcomesContext
  scoreName: string
  aggregation: 'rate_true' | 'avg'
  def: ScoreDef
  value: number | null
  valueState: ValueState
  change: ScoreChange | null
  info: string
  height?: number
  large?: boolean
  /** Fewer time labels for narrow cards; the Metrics default is 6. */
  maxTicks?: number
  onRetryValue?: () => void
}) {
  const mode = useChartMode()
  const series = useOutcomeSeries(ctx.window, ctx.agentId, {
    scoreName,
    aggregation,
    granularity: ctx.granularity,
    compare: ctx.compare,
  })

  const model = useMemo(
    () =>
      series.data
        ? seriesModel(series.data.response, series.data.window, { withPrevious: ctx.compare })
        : null,
    [series.data, ctx.compare],
  )
  const lines = useMemo<DrawnLine[] | null>(
    () =>
      model
        ? model.lines.map((line) => ({
            ...line,
            name: line.previous ? 'Previous period' : def.label,
            color: lineColor(line, 0, mode),
          }))
        : null,
    [model, def.label, mode],
  )
  const baseOption = useTimeChartOption(
    lines,
    model?.axis ?? null,
    def.unit === 'ratio' ? 'percent' : 'count',
    false,
    ctx.nowMs,
    true,
  )
  // A rate cannot pass 100%, so a high one tops out there instead of at a
  // rounded-up 120%. Low rates (looping, stalls) keep their own scale.
  const option = useMemo(() => {
    if (!baseOption || !lines || !model) return baseOption
    const out: Record<string, unknown> = { ...baseOption }
    if (def.unit === 'ratio') {
      const top = Math.max(0, ...lines.flatMap((l) => l.points.map((p) => p.value ?? 0)))
      if (top > 0.5) {
        out.yAxis = { ...(baseOption.yAxis as object), max: 1, interval: 0.25, splitNumber: undefined }
      }
    }
    if (maxTicks) {
      const { starts, stepMs, windowMs, min, max } = model.axis
      const ticks = bucketAxisTicks(starts, stepMs, windowMs, maxTicks).map((t) => ({ ...t, index: 0 }))
      out.xAxis = bucketAxis(starts, stepMs, ticks, { min, max })
    }
    return out
  }, [baseOption, def.unit, lines, model, maxTicks])
  const state = widgetState({
    isPending: series.isPending,
    isError: series.isError,
    hasData: !!series.data,
    isEmpty: model ? isEmptyModel(model.lines, false) : true,
  })
  const axis = model?.axis

  return (
    <KpiChartCard
      title={def.label}
      info={info}
      value={formatScore(def, value)}
      valueState={valueState}
      badge={changeBadge(change)}
      chartState={state}
      option={option}
      height={height}
      large={large}
      onRetryValue={onRetryValue}
      onRetryChart={() => void series.refetch()}
      stepMs={axis?.stepMs}
      bucketRange={
        axis && axis.starts.length > 0
          ? { first: axis.starts[0]!, last: axis.starts[axis.starts.length - 1]! }
          : undefined
      }
      onBucketClick={(startMs) => {
        if (!axis) return
        // The first bucket can start before the window does.
        ctx.openTraces({
          start: new Date(Math.max(startMs, axis.max - axis.windowMs)).toISOString(),
          end: new Date(Math.min(startMs + axis.stepMs, axis.max)).toISOString(),
        })
      }}
    />
  )
}
