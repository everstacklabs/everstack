/**
 * The lower half of the issue pane: Details, Occurrences, Tags, Attributes
 * and Activity behind one quiet switch. Everything here is reference
 * material; the diagnosis and the span chain above it are the reading.
 */
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { type ReactNode } from 'react'
import dayjs from 'dayjs'
import relativeTime from 'dayjs/plugin/relativeTime'
import { ChevronRight, History, Tags as TagsIcon, List } from 'lucide-react'
import type { GetIssueResponse, Issue, TagDistribution } from '@everstack/proto/everstack/issues/v1/issues_pb'
import { categoryLabel } from '@/components/observability/issue-status-badge'
import { formatCount, formatLatency, formatPercent } from '@/components/observability/metrics/format'
import { timestampToMillis } from '@/components/observability/metrics/buckets'
import { IssueAlertsPanel } from './issue-alerts-panel'
import { IssueGitHubPanel } from './issue-github'
import { IssueLabelsEditor } from './issue-labels'
import { IssueTimeline } from './issue-timeline'
import { shortAgo } from './model'
import { CopyButton, PropList, PropRow, TextTabs } from './pane-ui'

dayjs.extend(relativeTime)

export const PANE_TABS = ['details', 'occurrences', 'tags', 'attributes', 'activity'] as const
export type PaneTab = (typeof PANE_TABS)[number]

const TAB_LABEL: Record<PaneTab, string> = {
  details: 'Details',
  occurrences: 'Occurrences',
  tags: 'Tags',
  attributes: 'Attributes',
  activity: 'Activity',
}

function Seen({ ms }: { ms: number | null }) {
  if (!ms || ms <= 0) return <span className="text-brand-main-450">Not in this window</span>
  return (
    <>
      {dayjs(ms).fromNow()}
      <span className="text-brand-main-450 tabular-nums">{dayjs(ms).format('MMM D, YYYY HH:mm:ss')}</span>
    </>
  )
}

// ─── Details ─────────────────────────────────────────────────────────

function Details({ issue, data }: { issue: Issue; data: GetIssueResponse }) {
  const resolvedAt = timestampToMillis(issue.resolvedAt)
  return (
    <PropList>
      {/* Who has it, as text. Assign and Unassign are the header's actions. */}
      <PropRow label="Assignee">
        {issue.assignee ? <span className="min-w-0 truncate">{issue.assignee}</span> : <span className="text-brand-main-450">Unassigned</span>}
      </PropRow>
      <PropRow label="Labels">
        <IssueLabelsEditor fingerprint={issue.fingerprint} labels={issue.labels ?? []} />
      </PropRow>
      <PropRow label="Category">{categoryLabel(issue.category)}</PropRow>
      <PropRow label="First seen">
        <Seen ms={timestampToMillis(issue.firstSeen)} />
      </PropRow>
      <PropRow label="Last seen">
        <Seen ms={timestampToMillis(issue.lastSeen)} />
      </PropRow>
      {resolvedAt ? (
        <PropRow label="Resolved">
          <Seen ms={resolvedAt} />
        </PropRow>
      ) : null}
      <PropRow label="GitHub" top>
        <IssueGitHubPanel fingerprint={issue.fingerprint} links={data.githubLinks ?? []} />
      </PropRow>
      <PropRow label="Alerts">
        <IssueAlertsPanel />
      </PropRow>
      <PropRow label="Fingerprint">
        <span className="font-mono text-xs text-brand-main-200 [overflow-wrap:anywhere]">{issue.fingerprint}</span>
        <CopyButton value={issue.fingerprint} label="Copy fingerprint" />
      </PropRow>
      {issue.signature && issue.signature !== issue.title && (
        <PropRow label="Grouped by" top>
          <span className="py-1.5 font-mono text-[11.5px] leading-[1.55] text-brand-main-450 [overflow-wrap:anywhere]">{issue.signature}</span>
        </PropRow>
      )}
    </PropList>
  )
}

// ─── Occurrences ─────────────────────────────────────────────────────

function Occurrences({ data, total, onOpenTrace }: { data: GetIssueResponse; total: number; onOpenTrace: (traceId: string) => void }) {
  const occurrences = data.occurrences ?? []
  if (occurrences.length === 0) return <ListEmpty compact icon={History} title="No occurrences">
    Try a wider time range to see earlier events.
  </ListEmpty>
  return (
    <div>
      <ul>
        {occurrences.map((o, i) => (
          <li key={`${o.traceId}-${o.spanId}-${i}`}>
            <button
              type="button"
              onClick={() => onOpenTrace(o.traceId)}
              className="-mx-2 grid h-[34px] w-[calc(100%+1rem)] grid-cols-[108px_minmax(0,1fr)_auto_14px] items-center gap-3.5 rounded-md px-2 text-left text-[13px] text-brand-main-200 outline-none transition-colors hover:bg-[var(--es-hover)] focus-visible:bg-[var(--es-hover)]"
            >
              <span className="font-mono text-xs text-[var(--es-info)]">{o.traceId.slice(0, 12)}</span>
              <span className="truncate font-mono text-xs">{o.spanName || o.message}</span>
              <span className="text-xs whitespace-nowrap text-brand-main-450">{shortAgo(timestampToMillis(o.timestamp))}</span>
              <ChevronRight className="size-[13px] text-brand-main-450" aria-hidden />
            </button>
          </li>
        ))}
      </ul>
      {total > occurrences.length && (
        <p className="mt-2 text-xs text-brand-main-450">
          The latest {occurrences.length.toLocaleString('en-US')} of {total.toLocaleString('en-US')} events in this window. Each opens its trace.
        </p>
      )}
    </div>
  )
}

// ─── Tags ────────────────────────────────────────────────────────────

function share(count: bigint | number, total: bigint | number): number {
  const t = Number(total)
  return t > 0 ? Number(count) / t : 0
}

function Tags({ tags }: { tags: readonly TagDistribution[] }) {
  if (!tags.length) return <ListEmpty compact icon={TagsIcon} title="No tags">
    These events have no recorded tags.
  </ListEmpty>
  return (
    <div className="grid grid-cols-[124px_minmax(0,1fr)] items-center gap-x-3.5 gap-y-1.5">
      {tags.map((t) =>
        t.values.map((v, i) => {
          const ratio = share(v.count, t.total)
          return (
            <div key={`${t.key}-${v.value}`} className="contents">
              <div className="min-w-0 font-mono text-xs text-brand-main-450 [overflow-wrap:anywhere]">{i === 0 ? t.key : ''}</div>
              <div className="relative flex h-6 min-w-0 items-center justify-between gap-3 overflow-hidden rounded px-2 font-mono text-xs text-brand-main-100">
                <span aria-hidden className="absolute inset-y-0 left-0 rounded bg-[var(--es-press)]" style={{ width: `${Math.max(ratio * 100, 1)}%` }} />
                <span className="relative truncate">{v.value}</span>
                <span className="relative shrink-0 text-brand-main-450 tabular-nums">
                  {formatCount(Number(v.count))} · {formatPercent(ratio)}
                </span>
              </div>
            </div>
          )
        }),
      )}
    </div>
  )
}

// ─── Attributes (the latest event's grouped contexts) ────────────────

const CONTEXT_GROUPS: { title: string; prefix: string }[] = [
  { title: 'LLM', prefix: 'llm.' },
  { title: 'HTTP', prefix: 'http.' },
  { title: 'Error', prefix: 'error' },
  { title: 'Rate limit', prefix: 'ratelimit.' },
  { title: 'Agent', prefix: 'agent.' },
]

export function groupContexts(attrs: Record<string, string>) {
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

function attributeValue(key: string, value: string): string {
  return key === 'http.latency_ms' && Number.isFinite(Number(value)) ? `${value} (${formatLatency(Number(value))})` : value
}

function Attributes({ attrs, hasEvent }: { attrs: Record<string, string>; hasEvent: boolean }) {
  const groups = groupContexts(attrs)
  if (!groups.length) {
    return <ListEmpty compact icon={List} title={hasEvent ? "No attributes" : "No events"}>
      {hasEvent ? "The latest event has no recorded attributes." : "Try a wider time range."}
    </ListEmpty>
  }
  return (
    <div className="space-y-5">
      {groups.map((g) => (
        <div key={g.title}>
          <h4 className="mb-1 text-xs text-brand-main-400">{g.title}</h4>
          <dl className="grid grid-cols-[minmax(0,220px)_minmax(0,1fr)] gap-x-4 gap-y-1 font-mono text-xs leading-[1.6]">
            {g.rows.map(([k, v]) => (
              <div key={k} className="contents">
                <dt className="min-w-0 text-brand-main-450 [overflow-wrap:anywhere]">{k}</dt>
                <dd className="min-w-0 text-brand-main-100 [overflow-wrap:anywhere]">{attributeValue(k, v)}</dd>
              </div>
            ))}
          </dl>
        </div>
      ))}
    </div>
  )
}

// ─── The switch ──────────────────────────────────────────────────────

export function IssuePaneTabs({
  issue,
  data,
  tab,
  onTabChange,
  canComment,
  onOpenTrace,
}: {
  issue: Issue
  data: GetIssueResponse
  /** The open tab. The pane holds it, so it is kept while moving between issues. */
  tab: PaneTab
  onTabChange: (tab: PaneTab) => void
  canComment: boolean
  onOpenTrace: (traceId: string) => void
}) {
  const events = Number(issue.count)
  const attrs = data.latestEvent?.attributes ?? {}

  const panel: Record<PaneTab, () => ReactNode> = {
    details: () => <Details issue={issue} data={data} />,
    occurrences: () => <Occurrences data={data} total={events} onOpenTrace={onOpenTrace} />,
    tags: () => <Tags tags={data.tags ?? []} />,
    attributes: () => <Attributes attrs={attrs} hasEvent={!!data.latestEvent} />,
    activity: () => (
      <IssueTimeline
        // Per issue: a comment being written belongs to the issue it was
        // started on, never to the one j / k moved to.
        key={issue.fingerprint}
        fingerprint={issue.fingerprint}
        entries={data.timeline ?? []}
        hasMore={data.timelineHasMore ?? false}
        canComment={canComment}
      />
    ),
  }

  return (
    <div>
      <TextTabs
        label="Issue details"
        className="-ml-2 flex-wrap"
        idPrefix="issue-tab"
        panelId="issue-tabpanel"
        value={tab}
        onChange={onTabChange}
        tabs={PANE_TABS.map((t) => ({
          key: t,
          label: (
            <>
              {TAB_LABEL[t]}
              {t === 'occurrences' && events > 0 && <span className="font-mono text-[11px] text-brand-main-450">{formatCount(events)}</span>}
            </>
          ),
        }))}
      />
      <div role="tabpanel" id="issue-tabpanel" aria-labelledby={`issue-tab-${tab}`} className="mt-3.5">
        {panel[tab]()}
      </div>
    </div>
  )
}
