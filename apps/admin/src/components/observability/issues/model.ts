/**
 * Pure helpers for the Issues pages: URL state, status tabs, totals,
 * pagination and view states. Kept free of React so they can be tested.
 */
import { z } from 'zod'
import { IssueCategory, IssueSort, IssueStatus } from '@everstack/proto/everstack/issues/v1/issues_pb'
import { DEFAULT_RANGE, RANGE_KEYS } from '@/components/observability/metrics/time-window'

export const STATUS_TABS = ['unresolved', 'regressed', 'resolved', 'ignored', 'all'] as const
export type StatusTab = (typeof STATUS_TABS)[number]

export const DEFAULT_STATUS: StatusTab = 'unresolved'

export const STATUS_TAB_LABELS: Record<StatusTab, string> = {
  unresolved: 'Unresolved',
  regressed: 'Regressed',
  resolved: 'Resolved',
  ignored: 'Ignored',
  all: 'All',
}

/** The server's status filter per tab. Unresolved also returns regressed issues. */
export const STATUS_TAB_FILTER: Record<StatusTab, IssueStatus> = {
  unresolved: IssueStatus.UNRESOLVED,
  regressed: IssueStatus.REGRESSED,
  resolved: IssueStatus.RESOLVED,
  ignored: IssueStatus.IGNORED,
  all: IssueStatus.UNSPECIFIED,
}

export const PAGE_SIZE = 50

/**
 * List orders. "users" is the triage default: how many people an issue hurts
 * says more than how often it fires. The server's unspecified sort stays
 * "events" for the CLI, so the console always sends one.
 */
export const SORT_KEYS = ['users', 'events', 'newest', 'recent'] as const
export type SortKey = (typeof SORT_KEYS)[number]
export const DEFAULT_SORT: SortKey = 'users'

export const SORT_LABELS: Record<SortKey, string> = {
  users: 'Most users',
  events: 'Most events',
  newest: 'Newest',
  recent: 'Last seen',
}

export const SORT_TO_PROTO: Record<SortKey, IssueSort> = {
  users: IssueSort.USERS,
  events: IssueSort.EVENTS,
  newest: IssueSort.NEWEST,
  recent: IssueSort.RECENT,
}

/** Category filter values as they appear in the URL. */
export const CATEGORY_KEYS = {
  rate_limit: IssueCategory.RATE_LIMIT,
  context_length: IssueCategory.CONTEXT_LENGTH,
  provider_5xx: IssueCategory.PROVIDER_5XX,
  guardrail_block: IssueCategory.GUARDRAIL_BLOCK,
  tool_error: IssueCategory.TOOL_ERROR,
  timeout: IssueCategory.TIMEOUT,
  auth: IssueCategory.AUTH,
  parse_error: IssueCategory.PARSE_ERROR,
  other: IssueCategory.OTHER,
} as const
export type CategoryKey = keyof typeof CATEGORY_KEYS
const CATEGORY_KEY_LIST = Object.keys(CATEGORY_KEYS) as [CategoryKey, ...CategoryKey[]]

/** The summary strip's toggles: only new, or only spiking, issues. */
export const SIGNAL_KEYS = ['new', 'spiking'] as const
export type SignalKey = (typeof SIGNAL_KEYS)[number]

/** Assignee filter values besides an email. */
export const ASSIGNEE_ME = 'me'
export const ASSIGNEE_UNASSIGNED = 'unassigned'

/** A workspace label: lowercase, 1 to 40 characters, as the server checks. */
export const LABEL_PATTERN = /^[a-z0-9][a-z0-9._:-]{0,39}$/
export const MAX_LABELS = 10

/**
 * The label a typed value becomes (trimmed, lowercased), or undefined when
 * it is not a valid label.
 */
export function normalizeLabel(raw: string): string | undefined {
  const v = raw.trim().toLowerCase()
  return LABEL_PATTERN.test(v) ? v : undefined
}

/**
 * Autocomplete for the label editor: workspace labels the issue does not
 * have yet that contain the typed text, most used first (the server's
 * order), at most `limit`.
 */
export function labelSuggestions(
  workspace: readonly { label: string }[],
  current: readonly string[],
  typed: string,
  limit = 8,
): string[] {
  const q = typed.trim().toLowerCase()
  const have = new Set(current)
  return workspace
    .map((w) => w.label)
    .filter((l) => !have.has(l) && (!q || l.includes(q)))
    .slice(0, limit)
}

/**
 * Window and list filters shared by the list and the detail page, so a
 * drill-down and the way back keep the same context. `.catch` keeps old
 * links (for example ?range=90d) loading with a default instead of failing.
 */
export const issuesContextSchema = z.object({
  range: z.enum(RANGE_KEYS).optional().default(DEFAULT_RANGE).catch(DEFAULT_RANGE),
  from: z.string().optional().catch(undefined),
  to: z.string().optional().catch(undefined),
  status: z.enum(STATUS_TABS).optional().default(DEFAULT_STATUS).catch(DEFAULT_STATUS),
  q: z.string().optional().catch(undefined),
  page: z.coerce.number().int().min(1).optional().catch(undefined),
  sort: z.enum(SORT_KEYS).optional().default(DEFAULT_SORT).catch(DEFAULT_SORT),
  category: z.enum(CATEGORY_KEY_LIST).optional().catch(undefined),
  provider: z.string().optional().catch(undefined),
  env: z.string().optional().catch(undefined),
  /** "me", "unassigned" or an email. */
  assignee: z.string().optional().catch(undefined),
  signal: z.enum(SIGNAL_KEYS).optional().catch(undefined),
  /** One workspace label; a value that is not a valid label is dropped. */
  label: z
    .string()
    .transform((v) => v.trim().toLowerCase())
    .pipe(z.string().regex(LABEL_PATTERN))
    .optional()
    .catch(undefined),
})

export type IssuesContext = z.infer<typeof issuesContextSchema>

/**
 * The list route's own search: the shared context plus the issue open beside
 * the list (its fingerprint). Kept out of the shared schema so the full-page
 * issue route never reads it, and `contextSearch` never carries it there.
 */
export const issuesListSchema = issuesContextSchema.extend({
  issue: z.string().optional().catch(undefined),
})

export type IssuesListSearch = z.infer<typeof issuesListSchema>

/** The search params that carry list context to another Issues page. */
export function contextSearch(s: IssuesContext): IssuesContext {
  return {
    range: s.range,
    from: s.range === 'custom' ? s.from : undefined,
    to: s.range === 'custom' ? s.to : undefined,
    status: s.status,
    q: s.q || undefined,
    page: s.page && s.page > 1 ? s.page : undefined,
    sort: s.sort,
    category: s.category,
    provider: s.provider || undefined,
    env: s.env || undefined,
    assignee: s.assignee || undefined,
    signal: s.signal,
    label: s.label || undefined,
  }
}

/** True when anything besides the window and the status tab narrows the list. */
export function hasListFilters(s: Pick<IssuesContext, 'q' | 'category' | 'provider' | 'env' | 'assignee' | 'signal' | 'label'>): boolean {
  return !!(s.q || s.category || s.provider || s.env || s.assignee || s.signal || s.label)
}

/** The filters cleared by "Clear filters": everything but window, status and sort. */
export const CLEARED_FILTERS = {
  q: undefined,
  category: undefined,
  provider: undefined,
  env: undefined,
  assignee: undefined,
  signal: undefined,
  label: undefined,
} satisfies Partial<IssuesContext>

/**
 * The assignee the server filters on. "me" is resolved here, since the
 * server has no email for the caller; without a known email it filters on
 * nothing rather than on the literal "me".
 */
export function assigneeFilter(assignee: string | undefined, myEmail: string | undefined): string {
  if (!assignee) return ''
  if (assignee === ASSIGNEE_ME) return myEmail ?? ''
  return assignee
}

export type Change =
  | { kind: 'none' }
  | { kind: 'from-zero' }
  | { kind: 'up' | 'down'; pct: number }
  | { kind: 'flat' }

/**
 * Change against the previous window of equal length. Nothing to show when
 * the previous window is cut by the retention (the server says so), or for a
 * new issue, which had no previous window.
 */
export function changeVsPrevious(
  count: bigint | number,
  previous: bigint | number,
  previousComplete: boolean,
  isNew: boolean,
): Change {
  if (!previousComplete || isNew) return { kind: 'none' }
  const c = Number(count)
  const p = Number(previous)
  if (p === 0) return c > 0 ? { kind: 'from-zero' } : { kind: 'none' }
  const pct = Math.round(((c - p) / p) * 100)
  if (pct === 0) return { kind: 'flat' }
  return { kind: pct > 0 ? 'up' : 'down', pct: Math.abs(pct) }
}

/**
 * The impact line's comparison with the previous window: the figure that
 * moved (drawn apart, red while spiking) and the words around it. `period`
 * is the window in short form ("24h"), or "window" for a custom range.
 */
export function impactComparison(
  change: Change,
  period: string,
  o: { isNew: boolean; previousComplete: boolean },
): { delta: string; text: string } {
  switch (change.kind) {
    case 'none':
      if (o.isNew) return { delta: '', text: 'nothing to compare yet' }
      if (!o.previousComplete) return { delta: '', text: 'the previous window is past the 30 days kept' }
      return { delta: '', text: '' }
    case 'from-zero':
      return { delta: '', text: `up from none in the previous ${period}` }
    case 'flat':
      return { delta: '', text: `the same as the previous ${period}` }
    default:
      return { delta: changeLabel(change), text: `on the previous ${period}` }
  }
}

/**
 * Sums a series into at most `max` equal groups, oldest first, for the small
 * trend beside the impact line. The server picks the trend's bucket from the
 * window (up to a few hundred points), which is more than the bars can show.
 */
export function rebucket(values: readonly number[], max = 24): number[] {
  if (values.length <= max) return [...values]
  const out = new Array<number>(max).fill(0)
  values.forEach((v, i) => {
    const slot = Math.min(max - 1, Math.floor((i * max) / values.length))
    out[slot] = (out[slot] ?? 0) + v
  })
  return out
}

/** Short text for a change: "+240%", "-35%", "3.2x", "up from 0". */
export function changeLabel(change: Change): string {
  switch (change.kind) {
    case 'none':
      return ''
    case 'from-zero':
      return 'up from 0'
    case 'flat':
      return 'no change'
    case 'up':
      // Past +900% a multiple reads better than a long percentage.
      return change.pct >= 900 ? `${formatMultiple(1 + change.pct / 100)}x` : `+${change.pct}%`
    case 'down':
      return `-${change.pct}%`
  }
}

function formatMultiple(n: number): string {
  return n >= 100 ? Math.round(n).toLocaleString('en-US') : n.toFixed(n >= 10 ? 0 : 1)
}

export type Signal = 'new' | 'regressed' | 'spiking'

/** The badges an issue row carries, in the summary strip's order. */
export function issueSignals(issue: { isNew: boolean; isSpiking: boolean; status: IssueStatus }): Signal[] {
  const out: Signal[] = []
  if (issue.isNew) out.push('new')
  if (issue.status === IssueStatus.REGRESSED) out.push('regressed')
  if (issue.isSpiking) out.push('spiking')
  return out
}

/**
 * The one number a list row shows: what the list is ordered by. Users for
 * the users order; events for every other order (newest and last seen are
 * times, and the row's context line already carries them). Null when users
 * could not be counted.
 */
export function rowNumber(
  issue: { users: bigint | number; count: bigint | number },
  sort: SortKey,
  usersUnavailable: boolean,
): { value: number | null; unit: 'users' | 'events' } {
  if (sort === 'users') return { value: usersUnavailable ? null : Number(issue.users), unit: 'users' }
  return { value: Number(issue.count), unit: 'events' }
}

/**
 * A time in the list's short form: "now", "2m ago", "19h ago", "6d ago".
 * The list's context line is one line in a narrow column, so it cannot
 * afford "19 hours ago". Empty when there is no time.
 */
export function shortAgo(ms: number | null | undefined, now = Date.now()): string {
  if (!ms || ms <= 0) return ''
  const s = Math.max(0, Math.floor((now - ms) / 1000))
  if (s < 60) return 'now'
  if (s < 3600) return `${Math.floor(s / 60)}m ago`
  if (s < 86_400) return `${Math.floor(s / 3600)}h ago`
  return `${Math.floor(s / 86_400)}d ago`
}

/** What the sort control calls each order, short enough to head the number column. */
export const SORT_SHORT_LABELS: Record<SortKey, string> = {
  users: 'Users',
  events: 'Events',
  newest: 'Newest',
  recent: 'Last seen',
}

export type StatusCounts = {
  unresolved: number
  regressed: number
  resolved: number
  ignored: number
}

/**
 * The badge for a status tab. The server's buckets are exclusive, but the
 * Unresolved tab lists regressed issues too (they are open again), so its
 * badge is the sum; otherwise the badge disagrees with the rows under it.
 */
export function statusTabCount(counts: StatusCounts | undefined, tab: StatusTab): number {
  if (!counts) return 0
  switch (tab) {
    case 'unresolved':
      return counts.unresolved + counts.regressed
    case 'regressed':
      return counts.regressed
    case 'resolved':
      return counts.resolved
    case 'ignored':
      return counts.ignored
    case 'all':
      return counts.unresolved + counts.regressed + counts.resolved + counts.ignored
  }
}

/** A total or count, with "+" when the server stopped counting (a lower bound). */
export function formatTotal(n: number, truncated: boolean): string {
  return `${Math.max(0, n).toLocaleString('en-US')}${truncated ? '+' : ''}`
}

export type PageInfo = {
  page: number
  pageCount: number
  /** 1-based index of the first row shown; 0 when there are none. */
  first: number
  /** 1-based index of the last row shown. */
  last: number
  offset: number
  hasPrev: boolean
  hasNext: boolean
}

/** Page math from the filtered total, clamping a page past the end. */
export function pageInfo(total: number, requestedPage: number | undefined, pageSize = PAGE_SIZE): PageInfo {
  const safeTotal = Math.max(0, total)
  const pageCount = Math.max(1, Math.ceil(safeTotal / pageSize))
  const page = Math.min(Math.max(1, Math.floor(requestedPage ?? 1)), pageCount)
  const offset = (page - 1) * pageSize
  const first = safeTotal === 0 ? 0 : offset + 1
  const last = Math.min(safeTotal, offset + pageSize)
  return { page, pageCount, first, last, offset, hasPrev: page > 1, hasNext: page < pageCount }
}

export type ListView = 'loading' | 'error' | 'no-issues' | 'no-matches' | 'ready'

/**
 * Which state the list shows. Data wins over a background error or refetch,
 * as on the Metrics page, so a failed live refresh does not blank the rows.
 * "No issues" means the window itself is empty; "no matches" means a status
 * tab, search or filter hid issues that exist (or may exist).
 */
export function listView(q: {
  isPending: boolean
  isError: boolean
  /** True while `data` is the previous request's answer, shown as a placeholder. */
  isPlaceholderData?: boolean
  data?: { issues: readonly unknown[]; statusCounts?: StatusCounts }
  query?: string
  /** Any filter besides the status tab (hasListFilters). */
  filtered?: boolean
}): ListView {
  if (q.data) {
    if (q.data.issues.length > 0) return 'ready'
    // An empty placeholder answered other filters; it says nothing about these.
    if (q.isPlaceholderData) return 'loading'
    // Status counts apply every filter but the status tab, so with filters
    // set an empty count does not mean an empty window.
    const inWindow = statusTabCount(q.data.statusCounts, 'all')
    return inWindow === 0 && !q.query && !q.filtered ? 'no-issues' : 'no-matches'
  }
  if (q.isError) return 'error'
  return 'loading'
}

const MINUTE = 60_000
const HOUR = 60 * MINUTE
const DAY = 24 * HOUR

/** Bucket size of the detail trend, from the interval the server used. */
export function intervalMs(interval: string | undefined): number {
  switch (interval) {
    case 'minute':
      return MINUTE
    case 'day':
      return DAY
    default:
      return HOUR
  }
}

export type DetailView = 'loading' | 'error' | 'unknown' | 'ready'

/**
 * GetIssue never answers "not found": an unknown fingerprint comes back as an
 * unresolved issue with no title, no events and no stored state. Such an
 * issue must not offer triage, since an update would store a row with no
 * title. An issue with a title but no events in the window is still real.
 */
export function detailView(q: {
  isPending: boolean
  isError: boolean
  data?: { issue?: { title: string; signature: string; count: bigint | number } }
}): DetailView {
  if (q.data) {
    const iss = q.data.issue
    if (!iss || (!iss.title && !iss.signature && Number(iss.count) === 0)) return 'unknown'
    return 'ready'
  }
  if (q.isError) return 'error'
  return 'loading'
}

/** The triage buttons an issue in this status offers. */
export function triageActions(status: IssueStatus): Array<'resolve' | 'ignore' | 'reopen' | 'unignore'> {
  switch (status) {
    case IssueStatus.RESOLVED:
      return ['reopen']
    case IssueStatus.IGNORED:
      return ['unignore']
    default:
      return ['resolve', 'ignore']
  }
}

/**
 * The "where it happens" line for a row without a provider, or '' to hide
 * it: hidden when the title already leads with that span name ("sandbox.exec.sh
 * failed", "tool.search: TimeoutError"), since it would only repeat it. The
 * name must end at a word boundary, so "sandbox.exec.sh" still shows under
 * "sandbox.exec.shell failed".
 */
export function whereLine(title: string, where: string | undefined): string {
  const w = (where ?? '').trim()
  if (!w) return ''
  const t = title.trim().toLowerCase()
  const lw = w.toLowerCase()
  if (t.startsWith(lw)) {
    const next = t.charAt(lw.length)
    if (next === '' || next === ' ' || next === ':' || next === '(') return ''
  }
  return w
}

/**
 * Where an arrow, Home or End key moves a tab list's selection, wrapping at
 * the ends; null for any other key.
 */
export function tabKeyTarget(key: string, index: number, count: number): number | null {
  if (count <= 0) return null
  switch (key) {
    case 'ArrowRight':
      return (index + 1) % count
    case 'ArrowLeft':
      return (Math.max(index, 0) - 1 + count) % count
    case 'Home':
      return 0
    case 'End':
      return count - 1
    default:
      return null
  }
}
