import { describe, expect, it } from 'vitest'
import { IssueStatus } from '@everstack/proto/everstack/issues/v1/issues_pb'
import {
  contextSearch,
  detailView,
  formatTotal,
  issuesContextSchema,
  listView,
  pageInfo,
  statusTabCount,
  triageActions,
  trendSeries,
} from './model'

const counts = { unresolved: 143, regressed: 2, resolved: 20, ignored: 11 }

describe('statusTabCount', () => {
  it('counts regressed issues under Unresolved, as the list does', () => {
    expect(statusTabCount(counts, 'unresolved')).toBe(145)
    expect(statusTabCount(counts, 'regressed')).toBe(2)
    expect(statusTabCount(counts, 'resolved')).toBe(20)
    expect(statusTabCount(counts, 'ignored')).toBe(11)
    expect(statusTabCount(counts, 'all')).toBe(176)
  })

  it('is zero without counts', () => {
    expect(statusTabCount(undefined, 'all')).toBe(0)
  })
})

describe('formatTotal', () => {
  it('marks a truncated count as a lower bound', () => {
    expect(formatTotal(2000, true)).toBe('2,000+')
    expect(formatTotal(145, false)).toBe('145')
  })
})

describe('pageInfo', () => {
  it('pages the filtered total, not the page length', () => {
    expect(pageInfo(145, 1, 50)).toMatchObject({ page: 1, pageCount: 3, first: 1, last: 50, offset: 0, hasPrev: false, hasNext: true })
    expect(pageInfo(145, 3, 50)).toMatchObject({ page: 3, first: 101, last: 145, offset: 100, hasNext: false })
  })

  it('clamps a page past the end, for example after resolving the last rows', () => {
    expect(pageInfo(40, 3, 50)).toMatchObject({ page: 1, pageCount: 1, offset: 0 })
  })

  it('shows no rows for an empty total', () => {
    expect(pageInfo(0, undefined, 50)).toMatchObject({ page: 1, pageCount: 1, first: 0, last: 0, hasNext: false })
  })
})

describe('listView', () => {
  const zero = { unresolved: 0, regressed: 0, resolved: 0, ignored: 0 }

  it('tells an empty window from a filtered-out one', () => {
    expect(listView({ isPending: false, isError: false, data: { issues: [], statusCounts: zero } })).toBe('no-issues')
    expect(listView({ isPending: false, isError: false, data: { issues: [], statusCounts: counts } })).toBe('no-matches')
    expect(listView({ isPending: false, isError: false, data: { issues: [], statusCounts: zero }, query: 'nope' })).toBe('no-matches')
  })

  it('does not show an empty state for the previous filters while new ones load', () => {
    expect(listView({ isPending: false, isError: false, isPlaceholderData: true, data: { issues: [], statusCounts: zero }, query: '' })).toBe('loading')
    expect(listView({ isPending: false, isError: false, isPlaceholderData: true, data: { issues: [1], statusCounts: counts } })).toBe('ready')
  })

  it('keeps rows on a background error and shows the error only without data', () => {
    expect(listView({ isPending: false, isError: true, data: { issues: [1], statusCounts: counts } })).toBe('ready')
    expect(listView({ isPending: false, isError: true })).toBe('error')
    expect(listView({ isPending: true, isError: false })).toBe('loading')
  })
})

describe('detailView', () => {
  it('treats the synthetic answer for an unknown fingerprint as unknown', () => {
    expect(detailView({ isPending: false, isError: false, data: { issue: { title: '', signature: '', count: 0n } } })).toBe('unknown')
  })

  it('keeps a tracked issue with no events in the window', () => {
    expect(detailView({ isPending: false, isError: false, data: { issue: { title: 'boom', signature: 'boom', count: 0n } } })).toBe('ready')
  })
})

describe('triageActions', () => {
  it('offers a way back from every closed status', () => {
    expect(triageActions(IssueStatus.RESOLVED)).toEqual(['reopen'])
    expect(triageActions(IssueStatus.IGNORED)).toEqual(['unignore'])
    expect(triageActions(IssueStatus.REGRESSED)).toEqual(['resolve', 'ignore'])
    expect(triageActions(IssueStatus.UNRESOLVED)).toEqual(['resolve', 'ignore'])
  })
})

describe('trendSeries', () => {
  const ts = (ms: number) => ({ seconds: BigInt(ms / 1000), nanos: 0 })
  const DAY = 86_400_000

  it('lays the returned points out as-is with the server interval', () => {
    const start = Date.UTC(2026, 10, 23)
    const trend = [0, 1, 2].map((i) => ({ timestamp: ts(start + i * DAY), count: BigInt(i * 3) }))
    const window = { start: new Date(start + 3_600_000).toISOString(), end: new Date(start + 3 * DAY).toISOString() }
    const out = trendSeries(trend, 'day', window)!
    expect(out.axis.stepMs).toBe(DAY)
    expect(out.axis.starts).toEqual([start, start + DAY, start + 2 * DAY])
    expect(out.axis.min).toBe(start)
    expect(out.axis.max).toBe(start + 3 * DAY)
    expect(out.points.map((p) => p.value)).toEqual([0, 3, 6])
  })

  it('is null without points', () => {
    expect(trendSeries([], 'hour', { start: new Date(0).toISOString(), end: new Date(1).toISOString() })).toBeNull()
  })
})

describe('issuesContextSchema', () => {
  it('falls back for links the old pages wrote', () => {
    const parsed = issuesContextSchema.parse({ range: '90d', status: 'ongoing', page: 'x' })
    expect(parsed.range).toBe('24h')
    expect(parsed.status).toBe('unresolved')
    expect(parsed.page).toBeUndefined()
  })

  it('carries only the params that mean something', () => {
    expect(contextSearch({ range: '7d', from: 'a', to: 'b', status: 'regressed', q: '', page: 1 })).toEqual({
      range: '7d',
      from: undefined,
      to: undefined,
      status: 'regressed',
      q: undefined,
      page: undefined,
    })
  })
})
