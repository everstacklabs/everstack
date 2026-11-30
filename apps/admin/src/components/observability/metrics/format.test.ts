import { describe, expect, it } from 'vitest'
import {
  formatByUnit,
  formatCount,
  formatLatency,
  formatMaybe,
  formatPercent,
  formatPerMinute,
  formatTokensPerSec,
  formatUsd,
} from './format'

describe('formatUsd', () => {
  it.each([
    [0, '$0'],
    [0.00042, '$0.00042'],
    [0.000123456, '$0.0001235'],
    [0.5, '$0.50'],
    [0.1234, '$0.1234'],
    [0.01, '$0.01'],
    [1, '$1.00'],
    [12.345, '$12.35'],
    [1234.5, '$1,234.50'],
    [1e-10, '<$0.00000001'],
  ])('%s -> %s', (n, out) => {
    expect(formatUsd(n)).toBe(out)
  })

  it('never shows a non-zero cost as $0.00', () => {
    for (const n of [0.004, 0.0004, 0.00004, 0.000004]) {
      expect(formatUsd(n)).not.toMatch(/^\$0\.00$/)
      expect(formatUsd(n)).not.toBe('$0')
    }
  })

  it('reads a non-finite value as no data', () => {
    expect(formatUsd(Number.NaN)).toBe('No data')
  })
})

describe('formatLatency', () => {
  it.each([
    [0, '0ms'],
    [2.44, '2.4ms'],
    [250.4, '250ms'],
    [999, '999ms'],
    [1500, '1.5s'],
    [12_345, '12.35s'],
    [65_000, '1m 5s'],
    [120_000, '2m'],
  ])('%s -> %s', (n, out) => {
    expect(formatLatency(n)).toBe(out)
  })
})

describe('formatPercent', () => {
  it.each([
    [0, '0%'],
    [0.0512, '5.12%'],
    [0.25, '25%'],
    [0.123, '12.3%'],
    [0.00001, '<0.01%'],
    [1, '100%'],
  ])('%s -> %s', (n, out) => {
    expect(formatPercent(n)).toBe(out)
  })
})

describe('formatPerMinute', () => {
  it.each([
    [0, '0'],
    [0.35, '0.35'],
    [0.004, '<0.01'],
    [3.5, '3.5'],
    [9.999, '10'],
    [12.34, '12.3'],
    [1500, '1.5K'],
  ])('%s -> %s', (n, out) => {
    expect(formatPerMinute(n)).toBe(out)
  })
})

describe('formatCount', () => {
  it.each([
    [0, '0'],
    [999, '999'],
    [1500, '1.5K'],
    [2_500_000, '2.5M'],
    [0.4, '0.4'],
  ])('%s -> %s', (n, out) => {
    expect(formatCount(n)).toBe(out)
  })
})

describe('formatByUnit / formatMaybe', () => {
  it('routes by unit', () => {
    expect(formatByUnit('usd', 0.00042)).toBe('$0.00042')
    expect(formatByUnit('ms', 1500)).toBe('1.5s')
    expect(formatByUnit('percent', 0.5)).toBe('50%')
    expect(formatByUnit('tokens', 12_000)).toBe('12K')
    expect(formatTokensPerSec(42.25)).toBe('42.3 tok/s')
  })

  it('shows "No data" for a missing value, never 0', () => {
    expect(formatMaybe('ms', null)).toBe('No data')
    expect(formatMaybe('usd', undefined)).toBe('No data')
    expect(formatMaybe('count', 0)).toBe('0')
  })
})
