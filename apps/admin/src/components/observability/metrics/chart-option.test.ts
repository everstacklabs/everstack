import { describe, expect, it } from 'vitest'
import { hidePartialTail } from './chart-option'

const H = 3_600_000

describe('hidePartialTail', () => {
  it('hides a young summed bucket and keeps it once half full', () => {
    expect(hidePartialTail('count', 5, 10 * H, H, 10 * H + 10 * 60_000)).toBe(true)
    expect(hidePartialTail('usd', 5, 10 * H, H, 10 * H + 0.49 * H)).toBe(true)
    expect(hidePartialTail('tokens', 5, 10 * H, H, 10 * H + 0.5 * H)).toBe(false)
  })

  it('always keeps the tail of rates, averages and percentiles', () => {
    expect(hidePartialTail('percent', 5, 10 * H, H, 10 * H + 60_000)).toBe(false)
    expect(hidePartialTail('ms', 5, 10 * H, H, 10 * H + 60_000)).toBe(false)
  })

  it('does nothing when no bucket is in progress or there is no clock', () => {
    expect(hidePartialTail('count', -1, Infinity, H, 10 * H)).toBe(false)
    expect(hidePartialTail('count', 5, 10 * H, H, undefined)).toBe(false)
  })
})
