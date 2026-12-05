/**
 * Turns GetMetricsTimeSeries responses into chart-ready lines laid on the full
 * bucket list of the window the response was computed for.
 */
import { bucketStarts, fillSeries, granularityMs } from './buckets'
import type { MetricPoint } from './format'

type ProtoSeries = {
  metricName: string
  buckets: Array<{ timestamp?: { seconds?: bigint | number; nanos?: number }; value: number }>
}

export type SeriesResponseLike = {
  series: ProtoSeries[]
  previousSeries: ProtoSeries[]
  granularity: string
  zeroFilled: boolean
}

export type ChartLine = {
  /** Series name: the metric id, or the group value when grouped. */
  key: string
  points: MetricPoint[]
  /** Previous-period line: points shifted onto the current window. */
  previous?: boolean
  /** For previous lines, the true bucket start of each point. */
  originalTimestamps?: number[]
}

export type ChartAxis = {
  starts: number[]
  stepMs: number
  /** Pinned x range: the first bucket start to the window end. */
  min: number
  max: number
  windowMs: number
}

export type SeriesModel = {
  axis: ChartAxis
  lines: ChartLine[]
  zeroFilled: boolean
}

/**
 * Builds the bucket axis from the window and the granularity the server
 * actually used (it coarsens), never from what was asked for.
 */
export function chartAxis(window: { start: string; end: string }, granularity: string): ChartAxis {
  const start = Date.parse(window.start)
  const end = Date.parse(window.end)
  const stepMs = granularityMs(granularity)
  const starts = bucketStarts(start, end, stepMs)
  return {
    starts,
    stepMs,
    min: starts[0] ?? start,
    max: end,
    windowMs: Math.max(0, end - start),
  }
}

export function seriesModel(
  response: SeriesResponseLike,
  window: { start: string; end: string },
  { withPrevious = false }: { withPrevious?: boolean } = {},
): SeriesModel {
  const axis = chartAxis(window, response.granularity)
  const lines: ChartLine[] = response.series.map((s) => ({
    key: s.metricName,
    points: fillSeries(s.buckets, axis.starts, response.zeroFilled),
  }))

  if (withPrevious && response.previousSeries.length > 0) {
    const start = Date.parse(window.start)
    const len = axis.windowMs
    const prevStarts = bucketStarts(start - len, start, axis.stepMs)
    for (const s of response.previousSeries) {
      const filled = fillSeries(s.buckets, prevStarts, response.zeroFilled)
      lines.push({
        key: s.metricName,
        previous: true,
        points: filled.map((p) => ({ timestamp: p.timestamp + len, value: p.value })),
        originalTimestamps: filled.map((p) => p.timestamp),
      })
    }
  }
  return { axis, lines, zeroFilled: response.zeroFilled }
}

/** True when there is nothing to draw: no values, or only zeros of a count. */
export function isEmptyModel(lines: readonly ChartLine[], zeroFilled: boolean): boolean {
  return lines.every((l) =>
    l.points.every((p) => p.value === null || (zeroFilled && p.value === 0)),
  )
}
