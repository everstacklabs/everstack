import { isSpanError, isSpanOk } from '@/utils/span-status'
import { useMemo, useState, type ReactNode } from 'react'
import { createFileRoute, Link, useNavigate } from '@tanstack/react-router'
import dayjs from 'dayjs'
import relativeTime from 'dayjs/plugin/relativeTime'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { toast } from '@everstack/ui/components'
import { ChevronRight, ChevronDown, Copy } from 'lucide-react'
import { copyToClipboard } from '@everstack/utils/functions/clipboard'
import { useIssue, useUpdateIssueStatus } from '@/hooks/observability/use-issues'
import { useSession } from '@/hooks/auth/use-auth'
import { IssueCategoryBadge, IssueSignalBadge, IssueStatusBadge } from '@/components/observability/issue-status-badge'
import { ProviderDisplay } from '@/components/providers/provider-icon'
import { formatCount, formatLatency, formatPercent } from '@/components/observability/metrics/format'
import { timestampToMillis } from '@/components/observability/metrics/buckets'
import { RANGE_PRESETS } from '@/components/observability/metrics/time-window'
import { WidgetTitle, widgetState } from '@/components/observability/metrics/time-chart'
import { IssuesRangeControls } from '@/components/observability/issues/issues-toolbar'
import { IssuesErrorState, IssuesPageState } from '@/components/observability/issues/issue-states'
import { IssueTrendChart } from '@/components/observability/issues/issue-trend-chart'
import { useIssuesWindow } from '@/components/observability/issues/use-issues-window'
import {
  changeLabel,
  changeVsPrevious,
  contextSearch,
  detailView,
  issuesContextSchema,
  type IssuesContext,
} from '@/components/observability/issues/model'
import { IssueStatus } from '@everstack/proto/everstack/issues/v1/issues_pb'
import type { EventDetail, SpanCrumb, TagDistribution, IssueActivity } from '@everstack/proto/everstack/issues/v1/issues_pb'

dayjs.extend(relativeTime)

const { Button, Tooltip, TooltipProvider } = ui

// The detail page takes the list's search params as-is, so the window and
// filters survive list -> detail -> back, and drill-downs to traces.
export const Route = createFileRoute('/observability/issues_/$issueId')({
  component: IssueDetailPage,
  validateSearch: issuesContextSchema,
})

const INTERVAL_LABEL: Record<string, string> = {
  minute: 'Per minute',
  hour: 'Hourly',
  day: 'Daily (UTC)',
}

const INTERVAL_BUCKETS: Record<string, string> = {
  minute: 'one-minute buckets',
  hour: 'hourly buckets',
  day: 'daily buckets (UTC days)',
}

function rangeLabel(range: string): string {
  const preset = RANGE_PRESETS.find((p) => p.key === range)
  return preset ? `the last ${preset.label}` : 'this window'
}

function relative(ms: number | null): string {
  return ms && ms > 0 ? dayjs(ms).fromNow() : '-'
}

function absolute(ms: number | null): string | undefined {
  return ms && ms > 0 ? dayjs(ms).format('MMM D, YYYY HH:mm:ss') : undefined
}

// ─── Primitives ──────────────────────────────────────────────────────

function Section({
  id,
  icon,
  title,
  right,
  children,
  defaultOpen = true,
}: {
  id?: string
  icon: string
  title: string
  right?: ReactNode
  children: ReactNode
  defaultOpen?: boolean
}) {
  const [open, setOpen] = useState(defaultOpen)
  return (
    <div id={id} className="scroll-mt-3 overflow-hidden rounded border border-brand-main-700 bg-brand-main-900/40">
      <button
        type="button"
        onClick={() => setOpen((o) => !o)}
        aria-expanded={open}
        className="flex w-full items-center gap-2 border-b border-brand-main-800 px-3 py-2 text-left"
      >
        {open ? (
          <ChevronDown className="size-3.5 text-white/30 light:text-black/30" />
        ) : (
          <ChevronRight className="size-3.5 text-white/30 light:text-black/30" />
        )}
        <Iconify.Icon icon={icon} className="size-3.5 text-white/40 light:text-black/40" />
        <span className="text-xs font-medium text-white/80 light:text-black/80">{title}</span>
        {right && <div className="ml-auto">{right}</div>}
      </button>
      {open && children}
    </div>
  )
}

function KV({ label, value, mono }: { label: string; value: ReactNode; mono?: boolean }) {
  return (
    <div className="grid grid-cols-[128px_1fr] items-start gap-3 border-b border-brand-main-800/50 px-3 py-1.5 last:border-0">
      <span className="truncate text-[11px] text-white/40 light:text-black/40">{label}</span>
      <span className={`min-w-0 break-all text-[11px] text-white/80 light:text-black/80 ${mono ? 'font-mono' : ''}`}>{value}</span>
    </div>
  )
}

function SideRow({ label, value, title }: { label: string; value: ReactNode; title?: string }) {
  return (
    <div className="flex items-start justify-between gap-3 border-b border-brand-main-800/50 py-1.5 text-[11px] last:border-0">
      <span className="shrink-0 text-white/40 light:text-black/40">{label}</span>
      <span className="min-w-0 text-right font-medium text-white/80 light:text-black/80" title={title}>
        {value}
      </span>
    </div>
  )
}

function Stat({ label, value, hint, sub, subTone }: { label: string; value: number; hint: string; sub?: string; subTone?: string }) {
  return (
    <div className="text-right" title={hint}>
      <div className="text-[11px] uppercase text-white/45 light:text-black/45">{label}</div>
      <div className="mt-0.5 font-mono text-xl font-semibold text-white light:text-brand-main-50">{formatCount(value)}</div>
      {sub && <div className={`mt-0.5 font-mono text-[10px] ${subTone ?? 'text-white/40 light:text-black/40'}`}>{sub}</div>}
    </div>
  )
}

function Card({ title, info, right, children }: { title: string; info?: string; right?: ReactNode; children: ReactNode }) {
  return (
    <div className="rounded border border-brand-main-700 bg-brand-main-900/40 p-3">
      <div className="mb-2 flex items-center justify-between gap-2">
        <WidgetTitle title={title} info={info} />
        {right}
      </div>
      {children}
    </div>
  )
}

// ─── Tags ────────────────────────────────────────────────────────────

const TAG_LABEL: Record<string, string> = {
  'llm.provider': 'Provider',
  'llm.model': 'Model',
  'http.status_code': 'Status code',
  'error.type': 'Error type',
  'http.method': 'Method',
}

function share(count: bigint | number, total: bigint | number): number {
  const t = Number(total)
  return t > 0 ? Number(count) / t : 0
}

function TagBar({ label, ratio, count }: { label: string; ratio: number; count?: string }) {
  return (
    <div className="flex items-center gap-2">
      <div className="relative h-4 min-w-0 flex-1 overflow-hidden rounded bg-brand-main-800/60">
        <div className="absolute inset-y-0 left-0 rounded bg-white/15 light:bg-black/15" style={{ width: `${ratio * 100}%` }} />
        <span className="absolute inset-0 flex items-center truncate px-1.5 text-[11px] text-white/75 light:text-black/75">{label}</span>
      </div>
      <span className="w-12 shrink-0 text-right font-mono text-[11px] text-white/45 light:text-black/45">
        {count ?? formatPercent(ratio)}
      </span>
    </div>
  )
}

function TagSummary({ tags }: { tags: TagDistribution[] }) {
  if (!tags.length) return <div className="text-[11px] text-white/35 light:text-black/35">No tags on these events.</div>
  return (
    <div className="space-y-2">
      {tags.map((t) => {
        const top = t.values[0]
        return (
          <div key={t.key} className="grid grid-cols-[84px_1fr] items-center gap-2">
            <Tooltip content={t.key} side="left">
              <span className="truncate text-[11px] text-white/45 light:text-black/45">{TAG_LABEL[t.key] ?? t.key}</span>
            </Tooltip>
            <TagBar label={top?.value ?? '-'} ratio={top ? share(top.count, t.total) : 0} />
          </div>
        )
      })}
    </div>
  )
}

// ─── Breadcrumbs and trace preview ───────────────────────────────────

function crumbState(c: SpanCrumb): 'error' | 'ok' | 'unset' {
  if (isSpanError(c.statusCode)) return 'error'
  if (isSpanOk(c.statusCode)) return 'ok'
  return 'unset'
}

function Breadcrumbs({ crumbs }: { crumbs: SpanCrumb[] }) {
  if (!crumbs.length) return <div className="px-3 py-2 text-[11px] text-white/35 light:text-black/35">No spans recorded for this event.</div>
  return (
    <div className="divide-y divide-brand-main-800/50">
      {crumbs.map((c, i) => {
        const state = crumbState(c)
        const ms = timestampToMillis(c.timestamp)
        return (
          <div key={`${c.spanId}-${i}`} className="flex items-start gap-2.5 px-3 py-2">
            <Iconify.Icon
              icon={state === 'error' ? 'lucide:circle-x' : state === 'ok' ? 'lucide:circle-check' : 'lucide:circle-dot'}
              className={`mt-0.5 size-3.5 shrink-0 ${state === 'error' ? 'text-danger' : state === 'ok' ? 'text-success' : 'text-white/30 light:text-black/30'}`}
            />
            <div className="min-w-0 flex-1">
              <div className="flex items-center gap-2">
                <span className="truncate font-mono text-[11px] text-white/80 light:text-black/80">{c.name}</span>
                {state === 'error' && (
                  <span className="rounded border border-danger-border bg-danger-surface px-1 text-[10px] text-danger">Error</span>
                )}
              </div>
              {c.statusMessage && <div className="mt-0.5 truncate text-[11px] text-white/45 light:text-black/45">{c.statusMessage}</div>}
            </div>
            <div className="shrink-0 text-right">
              {c.durationMs > 0 && <div className="font-mono text-[11px] text-white/50 light:text-black/50">{formatLatency(c.durationMs)}</div>}
              <div className="font-mono text-[10px] text-white/30 light:text-black/30">{ms ? dayjs(ms).format('HH:mm:ss.SSS') : ''}</div>
            </div>
          </div>
        )
      })}
    </div>
  )
}

function TracePreview({ crumbs, onOpen }: { crumbs: SpanCrumb[]; onOpen?: () => void }) {
  const rows = useMemo(() => {
    const spans = crumbs
      .map((c) => ({
        name: c.name,
        start: timestampToMillis(c.timestamp) ?? 0,
        dur: Math.max(c.durationMs, 0.5),
        err: crumbState(c) === 'error',
      }))
      .filter((s) => s.start > 0)
    if (!spans.length) return []
    const t0 = Math.min(...spans.map((s) => s.start))
    const t1 = Math.max(...spans.map((s) => s.start + s.dur))
    const total = Math.max(t1 - t0, 1)
    return spans.map((s) => ({ ...s, left: ((s.start - t0) / total) * 100, width: Math.max((s.dur / total) * 100, 1.5) }))
  }, [crumbs])

  if (!rows.length) return <div className="px-3 py-2 text-[11px] text-white/35 light:text-black/35">No spans recorded for this event.</div>
  return (
    <div className="space-y-1 px-3 py-2.5">
      {rows.map((r, i) => (
        <div key={i} className="grid grid-cols-[170px_1fr_56px] items-center gap-2">
          <span className="truncate font-mono text-[10px] text-white/55 light:text-black/55">{r.name}</span>
          <div className="relative h-3 rounded bg-brand-main-800/40">
            <div
              className={`absolute inset-y-0 rounded ${r.err ? 'bg-danger-solid/60' : 'bg-white/25 light:bg-black/25'}`}
              style={{ left: `${r.left}%`, width: `${r.width}%` }}
            />
          </div>
          <span className="text-right font-mono text-[10px] text-white/40 light:text-black/40">{formatLatency(r.dur)}</span>
        </div>
      ))}
      {onOpen && (
        <button type="button" onClick={onOpen} className="mt-1 text-[11px] text-brand-secondary-300 hover:text-brand-secondary-200">
          Open in traces
        </button>
      )}
    </div>
  )
}

// ─── Contexts (grouped attributes) ───────────────────────────────────

const CONTEXT_GROUPS: { title: string; prefix: string }[] = [
  { title: 'LLM', prefix: 'llm.' },
  { title: 'HTTP', prefix: 'http.' },
  { title: 'Error', prefix: 'error' },
  { title: 'Rate limit', prefix: 'ratelimit.' },
  { title: 'Agent', prefix: 'agent.' },
]

function groupContexts(attrs: Record<string, string>) {
  const used = new Set<string>()
  const groups = CONTEXT_GROUPS.map((g) => {
    const rows = Object.entries(attrs)
      .filter(([k]) => k.startsWith(g.prefix))
      .sort(([a], [b]) => a.localeCompare(b))
    rows.forEach(([k]) => used.add(k))
    return { title: g.title, rows }
  }).filter((g) => g.rows.length > 0)
  const other = Object.entries(attrs)
    .filter(([k]) => !used.has(k) && k !== 'tenant.id')
    .sort(([a], [b]) => a.localeCompare(b))
  if (other.length) groups.push({ title: 'Other', rows: other })
  return groups
}

// ─── Activity ────────────────────────────────────────────────────────

const ACTIVITY_ICON: Record<string, string> = {
  resolved: 'lucide:check',
  ignored: 'lucide:bell-off',
  reopened: 'lucide:rotate-ccw',
  assigned: 'lucide:user',
  unassigned: 'lucide:user-x',
}

function activityText(a: IssueActivity): string {
  switch (a.action) {
    case 'resolved':
      return 'resolved this issue'
    case 'ignored':
      return 'ignored this issue'
    case 'reopened':
      return a.fromStatus === 'ignored' ? 'stopped ignoring this issue' : 'reopened this issue'
    case 'assigned':
      return a.note ? `assigned it to ${a.note}` : 'assigned it'
    case 'unassigned':
      return 'removed the assignee'
    default:
      return a.action
  }
}

// actorLabel names who made a triage change. The server records the user id;
// the console only knows its own, so others read as "A teammate".
function actorLabel(actor: string, myUserId: string | undefined): string {
  if (!actor || actor === 'system') return 'System'
  if (myUserId && actor === myUserId) return 'You'
  return 'A teammate'
}

function Activity({ activity, myUserId }: { activity: IssueActivity[]; myUserId: string | undefined }) {
  if (activity.length === 0) return <div className="text-[11px] text-white/35 light:text-black/35">No triage activity yet.</div>
  return (
    <div className="space-y-2.5">
      {activity.map((a, i) => {
        const ms = timestampToMillis(a.createdAt)
        return (
          <div key={i} className="flex items-start gap-2 text-[11px]">
            <Iconify.Icon icon={ACTIVITY_ICON[a.action] ?? 'lucide:dot'} className="mt-0.5 size-3 shrink-0 text-white/40 light:text-black/40" />
            <div className="min-w-0">
              <span className="text-white/75 light:text-black/75">{actorLabel(a.actor, myUserId)}</span>{' '}
              <span className="text-white/50 light:text-black/50">{activityText(a)}</span>
              <div className="text-[10px] text-white/30 light:text-black/30" title={absolute(ms)}>
                {relative(ms)}
              </div>
            </div>
          </div>
        )
      })}
    </div>
  )
}

// ─── Page ────────────────────────────────────────────────────────────

const HIGHLIGHT_KEYS = [
  'http.status_code',
  'http.latency_ms',
  'error.type',
  'error.retryable',
  'llm.request.model_parameters',
  'ratelimit.remaining_tokens',
  'http.url',
]
const HIGHLIGHT_LABEL: Record<string, string> = {
  'http.status_code': 'Status code',
  'http.latency_ms': 'Latency',
  'error.type': 'Error type',
  'error.retryable': 'Retryable',
  'llm.request.model_parameters': 'Parameters',
  'ratelimit.remaining_tokens': 'Tokens left',
  'http.url': 'URL',
}

const JUMPS = [
  { id: 'sec-highlights', label: 'Highlights' },
  { id: 'sec-breadcrumbs', label: 'Breadcrumbs' },
  { id: 'sec-trace', label: 'Trace' },
  { id: 'sec-tags', label: 'Tags' },
  { id: 'sec-contexts', label: 'Contexts' },
  { id: 'sec-occurrences', label: 'Occurrences' },
]

function IssueDetailPage() {
  const { issueId } = Route.useParams()
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  const navigateAny = useNavigate()
  const update = useUpdateIssueStatus()
  const session = useSession()
  const sessionUser = (session.data as { user?: { user?: { id?: string; email?: string } } } | undefined)?.user?.user
  const me = sessionUser?.email
  const myUserId = sessionUser?.id
  const { window: win, from, to, refresh } = useIssuesWindow(search.range, search.from, search.to)

  const detail = useIssue(issueId, { from, to })
  const data = detail.data
  const view = detailView({ isPending: detail.isPending, isError: detail.isError, data })
  const back = contextSearch(search)

  const setWindow = (patch: Partial<IssuesContext>) =>
    navigate({ search: (prev) => ({ ...prev, ...patch }), replace: true })

  const toolbar = (
    <div className="flex shrink-0 items-center justify-between gap-3 border-b border-brand-main-700 bg-brand-main-900/50 px-3 py-2">
      <span className="truncate text-xs text-white/45 light:text-black/45">
        {detail.isPlaceholderData ? (
          // The numbers on screen are still the previous window's.
          <>Loading {rangeLabel(search.range)}…</>
        ) : (
          <>
            Counts and trend cover {rangeLabel(search.range)}
            {data?.interval ? `, in ${INTERVAL_BUCKETS[data.interval] ?? `${data.interval} buckets`}.` : '.'}
          </>
        )}
      </span>
      <div className="flex items-center gap-3">
        {detail.dataUpdatedAt > 0 && (
          <span className="shrink-0 text-xs text-white/35 light:text-black/35">
            Updated {new Date(detail.dataUpdatedAt).toLocaleTimeString()}
          </span>
        )}
        <IssuesRangeControls
          range={search.range}
          from={search.from}
          to={search.to}
          lastUpdatedAt={detail.dataUpdatedAt || undefined}
          onRangeChange={(range) => setWindow({ range: range as IssuesContext['range'], from: undefined, to: undefined, page: undefined })}
          onCustomRangeChange={(r) => setWindow({ range: 'custom', from: r.start.toISOString(), to: r.end.toISOString(), page: undefined })}
          onRefresh={refresh}
        />
      </div>
    </div>
  )

  if (view !== 'ready' || !data?.issue) {
    return (
      <div className="flex h-full flex-col">
        {toolbar}
        <div className="min-h-0 flex-1 overflow-auto">
          {view === 'loading' && (
            <div className="space-y-3 p-4" aria-busy="true">
              <div className="h-6 w-2/3 animate-pulse rounded bg-brand-main-800/60" />
              <div className="h-4 w-1/3 animate-pulse rounded bg-brand-main-800/40" />
              <div className="h-44 animate-pulse rounded bg-brand-main-800/30" />
            </div>
          )}
          {view === 'error' && (
            <IssuesErrorState title="Could not load this issue" error={detail.error} onRetry={() => void detail.refetch()} />
          )}
          {view === 'unknown' && (
            <IssuesPageState
              icon="lucide:search-x"
              title="Issue not found"
              body={`There are no events or triage history for this issue in ${rangeLabel(search.range)}. Events are kept for 30 days.`}
            >
              {search.range !== '30d' && (
                <Button
                  variant="outline"
                  size="sm"
                  className="h-8"
                  onClick={() => setWindow({ range: '30d', from: undefined, to: undefined })}
                >
                  Show the last 30 days
                </Button>
              )}
              <Button asChild variant="outline" size="sm" className="h-8">
                <Link to="/observability/issues" search={back}>
                  Back to issues
                </Link>
              </Button>
            </IssuesPageState>
          )}
        </div>
      </div>
    )
  }

  const issue = data.issue
  const occurrences = data.occurrences ?? []
  const tags = data.tags ?? []
  const breadcrumbs = data.breadcrumbs ?? []
  const activity = data.activity ?? []
  const ev = data.latestEvent as EventDetail | undefined
  const attrs = ev?.attributes ?? {}
  const firstSeen = timestampToMillis(issue.firstSeen)
  const lastSeen = timestampToMillis(issue.lastSeen)
  const resolvedAt = timestampToMillis(issue.resolvedAt)
  const eventAt = timestampToMillis(ev?.timestamp)
  const events = Number(issue.count)
  const previousComplete = data.previousWindowComplete ?? false
  const change = changeVsPrevious(issue.count, issue.previousCount, previousComplete, issue.isNew)
  const changeText = changeLabel(change)
  const previousHint = !previousComplete
    ? 'The previous window of this length is older than the 30 days kept, so there is nothing to compare with.'
    : issue.isNew
      ? 'First seen inside this window, so there is no previous window to compare with.'
      : `${Number(issue.previousCount).toLocaleString('en-US')} events in the previous window of the same length.`
  const culprit = attrs['http.url'] || (attrs['http.method'] ? `${attrs['http.method']} request` : undefined)
  const highlights = HIGHLIGHT_KEYS.filter((k) => attrs[k])
  const contexts = groupContexts(attrs)
  const chartState = widgetState({ isPending: detail.isPending, isError: detail.isError, hasData: !!data, isEmpty: false })

  // Drill-downs carry the issue's window, as the Metrics page does.
  const openTrace = (traceId: string) =>
    navigateAny({
      to: '/observability/traces',
      search: { live: 'false', range: 'custom', from: win.start, to: win.end, trace: traceId },
    })

  const assign = (assignee: string) =>
    // Status left out: an assignment keeps the stored status, so a
    // regressed issue stays regressed.
    update.mutate({ fingerprint: issue.fingerprint, signature: issue.signature, title: issue.title, assignee })

  const copyFingerprint = async () => {
    try {
      await copyToClipboard(issue.fingerprint)
      toast.success('Fingerprint copied')
    } catch {
      toast.error('Could not copy the fingerprint')
    }
  }

}
