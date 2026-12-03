import { useMemo } from 'react'
import { ui } from '@everstack/ui'
import {
  TimeChart,
  lineColor,
  useTimeChartOption,
  type DrawnLine,
  type WidgetState,
} from '@/components/observability/metrics/time-chart'
import type { TrendPoint } from '@everstack/proto/everstack/issues/v1/issues_pb'
import { trendSeries } from './model'

const { useChartMode } = ui

/**
 * Events over the window, on the Metrics chart: the bucket axis, ticks and
 * tooltip follow the interval the server used (minute, hour or day), and the
 * zero-filled trend is drawn as returned. No clock is passed, so the newest
 * bucket is always drawn: on day buckets the current day is where a fresh
 * spike shows up, and hiding it as "in progress" would hide the incident.
 */
export function IssueTrendChart({
  trend,
  interval,
  window,
  state,
  height = 160,
  onRetry,
}: {
  trend: readonly TrendPoint[]
  interval: string
  window: { start: string; end: string }
  state: WidgetState
  height?: number
  onRetry?: () => void
}) {
  const mode = useChartMode()
  const series = useMemo(() => trendSeries(trend, interval, window), [trend, interval, window])
  const lines: DrawnLine[] | null = useMemo(() => {
    if (!series) return null
    const line = { key: 'events', points: series.points }
    return [{ ...line, name: 'Events', color: lineColor(line, 0, mode) }]
  }, [series, mode])
  const option = useTimeChartOption(lines, series?.axis ?? null, 'count', false, undefined)
  const empty = !series || series.points.every((p) => p.value === 0)
  const resolved: WidgetState = state === 'ready' && empty ? 'empty' : state
  return <TimeChart state={resolved} option={option} height={height} onRetry={onRetry} />
}
