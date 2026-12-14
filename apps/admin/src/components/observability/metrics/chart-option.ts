/**
 * Builds the ECharts option for metric lines on a pinned bucket axis. Kept
 * free of React so stacking, the in-progress bucket and the tooltip can be
 * tested on the option itself.
 */
import { ui } from '@everstack/ui'
import type { Unit } from './catalog'
import { OTHER_SERIES } from './catalog'
import {
  bucketAxisTicks,
  formatBucketHeader,
  isolatedIndices,
  partialBucketIndex,
} from './buckets'
import { formatAxisByUnit, formatByUnit } from './format'
import type { ChartAxis, ChartLine } from './series-model'
import { stackValues, tooltipTotal } from './stack'

const {
  brandTooltip,
  bucketAxis,
  valueAxis,
  baseGrid,
  brandPalette,
  semantic,
  withAlpha,
  TOOLTIP_HIDDEN_PREFIX,
} = ui

export type ChartMode = 'dark' | 'light'

export type DrawnLine = ChartLine & { name: string; color: string }

/** Colour per line: palette by server order (volume), "other" and previous neutral. */
export function lineColor(line: ChartLine, index: number, mode: ChartMode): string {
  if (line.previous || line.key === OTHER_SERIES) return semantic(mode).neutral
  const palette = brandPalette(mode)
  return palette[index % palette.length]!
}

/**
 * Room under the plot for one line of tick labels. The bucket axis places its
 * labels with customValues, which containLabel does not measure, so without
 * this they are drawn below the canvas and clipped.
 */
const AXIS_LABEL_SPACE = 20

/**
 * The newest bucket is always labelled and sits at the right edge of the
 * plot. Its centred label needs about half its width beyond the plot, which
 * narrow y-axis labels ("60") do not leave, so reserve it here.
 */
const RIGHT_SPACE = 24

const BAND_ALPHA = 0.22
const PARTIAL_BAND_ALPHA = 0.1

export const IN_PROGRESS = 'in progress'

type Datum = { value: [number, number | null]; tooltipValue: number | null; partialPrice?: boolean; originalTs?: number }

type CustomApi = { coord: (point: [number, number]) => number[] }

/** A filled band between two edges, drawn as polygons over index runs. */
function bandSeries(
  id: string,
  xs: readonly number[],
  base: readonly number[],
  top: readonly (number | null)[],
  color: string,
  partialFrom: number,
  hideTail: boolean,
): Record<string, unknown> {
  const polygon = (from: number, to: number, alpha: number, api: CustomApi) => {
    const idx: number[] = []
    for (let j = from; j <= to; j++) idx.push(j)
    if (idx.length < 2) return null
    const upper = idx.map((j) => api.coord([xs[j]!, top[j]!]))
    const lower = idx.reverse().map((j) => api.coord([xs[j]!, base[j]!]))
    return {
      type: 'polygon',
      shape: { points: [...upper, ...lower] },
      style: { fill: withAlpha(color, alpha) },
    }
  }
  // A filled area must have the same gaps as its line. Never connect
  // separated prices with a polygon across an unpriced bucket.
  const bands = (from: number, to: number, alpha: number, api: CustomApi) => {
    const result = []
    let start = from
    for (let j = from; j <= to + 1; j++) {
      if (j <= to && top[j] != null) continue
      const shape = polygon(start, j - 1, alpha, api)
      if (shape) result.push(shape)
      start = j + 1
    }
    return result
  }
  const last = xs.length - 1
  const solidTo = partialFrom < 0 ? last : partialFrom - 1
  return {
    id,
    type: 'custom',
    silent: true,
    clip: true,
    z: 1,
    // One datum so renderItem runs once; the band is drawn from the closure.
    data: [[xs[0] ?? 0, 0]],
    encode: { x: 0, y: 1 },
    tooltip: { show: false },
    renderItem: (_params: unknown, api: CustomApi) => ({
      type: 'group',
      children: [
        ...bands(0, solidTo, BAND_ALPHA, api),
        ...(partialFrom < 0 || hideTail
          ? []
          : bands(Math.max(0, partialFrom - 1), last, PARTIAL_BAND_ALPHA, api)),
      ],
    }),
  }
}

/**
 * Builds the option. Additive metrics are stacked here (see stack.ts). A
 * bucket that is still filling at `nowMs` is drawn as a dashed segment, with
 * a fainter band when stacked, and its tooltip says so; previous-period
 * overlays are complete and never get this treatment.
 */
export function buildTimeChartOption({
  lines,
  axis,
  unit,
  stacked = false,
  nowMs,
  compact = false,
}: {
  lines: DrawnLine[]
  axis: ChartAxis
  unit: Unit
  stacked?: boolean
  /** A short chart (KPI cards): fewer y-axis labels so they do not crowd. */
  compact?: boolean
  /** The page clock; buckets ending after it are in progress. */
  nowMs?: number
}): Record<string, unknown> {
  const ticks = bucketAxisTicks(axis.starts, axis.stepMs, axis.windowMs).map((t) => ({
    ...t,
    index: 0,
  }))
  const partialFrom =
    nowMs === undefined ? -1 : partialBucketIndex(axis.starts, axis.stepMs, nowMs)
  const partialStart = partialFrom < 0 ? Infinity : axis.starts[partialFrom]!
  const hideTail = hidePartialTail(unit, partialFrom, partialStart, axis.stepMs, nowMs)

  const current = lines.filter((l) => !l.previous)
  const previous = lines.filter((l) => l.previous)
  const stack = stacked
    ? stackValues(current.map((l) => l.points.map((p) => p.value)))
    : null

  const series: Record<string, unknown>[] = []

  current.forEach((line, i) => {
    const xs = line.points.map((p) => p.timestamp)
    const own = line.points.map((p) => p.value)
    const drawn = stack ? stack.top[i]!.map((v, j) => (own[j] == null ? null : v)) : own
    // The partial tail is drawn by its own dashed series; the main line stops
    // at the last complete bucket but still answers the tooltip there.
    const main: Datum[] = xs.map((x, j) => ({
      value: [x, partialFrom >= 0 && j >= partialFrom ? null : drawn[j]!],
      tooltipValue: own[j] ?? null,
      partialPrice: line.points[j]?.priceStatus === 'partial',
    }))
    const isolated = isolatedIndices(main.map((d) => d.value[1]))
    series.push({
      id: `line:${line.name}`,
      name: line.name,
      type: 'line',
      // Gaps are real: a bucket with no samples is not zero and not "the
      // same as its neighbours", so never bridge it.
      connectNulls: false,
      symbol: 'circle',
      showSymbol: isolated.size > 0,
      showAllSymbol: true,
      symbolSize: (_v: unknown, p: { dataIndex: number }) => (isolated.has(p.dataIndex) ? 5 : 0),
      data: main,
      lineStyle: { width: 1.75, color: line.color },
      itemStyle: { color: line.color },
      z: 3,
    })
    if (partialFrom >= 0 && !hideTail) {
      const from = Math.max(0, partialFrom - 1)
      series.push({
        id: `${TOOLTIP_HIDDEN_PREFIX}partial:${line.name}`,
        name: line.name,
        type: 'line',
        connectNulls: false,
        symbol: 'none',
        silent: true,
        tooltip: { show: false },
        data: xs.slice(from).map((x, k) => [x, drawn[from + k] ?? null]),
        lineStyle: { width: 1.5, color: line.color, type: 'dashed', opacity: 0.7 },
        z: 3,
      })
    }
    if (stack) {
      series.push(
        bandSeries(
          `${TOOLTIP_HIDDEN_PREFIX}band:${line.name}`,
          xs,
          stack.base[i]!,
          drawn,
          line.color,
          partialFrom,
          hideTail,
        ),
      )
    }
  })

  for (const line of previous) {
    series.push({
      id: `previous:${line.name}`,
      name: line.name,
      type: 'line',
      connectNulls: false,
      symbol: 'none',
      data: line.points.map((p, i) => ({
        value: [p.timestamp, p.value],
        tooltipValue: p.value,
        partialPrice: p.priceStatus === 'partial',
        ...(line.originalTimestamps ? { originalTs: line.originalTimestamps[i] } : {}),
      })),
      lineStyle: { width: 1.5, color: line.color, type: 'dashed' },
      itemStyle: { color: line.color },
      z: 2,
    })
  }

  return {
    grid: baseGrid({ left: 0, right: RIGHT_SPACE, top: 8, bottom: AXIS_LABEL_SPACE }),
    tooltip: brandTooltip({
      headerFormatter: (v) => {
        const header = formatBucketHeader(Number(v), axis.stepMs)
        return Number(v) >= partialStart ? `${header} · ${IN_PROGRESS}` : header
      },
      nullText: 'No data',
      valueFormatter: (val, _name, param) => {
        const datum = param.data as Datum | undefined
        const original = datum?.originalTs
        const text = formatByUnit(unit, val) + (datum?.partialPrice ? ' (partial)' : '')
        return original === undefined
          ? text
          : `${text} (${formatBucketHeader(original, axis.stepMs)})`
      },
      footer:
        stack && current.length > 1
          ? (rows) => {
              const total = tooltipTotal(rows)
              return total === null ? null : { label: unit === 'usd' ? 'Known subtotal' : 'Total', value: formatByUnit(unit, total) }
            }
          : undefined,
    }),
    xAxis: bucketAxis(axis.starts, axis.stepMs, ticks, { min: axis.min, max: axis.max }),
    yAxis: valueAxis((v) => formatAxisByUnit(unit, v), { min: 0, ...(compact ? { splitNumber: 3 } : {}) }),
    series,
  }
}

/** Units whose bucket value is a sum over time, so a partial bucket reads low. */
const SUMMED_UNITS: ReadonlySet<Unit> = new Set(['count', 'usd', 'tokens'])

/** A summed bucket this far through is drawn; earlier it is left off. */
export const MIN_PARTIAL_FRACTION = 0.5

/**
 * Whether to leave the in-progress bucket off the chart. A count, cost or
 * token bucket a few minutes old is a fraction of a normal one, and drawn it
 * reads as traffic collapsing. Rates, averages and percentiles over a partial
 * bucket are not biased low, so their tail is always drawn.
 */
export function hidePartialTail(
  unit: Unit,
  partialFrom: number,
  partialStart: number,
  stepMs: number,
  nowMs: number | undefined,
): boolean {
  if (partialFrom < 0 || nowMs === undefined || !(stepMs > 0)) return false
  if (!SUMMED_UNITS.has(unit)) return false
  return (nowMs - partialStart) / stepMs < MIN_PARTIAL_FRACTION
}
