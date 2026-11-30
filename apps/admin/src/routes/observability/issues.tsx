import { useCallback, useEffect, useMemo, useRef } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import dayjs from 'dayjs'
import relativeTime from 'dayjs/plugin/relativeTime'
import { ui } from '@everstack/ui'
import { ChevronLeft, ChevronRight, User } from 'lucide-react'
import { ResponsiveTable, type ColumnConfig, type RowAction } from '@/ui/table'
import { useIssues, useUpdateIssueStatus } from '@/hooks/observability/use-issues'
import { IssueCategoryBadge, IssueStatusBadge } from '@/components/observability/issue-status-badge'
import { IssueSparkline } from '@/components/observability/issue-sparkline'
import { IssueConnectSheet } from '@/components/observability/issue-connect-sheet'
import { ProviderDisplay } from '@/components/providers/provider-icon'
import { formatCount } from '@/components/observability/metrics/format'
import { timestampToMillis } from '@/components/observability/metrics/buckets'
import { RANGE_PRESETS } from '@/components/observability/metrics/time-window'
import {
  IssuesRangeControls,
  IssuesSearchInput,
  IssuesStatusTabs,
} from '@/components/observability/issues/issues-toolbar'
import { IssuesErrorState, IssuesListSkeleton, IssuesPageState } from '@/components/observability/issues/issue-states'
import { useIssuesWindow } from '@/components/observability/issues/use-issues-window'
import {
  PAGE_SIZE,
  STATUS_TAB_FILTER,
  STATUS_TAB_LABELS,
  contextSearch,
  formatTotal,
  issuesContextSchema,
  listView,
  pageInfo,
  statusTabCount,
  triageActions,
  type IssuesContext,
} from '@/components/observability/issues/model'
import { IssueStatus, type Issue } from '@everstack/proto/everstack/issues/v1/issues_pb'

dayjs.extend(relativeTime)

const { Button, Tooltip } = ui

export const Route = createFileRoute('/observability/issues')({
  component: IssuesPage,
  validateSearch: issuesContextSchema,
})

const EMPTY_ISSUES: Issue[] = []

function rangeLabel(range: string): string {
  const preset = RANGE_PRESETS.find((p) => p.key === range)
  return preset ? `the last ${preset.label}` : 'this window'
}

function IssuesPage() {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  const { window: win, from, to, refresh } = useIssuesWindow(search.range, search.from, search.to)

  const update = useCallback(
    (patch: Partial<IssuesContext>) =>
      navigate({ search: (prev) => ({ ...prev, ...patch }), replace: true }),
    [navigate],
  )
  // A new filter starts from the first page.
  const filter = useCallback((patch: Partial<IssuesContext>) => update({ ...patch, page: undefined }), [update])

  const requestedPage = search.page ?? 1
  const list = useIssues({
    from,
    to,
    statusFilter: STATUS_TAB_FILTER[search.status],
    query: search.q,
    limit: PAGE_SIZE,
    offset: (requestedPage - 1) * PAGE_SIZE,
  })
  const data = list.data
  const issues = data?.issues ?? EMPTY_ISSUES
  const truncated = data?.truncated ?? false
  const page = pageInfo(data?.total ?? 0, requestedPage)

  // A page past the end (after resolving its last rows, or an old link)
  // moves back to the last page that has rows.
  const pastEnd = !!data && !list.isPlaceholderData && issues.length === 0 && data.total > 0 && requestedPage > 1
  useEffect(() => {
    if (pastEnd) update({ page: page.page > 1 ? page.page : undefined })
  }, [pastEnd, page.page, update])

  const triage = useUpdateIssueStatus()
  const setStatus = useCallback(
    (row: Issue, status: IssueStatus) =>
      triage.mutate({ fingerprint: row.fingerprint, status, signature: row.signature, title: row.title }),
    [triage],
  )
  const rowActions: RowAction<Issue>[] = useMemo(
    () => [
      { label: 'Resolve', onClick: (r) => setStatus(r, IssueStatus.RESOLVED), hidden: (r) => !triageActions(r.status).includes('resolve') },
      { label: 'Ignore', onClick: (r) => setStatus(r, IssueStatus.IGNORED), hidden: (r) => !triageActions(r.status).includes('ignore') },
      { label: 'Reopen', onClick: (r) => setStatus(r, IssueStatus.UNRESOLVED), hidden: (r) => !triageActions(r.status).includes('reopen') },
      { label: 'Stop ignoring', onClick: (r) => setStatus(r, IssueStatus.UNRESOLVED), hidden: (r) => !triageActions(r.status).includes('unignore') },
    ],
    [setStatus],
  )

  const columns: ColumnConfig<Issue>[] = useMemo(
    () => [
      {
        id: 'title',
        header: 'Issue',
        // The only flexible column: it takes the width the capped ones leave.
        width: 560,
        minWidth: 360,
        render: (row) => <IssueCell row={row} />,
      },
      {
        id: 'last',
        header: 'Last seen',
        width: 110,
        maxWidth: 120,
        headerTooltip: 'The latest event in the selected window.',
        render: (row) => <RelativeTime ms={timestampToMillis(row.lastSeen)} />,
      },
      {
        id: 'first',
        header: 'First seen',
        width: 110,
        maxWidth: 120,
        headerTooltip: 'The earliest event kept (30 days of retention), not just this window.',
        render: (row) => <RelativeTime ms={timestampToMillis(row.firstSeen)} muted />,
      },
      {
        id: 'trend',
        header: 'Trend',
        width: 200,
        maxWidth: 200,
        headerTooltip: 'Events across the selected window.',
        render: (row) => {
          const spark = row.sparkline ?? []
          const peak = spark.length ? Math.max(...spark) : 0
          return (
            <div className="relative w-[168px] pt-2">
              {peak > 0 && (
                <span className="absolute top-0 right-0 font-mono text-[10px] leading-none text-white/30 light:text-black/30">
                  {formatCount(peak)}
                </span>
              )}
              <IssueSparkline
                data={spark}
                from={from}
                to={to}
                width={168}
                height={32}
                className={row.status === IssueStatus.REGRESSED ? 'text-warning/70' : 'text-white/30 light:text-black/30'}
              />
            </div>
          )
        },
      },
      {
        id: 'count',
        header: 'Events',
        width: 90,
        maxWidth: 90,
        align: 'right',
        className: 'text-right',
        headerTooltip: 'Events in the selected window.',
        render: (row) => (
          <div
            className="text-right font-mono text-sm font-semibold text-white/85 light:text-black/85"
            title={`${Number(row.count).toLocaleString('en-US')} events`}
          >
            {formatCount(Number(row.count))}
          </div>
        ),
      },
    ],
    [from, to],
  )

  const view = listView({
    isPending: list.isPending,
    isError: list.isError,
    isPlaceholderData: list.isPlaceholderData,
    data,
    query: search.q,
  })
  // Counts ignore the status filter, so switching tabs keeps the last ones
  // on the tabs while the new tab loads instead of blanking them. They do
  // depend on the search and the window, so they are only reused for the
  // same search and window.
  // Keyed by the URL's range, not the resolved window, which advances every
  // minute while live.
  const countsKey = `${search.q ?? ''}|${search.range ?? ''}|${search.from ?? ''}|${search.to ?? ''}`
  const lastCounts = useRef<{ key: string; counts: NonNullable<typeof data>['statusCounts'] } | undefined>(undefined)
  if (data?.statusCounts && !list.isPlaceholderData) lastCounts.current = { key: countsKey, counts: data.statusCounts }
  const counts =
    (!list.isPlaceholderData ? data?.statusCounts : undefined) ??
    (lastCounts.current?.key === countsKey ? lastCounts.current.counts : undefined)

  const body = (() => {
    if (view === 'loading' || pastEnd) return <IssuesListSkeleton />
    if (view === 'error')
      return <IssuesErrorState title="Could not load issues" error={list.error} onRetry={() => void list.refetch()} />
    if (view === 'no-issues') {
      return (
        <IssuesPageState
          icon="lucide:bug"
          title={`No issues in ${rangeLabel(search.range)}`}
          body="Issues group recurring failures by error signature, so one incident becomes one line you can triage. They appear on their own when gateway calls, agents or your SDK report errors."
        >
          {search.range !== '30d' && (
            <Button variant="outline" size="sm" className="h-8" onClick={() => filter({ range: '30d', from: undefined, to: undefined })}>
              Show the last 30 days
            </Button>
          )}
          <IssueConnectSheet />
        </IssuesPageState>
      )
    }
    if (view === 'no-matches') {
      const inWindow = statusTabCount(counts, 'all')
      const statusName = STATUS_TAB_LABELS[search.status].toLowerCase()
      const message = search.q
        ? `No ${search.status === 'all' ? '' : `${statusName} `}issue in this window matches "${search.q}".`
        : `There are no ${statusName} issues in this window, out of ${formatTotal(inWindow, truncated)} in total.`
      return (
        <IssuesPageState icon="lucide:filter-x" title="No issues match these filters" body={message}>
          {search.q ? (
            <Button variant="outline" size="sm" className="h-8" onClick={() => filter({ q: undefined })}>
              Clear search
            </Button>
          ) : (
            <Button variant="outline" size="sm" className="h-8" onClick={() => filter({ status: 'all' })}>
              Show all issues
            </Button>
          )}
        </IssuesPageState>
      )
    }
    return (
      <div className="flex h-full flex-col">
        <div className="min-h-0 flex-1">
          <ResponsiveTable
            tableId="observability-issues"
            columns={columns}
            data={issues}
            isFetching={list.isFetching}
            enableResizing
            minTableWidth="100%"
            rowKey={(row: Issue) => row.fingerprint}
            rowActions={rowActions}
            onRowClick={(row: Issue) =>
              navigate({
                to: '/observability/issues/$issueId',
                params: { issueId: row.fingerprint },
                search: contextSearch(search),
              })
            }
          />
        </div>
        <div className="flex shrink-0 items-center justify-between gap-3 border-t border-brand-main-700 px-3 py-2 text-xs text-white/45 light:text-black/45">
          <span>
            {page.first.toLocaleString('en-US')}-{page.last.toLocaleString('en-US')} of {formatTotal(data?.total ?? 0, truncated)}
          </span>
          {page.pageCount > 1 && (
            <div className="flex items-center gap-2">
              <span>
                Page {page.page} of {page.pageCount.toLocaleString('en-US')}
                {truncated ? '+' : ''}
              </span>
              <Button
                variant="outline"
                size="icon"
                className="h-7 w-7"
                aria-label="Previous page"
                disabled={!page.hasPrev}
                onClick={() => update({ page: page.page - 1 > 1 ? page.page - 1 : undefined })}
              >
                <ChevronLeft className="size-3.5" />
              </Button>
              <Button
                variant="outline"
                size="icon"
                className="h-7 w-7"
                aria-label="Next page"
                disabled={!page.hasNext}
                onClick={() => update({ page: page.page + 1 })}
              >
                <ChevronRight className="size-3.5" />
              </Button>
            </div>
          )}
        </div>
      </div>
    )
  })()

  return (
    <div className="flex h-full w-full flex-col overflow-hidden">
      <div className="shrink-0 space-y-2 border-b border-brand-main-700 bg-brand-main-900/50 px-3 py-2">
        <div className="flex items-center justify-between gap-3">
          <IssuesStatusTabs
            status={search.status}
            counts={counts}
            truncated={truncated}
            onChange={(status) => filter({ status })}
          />
          <IssuesRangeControls
            range={search.range}
            from={search.from}
            to={search.to}
            lastUpdatedAt={list.dataUpdatedAt || undefined}
            onRangeChange={(range) => filter({ range: range as IssuesContext['range'], from: undefined, to: undefined })}
            onCustomRangeChange={(r) => filter({ range: 'custom', from: r.start.toISOString(), to: r.end.toISOString() })}
            onRefresh={refresh}
          />
        </div>
        <div className="flex items-center justify-between gap-3">
          <IssuesSearchInput value={search.q ?? ''} onChange={(q) => filter({ q: q || undefined })} />
          <div className="flex shrink-0 items-center gap-3 text-xs text-white/35 light:text-black/35">
            {truncated && (
              <span title="The window has more issue groups than one read counts, so totals are lower bounds.">
                Counts are lower bounds
              </span>
            )}
            {!win.relative && <span>Fixed window</span>}
            {list.dataUpdatedAt > 0 && <span>Updated {new Date(list.dataUpdatedAt).toLocaleTimeString()}</span>}
          </div>
        </div>
      </div>
      <div className="min-h-0 flex-1 overflow-hidden">{body}</div>
    </div>
  )
}

function RelativeTime({ ms, muted }: { ms: number | null; muted?: boolean }) {
  if (ms === null || ms <= 0) return <span className="text-xs text-white/30 light:text-black/30">-</span>
  return (
    <span
      className={muted ? 'text-xs text-white/45 light:text-black/45' : 'text-xs text-white/60 light:text-black/60'}
      title={dayjs(ms).format('MMM D, YYYY HH:mm:ss')}
    >
      {dayjs(ms).fromNow()}
    </span>
  )
}

function IssueCell({ row }: { row: Issue }) {
  return (
    <div className="min-w-0 py-0.5 leading-tight">
      <Tooltip content={row.title || row.signature} disabled={!(row.title || row.signature)} side="bottom" align="start">
        <div className="truncate text-sm font-semibold text-white/90 light:text-black/90">{row.title || row.signature || '(no message)'}</div>
      </Tooltip>
      <div className="mt-1.5 flex min-w-0 items-center gap-2">
        {/* Unresolved is the default state; only a change from it is flagged. */}
        {row.status !== IssueStatus.UNRESOLVED && <IssueStatusBadge status={row.status} />}
        <IssueCategoryBadge category={row.category} />
        {row.provider && (
          <span className="flex min-w-0 items-center gap-1 text-[11px] text-white/45 light:text-black/45">
            <span className="inline-flex shrink-0 items-center [&_img]:!size-3 [&_svg]:!size-3">
              <ProviderDisplay providerName={row.provider} isActive size="sm" />
            </span>
            <span className="truncate">{[row.provider, row.model].filter(Boolean).join(' · ')}</span>
          </span>
        )}
        {row.assignee && (
          <Tooltip content={`Assigned to ${row.assignee}`} side="bottom">
            <span className="flex min-w-0 items-center gap-1 text-[11px] text-white/45 light:text-black/45">
              <User className="size-3 shrink-0" />
              <span className="truncate">{row.assignee}</span>
            </span>
          </Tooltip>
        )}
      </div>
    </div>
  )
}
