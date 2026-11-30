/**
 * Pure helpers for the Issues pages: URL state, status tabs, totals,
 * pagination and view states. Kept free of React so they can be tested.
 */
import { z } from 'zod'
import { IssueStatus } from '@everstack/proto/everstack/issues/v1/issues_pb'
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
})

export type IssuesContext = z.infer<typeof issuesContextSchema>

/** The search params that carry list context to another Issues page. */
export function contextSearch(s: IssuesContext): IssuesContext {
  return {
    range: s.range,
    from: s.range === 'custom' ? s.from : undefined,
    to: s.range === 'custom' ? s.to : undefined,
    status: s.status,
    q: s.q || undefined,
    page: s.page && s.page > 1 ? s.page : undefined,
  }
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
 * tab or search hid issues that exist.
 */
export function listView(q: {
  isPending: boolean
  isError: boolean
  /** True while `data` is the previous request's answer, shown as a placeholder. */
  isPlaceholderData?: boolean
  data?: { issues: readonly unknown[]; statusCounts?: StatusCounts }
  query?: string
}): ListView {
  if (q.data) {
    if (q.data.issues.length > 0) return 'ready'
    // An empty placeholder answered other filters; it says nothing about these.
    if (q.isPlaceholderData) return 'loading'
    const inWindow = statusTabCount(q.data.statusCounts, 'all')
    return inWindow === 0 && !q.query ? 'no-issues' : 'no-matches'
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

export type TrendAxis = {
  starts: number[]
  stepMs: number
  min: number
  max: number
  windowMs: number
}

type TrendPointLike = { timestamp?: { seconds?: bigint | number; nanos?: number }; count: bigint | number }

/**
 * The detail trend as drawn: the server already zero-fills it across the
 * window in the bucket it chose, so the points are laid out as returned and
 * never re-bucketed. The axis runs from the first bucket to the window end.
 */
export function trendSeries(
  trend: readonly TrendPointLike[],
  interval: string | undefined,
  window: { start: string; end: string },
): { axis: TrendAxis; points: Array<{ timestamp: number; value: number }> } | null {
  const points = trend
    .map((p) => {
      const ts = p.timestamp
      if (!ts || ts.seconds === undefined) return null
      const ms = Number(ts.seconds) * 1000 + Math.floor((ts.nanos ?? 0) / 1_000_000)
      return Number.isFinite(ms) ? { timestamp: ms, value: Number(p.count) } : null
    })
    .filter((p): p is { timestamp: number; value: number } => p !== null)
  if (points.length === 0) return null
  const start = Date.parse(window.start)
  const end = Date.parse(window.end)
  const starts = points.map((p) => p.timestamp)
  return {
    axis: {
      starts,
      stepMs: intervalMs(interval),
      min: starts[0]!,
      max: Math.max(end, starts[starts.length - 1]!),
      windowMs: Math.max(0, end - start),
    },
    points,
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
