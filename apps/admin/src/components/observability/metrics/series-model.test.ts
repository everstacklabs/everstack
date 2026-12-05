import { describe, expect, it } from 'vitest'
import { isEmptyModel, seriesModel, type SeriesResponseLike } from './series-model'

const HOUR = 3_600_000
const at = (iso: string) => Date.parse(iso)
const b = (iso: string, value: number) => ({
  timestamp: { seconds: BigInt(at(iso) / 1000), nanos: 0 },
  value,
})

describe('seriesModel', () => {
  const window = { start: '2026-11-28T10:30:00.000Z', end: '2026-11-28T14:30:00.000Z' }

  it('builds the axis from the granularity the server used', () => {
    const resp: SeriesResponseLike = { series: [], previousSeries: [], granularity: 'hour', zeroFilled: true }
    const m = seriesModel(resp, window)
    expect(m.axis.stepMs).toBe(HOUR)
    expect(m.axis.starts.map((s) => new Date(s).toISOString())).toEqual([
      '2026-11-28T10:00:00.000Z',
      '2026-11-28T11:00:00.000Z',
      '2026-11-28T12:00:00.000Z',
      '2026-11-28T13:00:00.000Z',
      '2026-11-28T14:00:00.000Z',
    ])
    // Pinned from the first (floored) bucket to the window end.
    expect(m.axis.min).toBe(at('2026-11-28T10:00:00Z'))
    expect(m.axis.max).toBe(at('2026-11-28T14:30:00Z'))
  })

  it('leaves gaps in a non-zero-filled series', () => {
    const resp: SeriesResponseLike = {
      series: [{ metricName: 'p95_latency_ms', buckets: [b('2026-11-28T10:00:00Z', 300), b('2026-11-28T13:00:00Z', 280)] }],
      previousSeries: [],
      granularity: 'hour',
      zeroFilled: false,
    }
    const m = seriesModel(resp, window)
    expect(m.lines[0]!.points.map((p) => p.value)).toEqual([300, null, null, 280, null])
  })

  it('shifts the previous period onto the window and keeps true timestamps', () => {
    const resp: SeriesResponseLike = {
      series: [{ metricName: 'request_count', buckets: [] }],
      previousSeries: [{ metricName: 'request_count', buckets: [b('2026-11-28T07:00:00Z', 5)] }],
      granularity: 'hour',
      zeroFilled: true,
    }
    const m = seriesModel(resp, window, { withPrevious: true })
    const prev = m.lines.find((l) => l.previous)!
    expect(prev.originalTimestamps![0]).toBe(at('2026-11-28T06:00:00Z'))
    expect(prev.points[0]!.timestamp).toBe(at('2026-11-28T10:00:00Z'))
    const idx = prev.originalTimestamps!.indexOf(at('2026-11-28T07:00:00Z'))
    expect(prev.points[idx]!.value).toBe(5)
    expect(prev.points[idx]!.timestamp).toBe(at('2026-11-28T11:00:00Z'))
  })

  it('treats all-zero counts and all-null values as empty, zero rates as data', () => {
    expect(isEmptyModel([{ key: 'a', points: [{ timestamp: 0, value: 0 }] }], true)).toBe(true)
    expect(isEmptyModel([{ key: 'a', points: [{ timestamp: 0, value: null }] }], false)).toBe(true)
    expect(isEmptyModel([{ key: 'a', points: [{ timestamp: 0, value: 0 }] }], false)).toBe(false)
  })
})
