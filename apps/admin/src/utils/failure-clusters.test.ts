import { describe, it, expect } from 'vitest'
import { normalizeErrorSignature, clusterFailures, type FailureRow } from './failure-clusters'

describe('normalizeErrorSignature', () => {
  it('strips uuids, hex, numbers, paths and quoted strings to a stable fingerprint', () => {
    const a = normalizeErrorSignature(
      'connection to 550e8400-e29b-41d4-a716-446655440000 failed at 0x1f after 1234 retries reading /var/run/foo.sock',
    )
    const b = normalizeErrorSignature(
      'connection to 6ba7b810-9dad-11d1-80b4-00c04fd430c8 failed at 0x2a after 9 retries reading /tmp/bar.sock',
    )
    expect(a).toBe(b)
    expect(a).toContain('<uuid>')
    expect(a).toContain('<hex>')
    expect(a).toContain('<n>')
    expect(a).toContain('<path>')
  })

  it('lowercases and collapses whitespace', () => {
    expect(normalizeErrorSignature('  TIMEOUT   While    Waiting ')).toBe('timeout while waiting')
  })

  it('caps the signature length at 200 chars', () => {
    expect(normalizeErrorSignature('x'.repeat(500)).length).toBe(200)
  })
})

describe('clusterFailures', () => {
  it('groups rows by normalized signature and ranks by count', () => {
    const rows: FailureRow[] = [
      { traceId: 't1', error: 'rate limit exceeded for key abc-111', spanName: 'chat' },
      { traceId: 't2', error: 'rate limit exceeded for key abc-222', spanName: 'chat' },
      { traceId: 't3', error: 'rate limit exceeded for key abc-333', spanName: 'embed' },
      { traceId: 't4', statusMessage: 'context deadline exceeded', spanName: 'chat' },
    ]
    const clusters = clusterFailures(rows)
    expect(clusters).toHaveLength(2)
    expect(clusters[0].count).toBe(3)
    expect(clusters[0].spanNames.sort()).toEqual(['chat', 'embed'])
    expect(clusters[1].count).toBe(1)
  })

  it('caps sample trace ids at 5 and dedupes them', () => {
    const rows: FailureRow[] = Array.from({ length: 8 }, (_, i) => ({
      traceId: `t${i}`,
      error: 'same failure 0x0',
    }))
    rows.push({ traceId: 't0', error: 'same failure 0x9' }) // duplicate trace id
    const clusters = clusterFailures(rows)
    expect(clusters).toHaveLength(1)
    expect(clusters[0].sampleTraceIds).toHaveLength(5)
    expect(new Set(clusters[0].sampleTraceIds).size).toBe(5)
  })

  it('falls back to statusMessage and skips rows with no message', () => {
    const rows: FailureRow[] = [
      { traceId: 't1', statusMessage: 'boom' },
      { traceId: 't2' },
      { traceId: 't3', error: '' },
    ]
    const clusters = clusterFailures(rows)
    expect(clusters).toHaveLength(1)
    expect(clusters[0].count).toBe(1)
    expect(clusters[0].label).toBe('boom')
  })
})
