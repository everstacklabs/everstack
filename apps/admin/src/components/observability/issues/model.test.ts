import { describe, expect, it } from 'vitest'
import { IssueStatus } from '@everstack/proto/everstack/issues/v1/issues_pb'
import {
  assigneeFilter,
  changeLabel,
  changeVsPrevious,
  hasListFilters,
  labelSuggestions,
  normalizeLabel,
  issueSignals,
  contextSearch,
  detailView,
  formatTotal,
  issuesContextSchema,
  issuesListSchema,
  impactComparison,
  rebucket,
  rowNumber,
  shortAgo,
  listView,
  pageInfo,
  statusTabCount,
  triageActions,
  whereLine,
  tabKeyTarget,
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

  it('treats empty counts under a filter as no matches, not an empty window', () => {
    // Status counts apply the filters, so they can be all zero while the
    // window has issues.
    expect(listView({ isPending: false, isError: false, data: { issues: [], statusCounts: zero }, filtered: true })).toBe('no-matches')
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

describe('issuesContextSchema', () => {
  it('falls back for links the old pages wrote', () => {
    const parsed = issuesContextSchema.parse({ range: '90d', status: 'ongoing', page: 'x' })
    expect(parsed.range).toBe('24h')
    expect(parsed.status).toBe('unresolved')
    expect(parsed.page).toBeUndefined()
  })

  it('carries only the params that mean something', () => {
    expect(
      contextSearch({ range: '7d', from: 'a', to: 'b', status: 'regressed', q: '', page: 1, sort: 'users', provider: '', env: 'prod' }),
    ).toEqual({
      range: '7d',
      from: undefined,
      to: undefined,
      status: 'regressed',
      q: undefined,
      page: undefined,
      sort: 'users',
      category: undefined,
      provider: undefined,
      env: 'prod',
      assignee: undefined,
      signal: undefined,
      label: undefined,
    })
  })

  it('keeps a valid label, lowercased, and drops an invalid one', () => {
    expect(issuesContextSchema.parse({ label: ' Checkout ' }).label).toBe('checkout')
    expect(issuesContextSchema.parse({ label: 'has space' }).label).toBeUndefined()
    expect(issuesContextSchema.parse({ label: 'x'.repeat(41) }).label).toBeUndefined()
    expect(contextSearch(issuesContextSchema.parse({ label: 'p1' })).label).toBe('p1')
  })

  it('defaults to the users order and drops unknown filter values', () => {
    const parsed = issuesContextSchema.parse({ sort: 'loudest', category: 'nope', signal: 'quiet' })
    expect(parsed.sort).toBe('users')
    expect(parsed.category).toBeUndefined()
    expect(parsed.signal).toBeUndefined()
    expect(issuesContextSchema.parse({ category: 'rate_limit', signal: 'spiking' })).toMatchObject({
      category: 'rate_limit',
      signal: 'spiking',
    })
  })
})

describe('hasListFilters', () => {
  it('counts search, dimensions and signal toggles, not the status tab', () => {
    expect(hasListFilters({})).toBe(false)
    expect(hasListFilters({ q: 'x' })).toBe(true)
    expect(hasListFilters({ provider: 'openai' })).toBe(true)
    expect(hasListFilters({ signal: 'new' })).toBe(true)
    expect(hasListFilters({ label: 'p1' })).toBe(true)
  })
})

describe('labels', () => {
  it('normalizes typed labels like the server', () => {
    expect(normalizeLabel('  Team:Payments ')).toBe('team:payments')
    expect(normalizeLabel('-lead')).toBeUndefined()
    expect(normalizeLabel('')).toBeUndefined()
    expect(normalizeLabel('a b')).toBeUndefined()
  })

  it('suggests workspace labels the issue lacks, matching the text, in use order', () => {
    const ws = [{ label: 'p1' }, { label: 'checkout' }, { label: 'p2' }, { label: 'payments' }]
    expect(labelSuggestions(ws, ['p1'], '')).toEqual(['checkout', 'p2', 'payments'])
    expect(labelSuggestions(ws, [], 'P')).toEqual(['p1', 'p2', 'payments'])
    expect(labelSuggestions(ws, [], 'pay', 1)).toEqual(['payments'])
  })
})

describe('assigneeFilter', () => {
  it('resolves "me" in the console, since the server has no email for the caller', () => {
    expect(assigneeFilter('me', 'a@example.com')).toBe('a@example.com')
    expect(assigneeFilter('me', undefined)).toBe('')
    expect(assigneeFilter('unassigned', 'a@example.com')).toBe('unassigned')
    expect(assigneeFilter('b@example.com', undefined)).toBe('b@example.com')
    expect(assigneeFilter(undefined, 'a@example.com')).toBe('')
  })
})

describe('changeVsPrevious', () => {
  it('compares against the previous window', () => {
    expect(changeLabel(changeVsPrevious(34n, 10n, true, false))).toBe('+240%')
    expect(changeLabel(changeVsPrevious(13, 20, true, false))).toBe('-35%')
    expect(changeLabel(changeVsPrevious(5, 5, true, false))).toBe('no change')
    expect(changeLabel(changeVsPrevious(320, 10, true, false))).toBe('32x')
    expect(changeLabel(changeVsPrevious(12, 0, true, false))).toBe('up from 0')
  })

  it('shows nothing without a full previous window, or for a new issue', () => {
    // The 30-day window: the previous one is older than retention, so 0
    // previous events would otherwise read as "up from 0" on every row.
    expect(changeVsPrevious(12, 0, false, false)).toEqual({ kind: 'none' })
    expect(changeVsPrevious(12, 0, true, true)).toEqual({ kind: 'none' })
    expect(changeVsPrevious(0, 0, true, false)).toEqual({ kind: 'none' })
  })
})

describe('issueSignals', () => {
  it('orders the badges as the summary strip does', () => {
    expect(issueSignals({ isNew: true, isSpiking: true, status: IssueStatus.UNRESOLVED })).toEqual(['new', 'spiking'])
    expect(issueSignals({ isNew: false, isSpiking: true, status: IssueStatus.REGRESSED })).toEqual(['regressed', 'spiking'])
    expect(issueSignals({ isNew: false, isSpiking: false, status: IssueStatus.RESOLVED })).toEqual([])
  })
})

describe('whereLine', () => {
  it('hides the span name when the title already leads with it', () => {
    expect(whereLine('sandbox.exec.sh failed', 'sandbox.exec.sh')).toBe('')
    expect(whereLine('tool.search: TimeoutError', 'tool.search')).toBe('')
    expect(whereLine('http.fetch failed (HTTP 502)', 'HTTP.fetch')).toBe('')
    expect(whereLine('checkout', 'checkout')).toBe('')
  })

  it('shows it when the title says something else', () => {
    expect(whereLine("tool 'search_docs' failed: dial tcp", 'agent.tool.search_docs')).toBe('agent.tool.search_docs')
    expect(whereLine('card declined', 'checkout')).toBe('checkout')
    // A longer name that merely starts the same is a different span.
    expect(whereLine('sandbox.exec.shell failed', 'sandbox.exec.sh')).toBe('sandbox.exec.sh')
  })

  it('is empty without a span name', () => {
    expect(whereLine('card declined', '')).toBe('')
    expect(whereLine('card declined', undefined)).toBe('')
  })
})

describe('issuesListSchema', () => {
  it('reads the open issue on the list route only', () => {
    expect(issuesListSchema.parse({ issue: '4d6a36d7763d6557' }).issue).toBe('4d6a36d7763d6557')
    expect(issuesListSchema.parse({}).issue).toBeUndefined()
    expect('issue' in issuesContextSchema.parse({ issue: '4d6a36d7763d6557' })).toBe(false)
  })

  it('never carries the open issue into another Issues page', () => {
    const search = issuesListSchema.parse({ issue: '4d6a36d7763d6557', status: 'resolved', q: 'timeout', range: '7d' })
    const carried = contextSearch(search)
    expect('issue' in carried).toBe(false)
    expect(carried).toMatchObject({ status: 'resolved', q: 'timeout', range: '7d' })
  })
})

describe('rowNumber', () => {
  const issue = { users: 612n, count: 8300n }
  it('shows what the list is ordered by', () => {
    expect(rowNumber(issue, 'users', false)).toEqual({ value: 612, unit: 'users' })
    expect(rowNumber(issue, 'events', false)).toEqual({ value: 8300, unit: 'events' })
    expect(rowNumber(issue, 'newest', false)).toEqual({ value: 8300, unit: 'events' })
    expect(rowNumber(issue, 'recent', false)).toEqual({ value: 8300, unit: 'events' })
  })

  it('has no users figure when users could not be counted', () => {
    expect(rowNumber(issue, 'users', true)).toEqual({ value: null, unit: 'users' })
  })
})

describe('impactComparison', () => {
  const known = { isNew: false, previousComplete: true }
  it('draws the figure apart from the words', () => {
    expect(impactComparison({ kind: 'up', pct: 340 }, '24h', known)).toEqual({ delta: '+340%', text: 'on the previous 24h' })
    expect(impactComparison({ kind: 'down', pct: 35 }, '7d', known)).toEqual({ delta: '-35%', text: 'on the previous 7d' })
  })

  it('says why there is nothing to compare', () => {
    expect(impactComparison({ kind: 'none' }, '24h', { isNew: true, previousComplete: true }).text).toBe('nothing to compare yet')
    expect(impactComparison({ kind: 'none' }, '30d', { isNew: false, previousComplete: false }).text).toContain('30 days')
    expect(impactComparison({ kind: 'none' }, '24h', known)).toEqual({ delta: '', text: '' })
  })

  it('words a flat window and a rise from nothing', () => {
    expect(impactComparison({ kind: 'flat' }, '24h', known).text).toBe('the same as the previous 24h')
    expect(impactComparison({ kind: 'from-zero' }, 'window', known).text).toBe('up from none in the previous window')
  })
})

describe('rebucket', () => {
  it('leaves a short series alone', () => {
    expect(rebucket([0, 1, 0], 24)).toEqual([0, 1, 0])
  })

  it('sums a long series into equal groups, keeping the total', () => {
    const series = Array.from({ length: 168 }, (_, i) => (i === 167 ? 5 : 1))
    const out = rebucket(series, 24)
    expect(out).toHaveLength(24)
    expect(out.reduce((a, b) => a + b, 0)).toBe(172)
    expect(out[0]).toBe(7)
    expect(out[23]).toBe(11)
  })
})

describe('shortAgo', () => {
  const now = Date.UTC(2026, 11, 5, 12, 0, 0)
  it('keeps a time to a few characters', () => {
    expect(shortAgo(now - 20_000, now)).toBe('now')
    expect(shortAgo(now - 2 * 60_000, now)).toBe('2m ago')
    expect(shortAgo(now - 19 * 3_600_000, now)).toBe('19h ago')
    expect(shortAgo(now - 6 * 86_400_000, now)).toBe('6d ago')
  })

  it('is empty without a time and never negative for a clock ahead', () => {
    expect(shortAgo(null, now)).toBe('')
    expect(shortAgo(0, now)).toBe('')
    expect(shortAgo(now + 5_000, now)).toBe('now')
  })
})

describe('tabKeyTarget', () => {
  it('moves with the arrows and wraps at the ends', () => {
    expect(tabKeyTarget('ArrowRight', 0, 5)).toBe(1)
    expect(tabKeyTarget('ArrowRight', 4, 5)).toBe(0)
    expect(tabKeyTarget('ArrowLeft', 0, 5)).toBe(4)
    expect(tabKeyTarget('ArrowLeft', 3, 5)).toBe(2)
  })

  it('jumps with Home and End, and ignores other keys', () => {
    expect(tabKeyTarget('Home', 3, 5)).toBe(0)
    expect(tabKeyTarget('End', 1, 5)).toBe(4)
    expect(tabKeyTarget('j', 1, 5)).toBeNull()
    expect(tabKeyTarget('ArrowDown', 1, 5)).toBeNull()
    expect(tabKeyTarget('ArrowRight', 0, 0)).toBeNull()
  })

  it('starts from the first tab when none is selected', () => {
    expect(tabKeyTarget('ArrowRight', -1, 3)).toBe(0)
    expect(tabKeyTarget('ArrowLeft', -1, 3)).toBe(2)
  })
})
