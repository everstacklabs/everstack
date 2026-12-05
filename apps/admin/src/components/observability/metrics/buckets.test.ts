import { describe, expect, it } from 'vitest'
import {
  bucketAxisTicks,
  GRANULARITIES,
  MAX_BUCKETS,
  allowedGranularities,
  bucketStarts,
  coarsenGranularity,
  defaultGranularity,
  fillSeries,
  partialBucketIndex,
  formatBucketHeader,
  formatBucketTick,
  granularityMs,
  isolatedIndices,
  resolveGranularity,
} from './buckets'
import { RANGE_PRESETS } from './time-window'

const MIN = 60_000
const HOUR = 60 * MIN
const DAY = 24 * HOUR
const ts = (iso: string) => Date.parse(iso)
const bucket = (iso: string, value: number) => ({
  timestamp: { seconds: BigInt(ts(iso) / 1000), nanos: 0 },
  value,
})

describe('bucketStarts', () => {
  // A start that is not on any boundary, in a zone-free instant.
  const start = ts('2026-11-28T13:47:00Z')
  const end = start + 3 * DAY

  it.each(GRANULARITIES)('%s: UTC-aligned, contiguous, covering [start, end)', (g) => {
    const step = granularityMs(g)
    const starts = bucketStarts(start, end, step)
    expect(starts.length).toBeGreaterThan(0)
    for (const s of starts) expect(s % step).toBe(0)
    starts.slice(1).forEach((s, i) => expect(s - starts[i]!).toBe(step))
    // The first bucket may begin before the window but must contain its start.
    expect(starts[0]!).toBeLessThanOrEqual(start)
    expect(starts[0]! + step).toBeGreaterThan(start)
    expect(starts[starts.length - 1]!).toBeLessThan(end)
    expect(starts[starts.length - 1]! + step).toBeGreaterThanOrEqual(end)
  })

  it('day buckets start at UTC midnight', () => {
    for (const s of bucketStarts(start, end, DAY)) {
      expect(new Date(s).toISOString()).toMatch(/T00:00:00\.000Z$/)
    }
  })

  it('6-hour buckets start on UTC 00/06/12/18', () => {
    for (const s of bucketStarts(start, end, 6 * HOUR)) {
      expect([0, 6, 12, 18]).toContain(new Date(s).getUTCHours())
    }
  })

  it('is half-open: a window ending on a boundary has no bucket at end', () => {
    const s = ts('2026-11-28T00:00:00Z')
    const starts = bucketStarts(s, s + 3 * HOUR, HOUR)
    expect(starts).toEqual([s, s + HOUR, s + 2 * HOUR])
  })

  it('returns nothing for an empty or inverted window', () => {
    expect(bucketStarts(10, 10, HOUR)).toEqual([])
    expect(bucketStarts(20, 10, HOUR)).toEqual([])
  })
})

describe('fillSeries', () => {
  const starts = [ts('2026-11-28T00:00:00Z'), ts('2026-11-28T01:00:00Z'), ts('2026-11-28T02:00:00Z')]

  it('inserts nulls for missing buckets of a non-zero-filled metric', () => {
    const pts = fillSeries([bucket('2026-11-28T00:00:00Z', 120), bucket('2026-11-28T02:00:00Z', 80)], starts, false)
    expect(pts.map((p) => p.value)).toEqual([120, null, 80])
    expect(pts.map((p) => p.timestamp)).toEqual(starts)
  })

  it('fills zeros for a zero-filled metric', () => {
    const pts = fillSeries([bucket('2026-11-28T01:00:00Z', 3)], starts, true)
    expect(pts.map((p) => p.value)).toEqual([0, 3, 0])
  })

  it('ignores buckets outside the bucket list', () => {
    const pts = fillSeries([bucket('2026-11-27T23:00:00Z', 9)], starts, false)
    expect(pts.map((p) => p.value)).toEqual([null, null, null])
  })
})

describe('isolatedIndices', () => {
  it('flags values with no neighbours', () => {
    expect([...isolatedIndices([null, 5, null, 1, 2, null, 7])]).toEqual([1, 6])
  })
  it('flags single and edge points', () => {
    expect([...isolatedIndices([4])]).toEqual([0])
    expect([...isolatedIndices([4, null])]).toEqual([0])
    expect([...isolatedIndices([1, 2])]).toEqual([])
  })
})

describe('granularity per range', () => {
  const expected: Record<string, string> = {
    '15m': 'minute',
    '1h': 'minute',
    '6h': '5minute',
    '12h': '15minute',
    '24h': 'hour',
    '3d': 'hour',
    '7d': 'hour',
    '14d': 'day',
    '30d': 'day',
  }
  it.each(RANGE_PRESETS.map((p) => [p.key, p.ms] as const))('%s default', (key, ms) => {
    expect(defaultGranularity(ms)).toBe(expected[key])
  })

  it.each(RANGE_PRESETS.map((p) => [p.key, p.ms] as const))(
    '%s offers only granularities the server will not coarsen',
    (_key, ms) => {
      const allowed = allowedGranularities(ms)
      expect(allowed).toContain(defaultGranularity(ms))
      for (const g of allowed) {
        expect(coarsenGranularity(g, ms)).toBe(g)
        expect(Math.floor(ms / granularityMs(g))).toBeLessThanOrEqual(MAX_BUCKETS)
      }
    },
  )

  it('does not offer minute buckets for 30 days or daily buckets for 1 hour', () => {
    expect(allowedGranularities(30 * DAY)).not.toContain('minute')
    expect(allowedGranularities(HOUR)).not.toContain('day')
  })

  it('falls back to the default when the URL granularity does not suit the range', () => {
    expect(resolveGranularity('day', HOUR)).toBe('minute')
    expect(resolveGranularity('6hour', 7 * DAY)).toBe('6hour')
    expect(resolveGranularity('bogus', DAY)).toBe('hour')
    expect(resolveGranularity(undefined, 6 * HOUR)).toBe('5minute')
  })

  it('coarsens like the server past 750 buckets', () => {
    expect(coarsenGranularity('minute', 30 * DAY)).toBe('hour')
    expect(coarsenGranularity('minute', 12 * HOUR)).toBe('minute')
    expect(coarsenGranularity('minute', 13 * HOUR)).toBe('5minute')
  })
})

describe('bucket labels', () => {
  const LA = 'America/Los_Angeles'
  const KOLKATA = 'Asia/Kolkata'
  const utcMidnight = ts('2026-11-29T00:00:00Z')

  it('labels day buckets by their UTC date in any viewer zone', () => {
    expect(formatBucketTick(utcMidnight, DAY, 14 * DAY, LA)).toBe('Nov 29')
    expect(formatBucketTick(utcMidnight, DAY, 14 * DAY, KOLKATA)).toBe('Nov 29')
    expect(formatBucketHeader(utcMidnight, DAY, LA)).toBe('Nov 29 (UTC)')
  })

  it('labels sub-day buckets in the viewer zone', () => {
    const t = ts('2026-11-29T06:00:00Z')
    expect(formatBucketHeader(t, 6 * HOUR, LA)).toBe('Nov 28, 22:00')
    expect(formatBucketHeader(t, 6 * HOUR, KOLKATA)).toBe('Nov 29, 11:30')
    expect(formatBucketTick(t, HOUR, DAY, LA)).toBe('22:00')
    expect(formatBucketTick(t, HOUR, 36 * HOUR, LA)).toBe('Nov 28 22:00')
    expect(formatBucketTick(t, HOUR, 3 * DAY, LA)).toBe('Nov 28')
  })
})

describe('partialBucketIndex', () => {
  const H = 3_600_000
  const starts = [0, H, 2 * H]
  it('marks a bucket partial when start + step is after now', () => {
    expect(partialBucketIndex(starts, H, 2 * H + 1)).toBe(2)
    expect(partialBucketIndex(starts, H, 3 * H)).toBe(-1)
    expect(partialBucketIndex(starts, H, 3 * H + 5)).toBe(-1)
  })
  it('can mark more than one bucket when now is earlier', () => {
    expect(partialBucketIndex(starts, H, H + 1)).toBe(1)
    expect(partialBucketIndex(starts, H, 10)).toBe(0)
  })
  it('handles empty axes and a zero step', () => {
    expect(partialBucketIndex([], H, 0)).toBe(-1)
    expect(partialBucketIndex(starts, 0, 0)).toBe(-1)
  })
})

describe('bucketAxisTicks over several days', () => {
  it('puts day ticks on the first bucket of each local day', () => {
    const start = Date.parse('2026-11-23T11:30:00Z')
    const starts = Array.from({ length: 7 * 24 }, (_, i) => start + i * HOUR)
    const ticks = bucketAxisTicks(starts, HOUR, 7 * DAY, 8, 'Asia/Kolkata')
    expect(ticks.length).toBeGreaterThan(3)
    for (const t of ticks) {
      // Kolkata midnight is 18:30 UTC, so the first bucket of a local day
      // starts at 18:30Z.
      expect(new Date(t.value).toISOString().slice(11, 16)).toBe('18:30')
      expect(t.label).toMatch(/^Nov \d+$/)
    }
  })
})
