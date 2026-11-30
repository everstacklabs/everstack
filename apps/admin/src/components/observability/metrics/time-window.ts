/**
 * Time ranges for the metrics page. Relative ranges end at "now" floored to
 * the minute, and "now" advances, so refetches and Refresh query the current
 * window rather than the one the page was opened with. Raw data is kept 30
 * days, so no preset reaches past that.
 */

const MINUTE = 60_000
const HOUR = 60 * MINUTE
const DAY = 24 * HOUR

export const RANGE_PRESETS = [
  { key: '15m', label: '15m', ms: 15 * MINUTE },
  { key: '1h', label: '1h', ms: HOUR },
  { key: '6h', label: '6h', ms: 6 * HOUR },
  { key: '12h', label: '12h', ms: 12 * HOUR },
  { key: '24h', label: '24h', ms: DAY },
  { key: '3d', label: '3d', ms: 3 * DAY },
  { key: '7d', label: '7d', ms: 7 * DAY },
  { key: '14d', label: '14d', ms: 14 * DAY },
  { key: '30d', label: '30d', ms: 30 * DAY },
] as const

export type RangePreset = (typeof RANGE_PRESETS)[number]['key']
export type RangeKey = RangePreset | 'custom'

export const RANGE_KEYS = [
  '15m',
  '1h',
  '6h',
  '12h',
  '24h',
  '3d',
  '7d',
  '14d',
  '30d',
  'custom',
] as const satisfies readonly RangeKey[]

export const DEFAULT_RANGE: RangePreset = '24h'

export function floorToMinute(ms: number): number {
  return Math.floor(ms / MINUTE) * MINUTE
}

/**
 * How often a relative window of this length moves forward on its own. Every
 * move re-runs every query on the page, so a 30 day window does not need to
 * advance each minute to add one minute of data. Refresh always jumps to the
 * current minute.
 */
export function liveStepMs(rangeMs: number): number {
  if (rangeMs <= 6 * HOUR) return MINUTE
  if (rangeMs <= 3 * DAY) return 5 * MINUTE
  return 15 * MINUTE
}

/** Length of a preset range; the default range for "custom" or unknown keys. */
export function presetMs(range: RangeKey): number {
  const preset = RANGE_PRESETS.find((p) => p.key === range) ?? RANGE_PRESETS.find((p) => p.key === DEFAULT_RANGE)!
  return preset.ms
}

export type TimeWindow = {
  /** ISO start, inclusive. */
  start: string
  /** ISO end, exclusive. */
  end: string
  /** True for presets, whose end follows the clock. */
  relative: boolean
}

/** Resolves the URL range against the clock. Custom from/to stay fixed. */
export function resolveWindow(
  range: RangeKey,
  from: string | undefined,
  to: string | undefined,
  nowMs: number,
): TimeWindow {
  if (range === 'custom' && from && to) {
    const s = Date.parse(from)
    const e = Date.parse(to)
    if (Number.isFinite(s) && Number.isFinite(e) && e > s) {
      return { start: new Date(s).toISOString(), end: new Date(e).toISOString(), relative: false }
    }
  }
  const preset = RANGE_PRESETS.find((p) => p.key === range) ?? RANGE_PRESETS.find((p) => p.key === DEFAULT_RANGE)!
  const end = floorToMinute(nowMs)
  return {
    start: new Date(end - preset.ms).toISOString(),
    end: new Date(end).toISOString(),
    relative: true,
  }
}

export function windowMs(w: { start: string; end: string }): number {
  return Math.max(0, Date.parse(w.end) - Date.parse(w.start))
}
