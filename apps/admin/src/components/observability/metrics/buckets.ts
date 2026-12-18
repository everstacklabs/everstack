/**
 * Client-side bucket math. It mirrors bucketStarts in
 * internal/query/handlers/traces/metrics_engine.go exactly: buckets are
 * aligned to UTC (every step divides a UTC day, so flooring epoch ms is the
 * same as ClickHouse's toStartOfInterval in UTC), a bucket's timestamp is its
 * start, and the window is half-open [start, end), so the first bucket may
 * start before the window does.
 */
import { tracePrice } from '@/utils/trace-price'
import type { MetricCostCoverage } from '@everstack/proto/everstack/traces/v1/observability_pb'
import type { MetricPoint } from './format'

const dayFormatters = new Map<string, Intl.DateTimeFormat>()
const timeFormatters = new Map<string, Intl.DateTimeFormat>()

function cachedFormatter(
  map: Map<string, Intl.DateTimeFormat>,
  timeZone: string | undefined,
  options: Intl.DateTimeFormatOptions,
): Intl.DateTimeFormat {
  const key = timeZone ?? ''
  let f = map.get(key)
  if (!f) {
    f = new Intl.DateTimeFormat('en-US', { ...options, timeZone })
    map.set(key, f)
  }
  return f
}

/** "Nov 29" in the given zone (default: the viewer's). */
export function formatBucketDay(ms: number, timeZone?: string): string {
  return cachedFormatter(dayFormatters, timeZone, { month: 'short', day: 'numeric' }).format(ms)
}

/** "14:05" (24-hour) in the given zone (default: the viewer's). */
export function formatBucketTime(ms: number, timeZone?: string): string {
  return cachedFormatter(timeFormatters, timeZone, {
    hour: '2-digit',
    minute: '2-digit',
    hourCycle: 'h23',
  }).format(ms)
}

export const GRANULARITIES = [
  'minute',
  '5minute',
  '15minute',
  'hour',
  '6hour',
  'day',
] as const
export type Granularity = (typeof GRANULARITIES)[number]

const MINUTE = 60_000
const HOUR = 60 * MINUTE
const DAY = 24 * HOUR

const STEP_MS: Record<Granularity, number> = {
  minute: MINUTE,
  '5minute': 5 * MINUTE,
  '15minute': 15 * MINUTE,
  hour: HOUR,
  '6hour': 6 * HOUR,
  day: DAY,
}

export const GRANULARITY_LABELS: Record<Granularity, string> = {
  minute: '1 min',
  '5minute': '5 min',
  '15minute': '15 min',
  hour: 'Hourly',
  '6hour': '6 hours',
  day: 'Daily',
}

/** The server coarsens past this many buckets per series. */
export const MAX_BUCKETS = 750
/** Fewer points than this makes a line chart useless. */
const MIN_BUCKETS = 4

export function isGranularity(value: string | undefined): value is Granularity {
  return !!value && (GRANULARITIES as readonly string[]).includes(value)
}

/** Unknown names fall back to hourly, as the server does. */
export function granularityMs(g: string | undefined): number {
  return isGranularity(g) ? STEP_MS[g] : HOUR
}

export function floorToStep(ms: number, stepMs: number): number {
  return Math.floor(ms / stepMs) * stepMs
}

/** Every bucket start overlapping [start, end). */
export function bucketStarts(start: number, end: number, stepMs: number): number[] {
  const out: number[] = []
  if (!(stepMs > 0) || !(end > start)) return out
  for (let t = floorToStep(start, stepMs); t < end; t += stepMs) out.push(t)
  return out
}

/** What the server would do with a requested granularity for this window. */
export function coarsenGranularity(g: Granularity, windowMs: number): Granularity {
  let idx = GRANULARITIES.indexOf(g)
  while (idx < GRANULARITIES.length - 1 && Math.floor(windowMs / STEP_MS[GRANULARITIES[idx]!]) > MAX_BUCKETS) {
    idx++
  }
  return GRANULARITIES[idx]!
}

/**
 * The granularity a window opens with: 15m and 1h by minute, 6h by 5
 * minutes, 12h by 15 minutes, up to 7d hourly, longer daily.
 */
export function defaultGranularity(windowMs: number): Granularity {
  if (windowMs <= HOUR) return 'minute'
  if (windowMs <= 6 * HOUR) return '5minute'
  if (windowMs <= 12 * HOUR) return '15minute'
  if (windowMs <= 7 * DAY) return 'hour'
  return 'day'
}

/** Granularities that give a readable number of buckets for the window. */
export function allowedGranularities(windowMs: number): Granularity[] {
  const fallback = defaultGranularity(windowMs)
  return GRANULARITIES.filter((g) => {
    if (g === fallback) return true
    const n = Math.floor(windowMs / STEP_MS[g])
    return n >= MIN_BUCKETS && n <= MAX_BUCKETS
  })
}

/** The requested granularity if it suits the window, else the default. */
export function resolveGranularity(requested: string | undefined, windowMs: number): Granularity {
  if (isGranularity(requested) && allowedGranularities(windowMs).includes(requested)) {
    return requested
  }
  return defaultGranularity(windowMs)
}

type ProtoTimestamp = { seconds?: bigint | number | string; nanos?: number }

export function timestampToMillis(ts: ProtoTimestamp | undefined): number | null {
  if (!ts || ts.seconds === undefined) return null
  const ms = Number(ts.seconds) * 1000 + Math.floor((ts.nanos ?? 0) / 1_000_000)
  return Number.isFinite(ms) ? ms : null
}

export type CostCoverage = Pick<MetricCostCoverage, 'pricedSpanCount' | 'unpricedSpanCount'>
export type ProtoBucket = { timestamp?: ProtoTimestamp; value?: number | null; costCoverage?: CostCoverage }

/**
 * Lays a server series onto the full bucket list. Zero-filled series already
 * carry every bucket; for the rest a missing bucket means "no samples" and
 * becomes null so the chart draws a gap instead of a zero or a bridge.
 */
export function fillSeries(
  buckets: readonly ProtoBucket[] | undefined,
  starts: readonly number[],
  zeroFilled: boolean,
): MetricPoint[] {
  const byStart = new Map<number, MetricPoint>()
  for (const b of buckets ?? []) {
    const ts = timestampToMillis(b.timestamp)
    const v = Number(b.value)
    if (ts === null || b.value == null || !Number.isFinite(v)) continue
    if (b.costCoverage) {
      const price = tracePrice({ totalCost: v, ...b.costCoverage })
      byStart.set(ts, { timestamp: ts, value: price.amount ?? null, priceStatus: price.status })
    } else {
      byStart.set(ts, { timestamp: ts, value: v })
    }
  }
  return starts.map((timestamp) => byStart.get(timestamp) ?? { timestamp, value: zeroFilled ? 0 : null })
}

/**
 * Indices of values with no neighbour on either side. A line through a single
 * point draws nothing, so these need a visible symbol.
 */
export function isolatedIndices(values: readonly (number | null)[]): Set<number> {
  const out = new Set<number>()
  values.forEach((v, i) => {
    if (v === null) return
    const prev = i > 0 ? values[i - 1] : null
    const next = i < values.length - 1 ? values[i + 1] : null
    if ((prev === null || prev === undefined) && (next === null || next === undefined)) out.add(i)
  })
  return out
}

/**
 * Day buckets are UTC days, so they are labelled by their UTC date: in local
 * time a UTC midnight west of Greenwich reads as the previous day. Sub-day
 * buckets are true instants and read in the viewer's zone.
 */
export function bucketLabelZone(stepMs: number, localZone?: string): string | undefined {
  return stepMs >= DAY ? 'UTC' : localZone
}

/** Axis tick label for a bucket start. */
export function formatBucketTick(ms: number, stepMs: number, windowMs: number, localZone?: string): string {
  const zone = bucketLabelZone(stepMs, localZone)
  if (stepMs >= DAY || windowMs >= MULTI_DAY) return formatBucketDay(ms, zone)
  if (windowMs <= DAY) return formatBucketTime(ms, zone)
  return `${formatBucketDay(ms, zone)} ${formatBucketTime(ms, zone)}`
}

/** Tooltip header for a bucket start. */
export function formatBucketHeader(ms: number, stepMs: number, localZone?: string): string {
  if (stepMs >= DAY) return `${formatBucketDay(ms, 'UTC')} (UTC)`
  return `${formatBucketDay(ms, localZone)}, ${formatBucketTime(ms, localZone)}`
}

export type AxisTick = { value: number; label: string }

/**
 * Tick positions on bucket starts (where line points sit), at most
 * `maxLabels`, counted back from the newest bucket so the latest data is
 * always labelled. Day ticks fall on UTC midnights.
 */
export function bucketAxisTicks(
  starts: readonly number[],
  stepMs: number,
  windowMs: number,
  maxLabels = 6,
  localZone?: string,
): AxisTick[] {
  const n = starts.length
  if (n === 0) return []
  // Over several days, sub-day buckets are labelled by day, so put each tick
  // on the first bucket of a day: a "Nov 26" label sitting at 20:30 on the
  // 25th would point at the wrong part of the chart.
  const candidates =
    stepMs < DAY && windowMs >= MULTI_DAY ? firstBucketOfEachDay(starts, localZone) : [...starts]
  const every = Math.max(1, Math.ceil(candidates.length / maxLabels))
  const out: AxisTick[] = []
  for (let i = candidates.length - 1; i >= 0; i -= every) {
    const value = candidates[i]!
    out.unshift({ value, label: formatBucketTick(value, stepMs, windowMs, localZone) })
  }
  return out
}

/** Windows at least this long label sub-day buckets by day. */
const MULTI_DAY = 2 * DAY

function firstBucketOfEachDay(starts: readonly number[], localZone?: string): number[] {
  const out: number[] = []
  let previous = ''
  for (const t of starts) {
    const day = formatBucketDay(t, localZone)
    if (day !== previous) out.push(t)
    previous = day
  }
  // The first bucket usually starts mid-day; it is not a day boundary.
  if (out.length > 1 && out[0] === starts[0]) out.shift()
  // A centred label this close to the left edge is cut off by the plot area
  // on small charts, so start the day ticks a little way in.
  const first = starts[0]
  const span = (starts[starts.length - 1] ?? 0) - (first ?? 0)
  if (first !== undefined && span > 0) {
    const inset = out.filter((t) => t - first >= span * EDGE_INSET)
    if (inset.length >= 2) return inset
  }
  return out
}

/** Share of the axis at its left edge kept free of day ticks. */
const EDGE_INSET = 0.08

/**
 * Index of the first bucket that is still filling at `nowMs` (its end is in
 * the future), or -1 when every bucket is complete. Only the newest buckets of
 * a window that ends now can be partial; their counts are low because time is
 * missing, not traffic, so charts draw them apart from the rest.
 */
export function partialBucketIndex(
  starts: readonly number[],
  stepMs: number,
  nowMs: number,
): number {
  if (!(stepMs > 0)) return -1
  for (let i = starts.length - 1; i >= 0; i--) {
    if (starts[i]! + stepMs <= nowMs) return i === starts.length - 1 ? -1 : i + 1
  }
  return starts.length > 0 ? 0 : -1
}
