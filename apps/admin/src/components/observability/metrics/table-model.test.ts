import { describe, expect, it } from 'vitest'
import { cellDelta, cellValue, formatCell, nextSort } from './table-model'

describe('table cells', () => {
  it('leaves a missing metric empty instead of showing 0', () => {
    const values = { request_count: 5500, total_cost: 0 }
    expect(cellValue(values, 'llm_p95_latency_ms')).toBeNull()
    expect(formatCell(values, 'llm_p95_latency_ms')).toBe('')
    expect(formatCell(undefined, 'request_count')).toBe('')
  })

  it('keeps a computed zero', () => {
    expect(cellValue({ total_cost: 0 }, 'total_cost')).toBe(0)
    expect(formatCell({ total_cost: 0 }, 'total_cost')).toBe('$0')
  })

  it('marks subtotals and skips deltas if either period lacks a price', () => {
    const mixed = { pricedSpanCount: 2n, unpricedSpanCount: 1n }
    const complete = { pricedSpanCount: 1n, unpricedSpanCount: 0n }
    const v = { total_cost: 0.2, request_count: 3 }
    const before = { total_cost: 0.4, request_count: 2 }
    expect(formatCell(v, 'total_cost', mixed)).toBe('$0.20 (partial)')
    expect(formatCell(v, 'request_count', mixed)).toBe('3')
    for (const pair of [[mixed, complete], [complete, mixed]] as const) {
      const row = { costCoverage: pair[0], previousCostCoverage: pair[1] }
      expect(cellDelta(v, before, 'total_cost', row)).toBeNull()
      expect(cellDelta(v, before, 'request_count', row)).not.toBeNull()
    }
  })

  it('formats per unit', () => {
    const v = {
      request_count: 23749,
      total_cost: 115.524,
      llm_error_rate: 0.0178,
      llm_p95_latency_ms: 13661.7,
      ttft_p95: 797.4,
      output_tokens_per_sec: 84.09,
    }
    expect(formatCell(v, 'request_count')).toBe('23.7K')
    expect(formatCell(v, 'total_cost')).toBe('$115.52')
    expect(formatCell(v, 'llm_error_rate')).toBe('1.78%')
    expect(formatCell(v, 'llm_p95_latency_ms')).toBe('13.66s')
    expect(formatCell(v, 'ttft_p95')).toBe('797ms')
    expect(formatCell(v, 'output_tokens_per_sec')).toBe('84.1 tok/s')
  })

  it('ignores non-finite values', () => {
    expect(cellValue({ x: Number.NaN }, 'x')).toBeNull()
  })

  it('shows a delta only when both periods have the value', () => {
    expect(cellDelta({ total_cost: 110 }, { total_cost: 100 }, 'total_cost')).toEqual({
      kind: 'change',
      text: '+10.0%',
      tone: 'bad',
    })
    expect(cellDelta({ total_cost: 110 }, {}, 'total_cost')).toBeNull()
    expect(cellDelta({}, { total_cost: 100 }, 'total_cost')).toBeNull()
    expect(cellDelta({ output_tokens_per_sec: 90 }, { output_tokens_per_sec: 100 }, 'output_tokens_per_sec')?.tone).toBe('bad')
  })
})

describe('nextSort', () => {
  it('flips the direction of the sorted column', () => {
    expect(nextSort({ by: 'total_cost', ascending: false }, 'total_cost')).toEqual({ by: 'total_cost', ascending: true })
    expect(nextSort({ by: 'total_cost', ascending: true }, 'total_cost')).toEqual({ by: 'total_cost', ascending: false })
  })
  it('ranks a newly clicked column largest first', () => {
    expect(nextSort({ by: 'total_cost', ascending: true }, 'llm_p95_latency_ms')).toEqual({
      by: 'llm_p95_latency_ms',
      ascending: false,
    })
  })
})
