import { describe, expect, it } from 'vitest'
import { cacheShare, readStat, statDef, statSummary } from './stats'
import { floorToMinute, resolveWindow, windowMs } from './time-window'

type D = NonNullable<Parameters<typeof readStat>[1]>

function dashboard(over: Partial<D> = {}): D {
  return {
    totalRequests: 0n,
    totalErrors: 0n,
    errorRate: 0,
    avgLatencyMs: 0,
    p50LatencyMs: 0,
    p95LatencyMs: 0,
    p99LatencyMs: 0,
    totalCost: 0,
    totalTokens: 0n,
    totalInputTokens: 0n,
    totalOutputTokens: 0n,
    totalCachedTokens: 0n,
    totalReasoningTokens: 0n,
    activeUsers: 0n,
    activeSessions: 0n,
    totalAgentTurns: 0n,
    avgAgentTurnMs: 0,
    totalLlmCalls: 0n,
    totalLlmErrors: 0n,
    llmErrorRate: 0,
    llmP50LatencyMs: 0,
    llmP95LatencyMs: 0,
    ttftSamples: 0n,
    ttftP50Ms: 0,
    ttftP95Ms: 0,
    outputTokensPerSec: 0,
    ...over,
  }
}

describe('readStat', () => {
  it('is undefined while the dashboard is not loaded', () => {
    expect(readStat('request_count', undefined, 60)).toBeUndefined()
  })

  it('reports TTFT as no data when no call reported one', () => {
    const d = dashboard({ totalLlmCalls: 10n, ttftSamples: 0n, ttftP50Ms: 0 })
    expect(readStat('ttft_p50', d, 60)).toBeNull()
    expect(readStat('ttft_p50', { ...d, ttftSamples: 3n, ttftP50Ms: 420 }, 60)).toBe(420)
  })

  it('reports latency over zero requests as no data, not 0 ms', () => {
    expect(readStat('p95_latency_ms', dashboard(), 60)).toBeNull()
    expect(readStat('request_count', dashboard(), 60)).toBe(0)
  })

  it('derives per-minute and per-unit values from the same message', () => {
    const d = dashboard({ totalRequests: 21n, totalCost: 0.42, totalTokens: 2000n })
    expect(readStat('requests_per_min', d, 60)).toBeCloseTo(0.35)
    expect(readStat('cost_per_request', d, 60)).toBeCloseTo(0.02)
    expect(readStat('cost_per_1k_tokens', d, 60)).toBeCloseTo(0.21)
  })

  it('distinguishes free requests from missing prices and avoids partial averages and comparisons', () => {
    const base = dashboard({ totalRequests: 2n, totalTokens: 2000n, totalCost: 1, pricedSpanCount: 1n })
    const mixed = { ...base, totalCost: 0.5, unpricedSpanCount: 1n }
    const free = { ...base, totalCost: 0 }
    const unknown = { ...free, pricedSpanCount: 0n, unpricedSpanCount: 1n }
    expect(readStat('total_cost', free, 60)).toBe(0)
    expect(readStat('total_cost', unknown, 60)).toBeNull()
    expect(readStat('total_cost', dashboard(), 60)).toBeNull()
    for (const id of ['cost_per_request', 'cost_per_1k_tokens'] as const) {
      expect(readStat(id, mixed, 60)).toBeNull()
      expect(readStat(id, free, 60)).toBe(0)
      expect(readStat(id, unknown, 60)).toBeNull()
    }
    expect(statSummary('total_cost', mixed, base, 60, false)).toMatchObject({ value: 0.5, partial: true, badge: null })
    expect(statSummary('total_cost', base, mixed, 60, false).badge).toBeNull()
    expect(statSummary('total_cost', base, free, 60, false).badge).toBeNull()
    expect(statSummary('total_cost', free, base, 60, false).badge).toMatchObject({ kind: 'change' })
    expect(statSummary('request_count', mixed, base, 60, false).badge).toMatchObject({ kind: 'change' })
  })
})

describe('resolveWindow', () => {
  const now = Date.parse('2026-11-30T08:15:42.123Z')

  it('ends a preset at now floored to the minute, and moves with now', () => {
    const w = resolveWindow('1h', undefined, undefined, now)
    expect(w).toEqual({ start: '2026-11-30T07:15:00.000Z', end: '2026-11-30T08:15:00.000Z', relative: true })
    const later = resolveWindow('1h', undefined, undefined, now + 60_000)
    expect(later.end).toBe('2026-11-30T08:16:00.000Z')
    expect(windowMs(later)).toBe(3_600_000)
  })

  it('keeps a custom range fixed', () => {
    const w = resolveWindow('custom', '2026-11-01T00:00:00Z', '2026-11-02T00:00:00Z', now)
    expect(w).toEqual({ start: '2026-11-01T00:00:00.000Z', end: '2026-11-02T00:00:00.000Z', relative: false })
  })

  it('falls back to 24h for an invalid custom range', () => {
    const w = resolveWindow('custom', 'nope', undefined, now)
    expect(windowMs(w)).toBe(86_400_000)
    expect(Date.parse(w.end)).toBe(floorToMinute(now))
  })
})

describe('prompt cache share', () => {
  it('is cached over input tokens', () => {
    expect(cacheShare({ totalCachedTokens: 25n, totalInputTokens: 100n })).toBe(0.25)
  })
  it('has no value when no input was sent', () => {
    expect(cacheShare({ totalCachedTokens: 0n, totalInputTokens: 0n })).toBeNull()
  })
  it('reads through readStat with a percent unit', () => {
    expect(statDef('cache_share').unit).toBe('percent')
    expect(readStat('cache_share', dashboard({ totalCachedTokens: 30n, totalInputTokens: 120n }), 60)).toBe(0.25)
    expect(readStat('cache_share', dashboard({ totalInputTokens: 0n }), 60)).toBeNull()
  })
})
