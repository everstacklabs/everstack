import { afterEach, describe, expect, it, vi } from 'vitest'
import { listSandboxUsage, type SandboxUsage, type SandboxUsageRow } from '@/server/sandbox'
import { computeTime, usageCsv } from './usage'

const fixture: SandboxUsageRow = {
  sandboxId: 'abc', name: ' =HYPERLINK("test", "abc")\r\n🎉', shortCode: '@name', deleted: true,
  runs: '4', computeSeconds: '3750', settledUsd: 0.000000123, estimatedUsd: 0, totalUsd: 0.000000123, hasEstimate: false,
}
const report: SandboxUsage = {
  rows: [fixture], total: 1, runs: '4', computeSeconds: '3750', settledUsd: 0.000000123, estimatedUsd: 0,
  totalUsd: 0.000000123, deletedUsd: 0.000000123, deletedCount: 1, estimatedCount: 0, revision: 'version-1',
  startTime: '2024-01-01T00:00:00Z', endTime: '2024-02-01T00:00:00Z', asOf: '2024-02-20T01:35:10.124111Z',
}
const filters = { month: '2024-01', sort: 'cost_desc' } as const
const signal = new AbortController().signal
afterEach(() => vi.unstubAllGlobals())

describe('Instance compute usage', () => {
  it('keeps exact time for short and long allocations', () => {
    expect(computeTime('0')).toBe('0s')
    expect(computeTime('1')).toBe('1s')
    expect(computeTime('3750')).toBe('1h 2m 30s')
  })

  it('fills omitted proto3 zeros and refuses a missing snapshot', async () => {
    const fetch = vi.fn()
      .mockResolvedValueOnce(Response.json({ ...report, rows: [{ sandboxId: 'abc' }] }))
      .mockResolvedValueOnce(Response.json({}))
    vi.stubGlobal('fetch', fetch)
    const req = { ...filters, limit: 50, offset: 0 }
    const page = await listSandboxUsage(req, signal)
    expect(page.rows[0]).toEqual({
      name: '', sandboxId: 'abc', shortCode: '', deleted: false, hasEstimate: false,
      runs: '0', computeSeconds: '0', settledUsd: 0, estimatedUsd: 0, totalUsd: 0,
    })
    expect(fetch).toHaveBeenCalledWith(expect.stringMatching(/\/ListSandboxUsage$/),
      expect.objectContaining({ credentials: 'include', body: JSON.stringify(req), signal }))
    await expect(listSandboxUsage(req)).rejects.toThrow('Incomplete')
  })

  it('keeps raw amounts and neutralizes formula prefixes, quotes and multiline text', async () => {
    const csv = await usageCsv(report, filters, async () => report, signal)
    expect(csv).toContain(`"abc","'@name","' =HYPERLINK(""test"", ""abc"")\r\n🎉",true,4,3750,1.23e-7,0,1.23e-7,false\r\n`)
    expect(csv).toContain(`${report.startTime},${report.endTime},${report.asOf}`)
  })

  it('restarts at row zero using the displayed revision, through the final page', async () => {
    const snapshot = { ...report, total: 251 }
    const fetch = vi.fn(async ({ offset }: { offset: number }) => ({
      ...snapshot,
      rows: Array.from({ length: offset ? 1 : 250 }, (_, i) => ({ ...fixture, name: 'row', sandboxId: String(offset + i) })),
    }))
    const csv = await usageCsv(snapshot, filters, fetch, signal)
    expect(fetch).toHaveBeenNthCalledWith(2, { ...filters, asOf: report.asOf, revision: report.revision, limit: 250, offset: 250 }, signal)
    expect(csv.trim().split('\r\n')).toHaveLength(252)
    expect(csv).toContain('"250"')
  })

  it('rejects canceled, truncated, duplicated or mixed exports', async () => {
    const abort = new AbortController()
    abort.abort()
    await expect(usageCsv(report, filters, async () => report, abort.signal)).rejects.toThrow()
    for (const changed of [
      { rows: [] }, { rows: [fixture, fixture] }, { asOf: 'now' }, { revision: 'other' }, { total: 2 }, { endTime: 'other' },
    ]) {
      await expect(usageCsv(report, filters, async () => ({ ...report, ...changed }), signal)).rejects.toThrow()
    }
    await expect(usageCsv({ ...report, total: 2 }, filters, async () => ({ ...report, total: 2 }), signal)).rejects.toThrow('Inconsistent')
  })
})
