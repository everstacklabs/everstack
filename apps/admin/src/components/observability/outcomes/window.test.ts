import { describe, expect, it } from 'vitest'
import { parseEsql } from '@/utils/esql'
import {
  allowedOutcomeGranularities,
  defaultOutcomeGranularity,
  previousWindow,
  resolveOutcomeGranularity,
  tracesSearch,
} from './window'

const HOUR = 3_600_000
const DAY = 24 * HOUR

describe('outcome granularity', () => {
  it('only uses bucket sizes the outcome handler knows', () => {
    // 15minute is not one: the server would bucket it hourly.
    expect(defaultOutcomeGranularity(12 * HOUR)).toBe('5minute')
    expect(defaultOutcomeGranularity(HOUR)).toBe('minute')
    expect(defaultOutcomeGranularity(7 * DAY)).toBe('hour')
    expect(defaultOutcomeGranularity(30 * DAY)).toBe('6hour')
    expect(allowedOutcomeGranularities(DAY)).not.toContain('15minute')
    expect(resolveOutcomeGranularity('15minute', DAY)).toBe('hour')
  })

  it('keeps bucket counts readable', () => {
    expect(allowedOutcomeGranularities(DAY)).toEqual(['5minute', 'hour', '6hour'])
    expect(resolveOutcomeGranularity('minute', 7 * DAY)).toBe('hour')
    expect(resolveOutcomeGranularity('day', 30 * DAY)).toBe('day')
  })
})

describe('previousWindow', () => {
  it('is the same length and ends where the window starts', () => {
    expect(previousWindow({ start: '2026-11-29T00:00:00.000Z', end: '2026-11-30T00:00:00.000Z' })).toEqual({
      start: '2026-11-28T00:00:00.000Z',
      end: '2026-11-29T00:00:00.000Z',
    })
  })
})

describe('tracesSearch', () => {
  const w = { start: '2026-11-29T00:00:00.000Z', end: '2026-11-30T00:00:00.000Z' }

  it('keeps the window and asks for agent runs only', () => {
    expect(tracesSearch(w)).toEqual({ live: 'false', range: 'custom', from: w.start, to: w.end, q: 'has:agent' })
  })

  it('narrows to the agent by name, quoting when needed', () => {
    const q = tracesSearch({ ...w, agentName: 'Research agent' }).q
    expect(q).toBe('has:agent agent:"Research agent"')
    expect(parseEsql(q).ok).toBe(true)
  })

  it('carries nothing else, so no other search text can leak into Traces', () => {
    expect(Object.keys(tracesSearch(w)).sort()).toEqual(['from', 'live', 'q', 'range', 'to'])
  })
})
