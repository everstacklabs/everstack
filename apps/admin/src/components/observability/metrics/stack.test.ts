import { describe, expect, it } from 'vitest'
import { stackValues, tooltipTotal } from './stack'
import { buildTimeChartOption, lineColor, type DrawnLine } from './chart-option'
import { chartAxis } from './series-model'

describe('stackValues', () => {
  it('draws each series at the cumulative value and keeps its own value', () => {
    const s = stackValues([
      [10, 4, 0],
      [5, 6, 2],
    ])
    expect(s.base).toEqual([
      [0, 0, 0],
      [10, 4, 0],
    ])
    expect(s.top).toEqual([
      [10, 4, 0],
      [15, 10, 2],
    ])
    expect(s.own).toEqual([
      [10, 4, 0],
      [5, 6, 2],
    ])
    expect(s.totals).toEqual([15, 10, 2])
  })

  it('treats a missing value as adding nothing, and a bucket with no values as no total', () => {
    const s = stackValues([
      [3, null, null],
      [null, 2, null],
    ])
    expect(s.top).toEqual([
      [3, 0, 0],
      [3, 2, 0],
    ])
    expect(s.own[0]).toEqual([3, null, null])
    expect(s.totals).toEqual([3, 2, null])
  })

  it('sums only present tooltip rows', () => {
    expect(
      tooltipTotal([
        { value: 10, missing: false },
        { value: 0, missing: true },
        { value: 5, missing: false },
      ]),
    ).toBe(15)
    expect(tooltipTotal([{ value: 0, missing: true }])).toBeNull()
  })
})

const HOUR = 3_600_000
const START = Date.UTC(2026, 10, 30, 0, 0)

function lines(values: number[][]): DrawnLine[] {
  return values.map((vs, i) => ({
    key: `s${i}`,
    name: `Series ${i}`,
    color: lineColor({ key: `s${i}`, points: [] }, i, 'dark'),
    points: vs.map((value, j) => ({ timestamp: START + j * HOUR, value })),
  }))
}

type Datum = { value: [number, number | null]; tooltipValue: number | null }
type Series = { id: string; type: string; data: unknown[] }

describe('buildTimeChartOption', () => {
  const axis = chartAxis(
    { start: new Date(START).toISOString(), end: new Date(START + 3 * HOUR).toISOString() },
    'hour',
  )

  it('stacks additive series so the y extent is the total, and reports own values', () => {
    const option = buildTimeChartOption({ lines: lines([[10, 10, 10], [5, 5, 5]]), axis, unit: 'count', stacked: true })
    const series = option.series as Series[]
    const top = series.find((s) => s.id === 'line:Series 1')!.data as Datum[]
    expect(top.map((d) => d.value[1])).toEqual([15, 15, 15])
    expect(top.map((d) => d.tooltipValue)).toEqual([5, 5, 5])
    // One filled band per series, drawn between the edges, not from zero.
    expect(series.filter((s) => s.type === 'custom')).toHaveLength(2)
  })

  it('shows each own value and the total in the tooltip', () => {
    const option = buildTimeChartOption({ lines: lines([[10, 10, 10], [5, 5, 5]]), axis, unit: 'count', stacked: true })
    const series = option.series as Series[]
    const params = ['Series 0', 'Series 1'].map((name) => {
      const s = series.find((x) => x.id === `line:${name}`)!
      const d = s.data[0] as Datum
      return { seriesName: name, seriesId: s.id, axisValue: START, data: d, value: d.value }
    })
    const html = (option.tooltip as { formatter: (p: unknown) => string }).formatter(params)
    expect(html).toContain('>10<')
    expect(html).toContain('>5<')
    expect(html).toContain('Total')
    expect(html).toContain('>15<')
  })

  it('marks a partial estimate and keeps missing model prices out of stacked bands', () => {
    const costs = lines([[1, 0, 1], [0.2, 0.3, 0.4]])
    costs[0]!.points[0]!.priceStatus = 'partial'
    costs[0]!.points[1]!.value = null
    costs[0]!.points[1]!.priceStatus = 'unpriced'
    const option = buildTimeChartOption({ lines: costs, axis, unit: 'usd', stacked: true })
    const series = option.series as Series[]
    const main = series.find((s) => s.id === 'line:Series 0')!.data as Datum[]
    expect(main.map((d) => d.value[1])).toEqual([1, null, 1])
    const html = (option.tooltip as { formatter: (p: unknown) => string }).formatter([
      { seriesName: 'Series 0', seriesId: 'line:Series 0', axisValue: START, data: main[0], value: main[0]!.value },
    ])
    expect(html).toContain('$1.00 (partial)')
    expect(html).toContain('Known subtotal')
  })

  it('leaves unstacked lines at their own values', () => {
    const option = buildTimeChartOption({ lines: lines([[10, 10, 10], [5, 5, 5]]), axis, unit: 'count' })
    const series = option.series as Series[]
    const second = series.find((s) => s.id === 'line:Series 1')!.data as Datum[]
    expect(second.map((d) => d.value[1])).toEqual([5, 5, 5])
    expect(series.some((s) => s.type === 'custom')).toBe(false)
  })

  it('draws the in-progress bucket on a dashed layer and says so in the tooltip', () => {
    // Past the halfway point, so the summed bucket is drawn (see hidePartialTail).
    const now = START + 2 * HOUR + 40 * 60_000
    const option = buildTimeChartOption({ lines: lines([[10, 12, 2]]), axis, unit: 'count', nowMs: now })
    const series = option.series as (Series & { lineStyle?: { type?: string } })[]
    const main = series.find((s) => s.id === 'line:Series 0')!.data as Datum[]
    // The main line stops at the last complete bucket but still answers there.
    expect(main.map((d) => d.value[1])).toEqual([10, 12, null])
    expect(main[2]!.tooltipValue).toBe(2)
    const tail = series.find((s) => s.id.includes('partial:'))!
    expect(tail.lineStyle?.type).toBe('dashed')
    expect(tail.data).toEqual([
      [START + HOUR, 12],
      [START + 2 * HOUR, 2],
    ])
    const header = (option.tooltip as { formatter: (p: unknown) => string }).formatter([
      { seriesName: 'Series 0', seriesId: 'line:Series 0', axisValue: START + 2 * HOUR, data: main[2], value: main[2]!.value },
    ])
    expect(header).toContain('in progress')
  })

  it('leaves a young summed bucket off instead of drawing a cliff', () => {
    const now = START + 2 * HOUR + 10 * 60_000
    const option = buildTimeChartOption({ lines: lines([[10, 12, 2]]), axis, unit: 'count', nowMs: now })
    const series = option.series as Series[]
    expect(series.some((s) => s.id.includes('partial:'))).toBe(false)
    const main = series.find((s) => s.id === 'line:Series 0')!.data as Datum[]
    expect(main.map((d) => d.value[1])).toEqual([10, 12, null])
  })

  it('draws every bucket solid once the window is complete', () => {
    const option = buildTimeChartOption({ lines: lines([[10, 12, 2]]), axis, unit: 'count', nowMs: START + 3 * HOUR })
    const series = option.series as Series[]
    expect(series.some((s) => s.id.includes('partial:'))).toBe(false)
  })

  it('leaves room under the plot for the tick labels', () => {
    const option = buildTimeChartOption({ lines: lines([[1, 2, 3]]), axis, unit: 'count' })
    expect((option.grid as { bottom: number }).bottom).toBeGreaterThanOrEqual(16)
  })
})
