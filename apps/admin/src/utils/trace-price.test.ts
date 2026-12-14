import { describe, expect, it } from 'vitest'
import { costChange, formatTracePrice, sessionTokenCount, summarizeTracePrices, tracePrice } from './trace-price'

const measuredZero = { totalCost: 0, pricedSpanCount: 1 }
const priced = { totalCost: 0.05, pricedSpanCount: 2 }
const partial = { ...priced, unpricedSpanCount: 2 }
const missing = { totalCost: 0, unpricedSpanCount: 1 }
const noEvidence = { totalCost: 0 }

describe('trace cost coverage', () => {
  it('includes total-only calls and supports servers with only an input/output split', () => {
    const session = { totalInputTokens: 5n, totalOutputTokens: 7n }
    expect(sessionTokenCount({ ...session, totalTokens: 57n })).toBe(57n)
    expect(sessionTokenCount({ ...session, totalTokens: 0n })).toBe(12n)
    expect(sessionTokenCount(session)).toBe(12n)
  })
  it('preserves a measured zero and legacy positive totals', () => {
    expect(formatTracePrice(measuredZero)).toBe('$0.00000')
    expect(formatTracePrice({ totalCost: 0.012 })).toBe('$0.01200')
    expect(formatTracePrice(noEvidence)).toBe('Unavailable')
    expect(formatTracePrice(missing)).toBe('Unpriced')
    expect(formatTracePrice(partial)).toBe('$0.05000 (partial)')
    expect(formatTracePrice({ totalCost: 0, pricedSpanCount: 1n, unpricedSpanCount: 1n })).toBe('$0.00000 (partial)')
    expect(tracePrice({ totalCost: NaN, pricedSpanCount: 1 }).amount).toBeUndefined()
  })
  it('labels the visible subtotal and keeps missing evidence out of averages and deltas', () => {
    expect(summarizeTracePrices([priced, partial, missing])).toMatchObject({ amount: 0.1, status: 'partial' })
    expect(summarizeTracePrices([missing, noEvidence])).toEqual({ status: 'unpriced' })
    expect(summarizeTracePrices([])).toEqual({ status: 'unavailable' })
    expect(summarizeTracePrices([measuredZero])).toEqual({ amount: 0, status: 'priced' })
    expect(costChange(priced, measuredZero)).toBe(-0.05)
    expect(costChange(priced, priced)).toBe(0)
    for (const unavailable of [partial, missing, noEvidence]) {
      expect(costChange(priced, unavailable)).toBeUndefined()
      expect(costChange(unavailable, priced)).toBeUndefined()
    }
  })
})
