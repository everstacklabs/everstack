import { describe, expect, it } from 'vitest'
import { liveStepMs, presetMs, resolveWindow, windowMs } from './time-window'

const MINUTE = 60_000
const HOUR = 60 * MINUTE
const DAY = 24 * HOUR

describe('resolveWindow', () => {
  it('ends a preset at the given clock and spans the preset length', () => {
    const now = Date.UTC(2026, 10, 20, 13, 7, 0)
    const w = resolveWindow('24h', undefined, undefined, now)
    expect(w.relative).toBe(true)
    expect(w.end).toBe(new Date(now).toISOString())
    expect(windowMs(w)).toBe(DAY)
  })

  it('keeps a custom range fixed whatever the clock says', () => {
    const w = resolveWindow('custom', '2026-11-01T00:00:00Z', '2026-11-02T00:00:00Z', Date.UTC(2026, 10, 20))
    expect(w.relative).toBe(false)
    expect(w.start).toBe('2026-11-01T00:00:00.000Z')
    expect(w.end).toBe('2026-11-02T00:00:00.000Z')
  })

  it('falls back to the default preset for an inverted custom range', () => {
    const w = resolveWindow('custom', '2026-11-02T00:00:00Z', '2026-11-01T00:00:00Z', Date.UTC(2026, 10, 20))
    expect(w.relative).toBe(true)
    expect(windowMs(w)).toBe(presetMs('24h'))
  })
})

describe('liveStepMs', () => {
  it('advances short windows every minute and long ones less often', () => {
    expect(liveStepMs(15 * MINUTE)).toBe(MINUTE)
    expect(liveStepMs(6 * HOUR)).toBe(MINUTE)
    expect(liveStepMs(DAY)).toBe(5 * MINUTE)
    expect(liveStepMs(30 * DAY)).toBe(15 * MINUTE)
  })
})
