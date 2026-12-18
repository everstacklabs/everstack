import { describe, expect, it } from 'vitest'
import { traceListFilters } from './list-filters'

describe('trace request filters', () => {
  it('uses canonical filters even when flat URL fields are missing or stale', () => {
    const result = traceListFilters({
      q: 'failed correlation:c tag:vip duration >= 1.5s provider:p',
      provider: 'stale',
      model: 'stale',
      showOperational: 'true',
    })
    expect(result.fields).toMatchObject({
      statusCode: 'ERROR',
      correlationId: 'c',
      provider: 'p',
      model: undefined,
      tags: ['vip'],
      includeOperational: true,
    })
    expect(result.minDurationNs).toBe(1_500_000_000)
    expect(result.error).toBeNull()
  })

  it('keeps legacy links and correlation lookups distinct', () => {
    const { fields } = traceListFilters({
      correlationId: 'open',
      model: 'm',
      statusCode: 'ok',
    })
    expect(fields.correlationId).toBeUndefined()
    expect(fields.model).toBe('m')
    expect(fields.statusCode).toBe('OK')
  })

  it('sends preset and output filters instead of dropping them or searching inputs', () => {
    const { fields, error } = traceListFilters({
      q: 'tool_error retry no_output output contains "refund"',
    })
    expect(error).toBeNull()
    expect(fields.query).toBeUndefined()
    expect(fields.filters).toEqual([
      { scope: 'any', field: 'tool.error', op: 'exists', value: '' },
      { scope: 'any', field: 'fallback.attempt', op: 'exists', value: '' },
      { scope: 'any', field: 'output', op: '!exists', value: '' },
      { scope: 'any', field: 'output', op: 'contains', value: 'refund' },
    ])
  })

  it('does not silently broaden malformed filters', () => {
    expect(traceListFilters({ q: 'unknown:value' }).error).toBeTruthy()
    expect(traceListFilters({ minCost: 'oops' }).error).toBeTruthy()
  })
})
