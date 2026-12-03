import { useCallback, useEffect, useMemo, useRef } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import dayjs from 'dayjs'
import relativeTime from 'dayjs/plugin/relativeTime'
import { ui } from '@everstack/ui'
import { ChevronLeft, ChevronRight, User } from 'lucide-react'
import { ResponsiveTable, type ColumnConfig, type RowAction } from '@/ui/table'
import { useIssueLabels, useIssues, useUpdateIssueStatus } from '@/hooks/observability/use-issues'
import { RowLabels } from '@/components/observability/issues/issue-labels'
import { GitHubRowMark } from '@/components/observability/issues/issue-github'
import { useSession } from '@/hooks/auth/use-auth'
import { IssueSignalBadge, IssueStatusBadge } from '@/components/observability/issue-status-badge'
import { IssueSparkline } from '@/components/observability/issue-sparkline'
import { IssueConnectSheet } from '@/components/observability/issue-connect-sheet'
import { ProviderDisplay } from '@/components/providers/provider-icon'
import { formatCount } from '@/components/observability/metrics/format'
import { timestampToMillis } from '@/components/observability/metrics/buckets'
import { RANGE_PRESETS } from '@/components/observability/metrics/time-window'
import {
  IssuesFilters,
  IssuesRangeControls,
  IssuesSearchInput,
  IssuesSortSelect,
  IssuesStatusTabs,
  IssuesSummaryStrip,
} from '@/components/observability/issues/issues-toolbar'
import { IssuesErrorState, IssuesListSkeleton, IssuesPageState } from '@/components/observability/issues/issue-states'
import { useIssuesWindow } from '@/components/observability/issues/use-issues-window'
import {
  CATEGORY_KEYS,
  CLEARED_FILTERS,
  PAGE_SIZE,
  SORT_TO_PROTO,
  STATUS_TAB_FILTER,
  STATUS_TAB_LABELS,
  assigneeFilter,
  changeLabel,
  changeVsPrevious,
  contextSearch,
  formatTotal,
  hasListFilters,
  issueSignals,
  whereLine,
  issuesContextSchema,
  listView,
  pageInfo,
  statusTabCount,
  triageActions,
  type IssuesContext,
} from '@/components/observability/issues/model'
import { IssueStatus, type Issue } from '@everstack/proto/everstack/issues/v1/issues_pb'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'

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

  const session = useSession()
  const myEmail = (session.data as { user?: { user?: { email?: string } } } | undefined)?.user?.user?.email

  const requestedPage = search.page ?? 1
  const list = useIssues({
    from,
    to,
    statusFilter: STATUS_TAB_FILTER[search.status],
    query: search.q,
    limit: PAGE_SIZE,
    offset: (requestedPage - 1) * PAGE_SIZE,
    sort: SORT_TO_PROTO[search.sort],
    categories: search.category ? [CATEGORY_KEYS[search.category]] : [],
    providers: search.provider ? [search.provider] : [],
    environments: search.env ? [search.env] : [],
    assignee: assigneeFilter(search.assignee, myEmail),
    onlyNew: search.signal === 'new',
    onlySpiking: search.signal === 'spiking',
    labels: search.label ? [search.label] : [],
  }, { windowKey: `${search.range}|${search.from ?? ''}|${search.to ?? ''}` })
  const filtered = hasListFilters(search)
  const data = list.data
  const previousComplete = data?.previousWindowComplete ?? false
  const usersUnavailable = data?.usersUnavailable ?? false
  const issues = data?.issues ?? EMPTY_ISSUES
  const truncated = data?.truncated ?? false
  const page = pageInfo(data?.total ?? 0, requestedPage)

  // A page past the end (after resolving its last rows, or an old link)
  // moves back to the last page that has rows.
  const pastEnd = !!data && !list.isPlaceholderData && issues.length === 0 && data.total > 0 && requestedPage > 1
  useEffect(() => {
    if (pastEnd) update({ page: page.page > 1 ? page.page : undefined })
  }, [pastEnd, page.page, update])

  const labelsQuery = useIssueLabels()
  const workspaceLabels = useMemo(() => (labelsQuery.data?.labels ?? []).map((l) => l.label), [labelsQuery.data])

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
        id: 'users',
        header: 'Users',
        width: 80,
        maxWidth: 90,
        align: 'right',
        className: 'text-right',
        headerTooltip: 'Distinct end users (user id on the trace) in the traces this issue occurred in, in the selected window.',
        render: (row) =>
          usersUnavailable ? (
            <div className="text-right text-xs text-white/30 light:text-black/30" title="Users could not be counted for this window">
              -
            </div>
          ) : (
            <div className="text-right font-mono text-sm font-semibold text-white/85 light:text-black/85" title={`${Number(row.users).toLocaleString('en-US')} users`}>
              {Number(row.users) > 0 ? formatCount(Number(row.users)) : <span className="font-normal text-white/30 light:text-black/30">0</span>}
            </div>
          ),
      },
      {
        id: 'count',
        header: 'Events',
        width: 110,
        maxWidth: 120,
        align: 'right',
        className: 'text-right',
        headerTooltip: 'Events in the selected window, and the change against the previous window of the same length.',
        render: (row) => <EventsCell row={row} previousComplete={previousComplete} />,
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
                className={
                  row.isSpiking
                    ? 'text-danger/70'
                    : row.status === IssueStatus.REGRESSED
                      ? 'text-warning/70'
                      : 'text-white/30 light:text-black/30'
                }
              />
            </div>
          )
        },
      },
      {
        id: 'last',
        header: 'Last seen',
        width: 110,
        maxWidth: 120,
        headerTooltip: 'The latest event in the selected window.',
        render: (row) => <RelativeTime ms={timestampToMillis(row.lastSeen)} />,
      },
    ],
    [from, to, previousComplete, usersUnavailable],
  )

  const view = listView({
    isPending: list.isPending,
    isError: list.isError,
    isPlaceholderData: list.isPlaceholderData,
    data,
    query: search.q,
    filtered,
  })
  // Counts ignore the status filter, so switching tabs keeps the last ones
  // on the tabs while the new tab loads instead of blanking them. They do
  // depend on the search and the window, so they are only reused for the
  // same search and window.
  // Keyed by the URL's range, not the resolved window, which advances every
  // minute while live.
  const countsKey = JSON.stringify([
    search.q ?? '',
    search.range ?? '',
    search.from ?? '',
    search.to ?? '',
    search.category ?? '',
    search.provider ?? '',
    search.env ?? '',
    search.assignee ?? '',
    search.signal ?? '',
    search.label ?? '',
  ])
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
      const message = filtered
        ? search.q
          ? `No ${search.status === 'all' ? '' : `${statusName} `}issue in this window matches "${search.q}" and the filters.`
          : `No ${search.status === 'all' ? '' : `${statusName} `}issue in this window matches these filters.`
        : `There are no ${statusName} issues in this window, out of ${formatTotal(inWindow, truncated)} in total.`
      return (
        <IssuesPageState icon="lucide:filter-x" title="No issues match these filters" body={message}>
          {filtered ? (
            <Button variant="outline" size="sm" className="h-8" onClick={() => filter(CLEARED_FILTERS)}>
              Clear filters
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
            tableId="observability-issues-v2"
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
        <PageToolbar>
          <div className="flex min-w-0 flex-1 items-center justify-between gap-3">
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
        </PageToolbar>
        <div className="shrink-0 space-y-2 border-b border-brand-main-700 bg-brand-main-900/50 px-4 py-2">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
            <IssuesSearchInput value={search.q ?? ''} onChange={(q) => filter({ q: q || undefined })} />
            <IssuesFilters
              search={search}
              environments={data?.environments ?? []}
              providers={data?.providers ?? []}
              labels={workspaceLabels}
              canFilterMine={!!myEmail}
              onChange={filter}
            />
            {filtered && (
              <button
                type="button"
                onClick={() => filter(CLEARED_FILTERS)}
                className="text-xs text-white/45 underline-offset-2 hover:text-white/80 hover:underline light:text-black/45 light:hover:text-black/80"
              >
                Clear filters
              </button>
            )}
          </div>
          <div className="flex shrink-0 items-center gap-3 text-xs text-white/35 light:text-black/35">
            {truncated && (
              <span title="The window has more issue groups than one read counts, so totals are lower bounds.">
                Counts are lower bounds
              </span>
            )}
            {!win.relative && <span>Fixed window</span>}
            <IssuesSortSelect value={search.sort} onChange={(sort) => filter({ sort })} />
          </div>
        </div>
        <IssuesSummaryStrip
          // Placeholder data only survives under the same filters (a page
          // change or a live tick), where the summary is the same or close.
          summary={data?.summary}
          usersUnavailable={usersUnavailable}
          regressed={counts?.regressed}
          truncated={truncated}
          signal={search.signal}
          status={search.status}
          previousComplete={previousComplete}
          onSignal={(signal) => filter({ signal })}
          onStatus={(status) => filter({ status })}
          onSort={(sort) => filter({ sort })}
        />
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
  const signals = issueSignals(row)
  const firstSeen = timestampToMillis(row.firstSeen)
  return (
    <div className="min-w-0 py-0.5 leading-tight">
      <Tooltip content={row.title || row.signature} disabled={!(row.title || row.signature)} side="bottom" align="start">
        <div className="truncate text-sm font-semibold text-white/90 light:text-black/90">{row.title || row.signature || '(no message)'}</div>
      </Tooltip>
      <div className="mt-1.5 flex min-w-0 items-center gap-2">
        {signals.map((sig) => (
          <IssueSignalBadge
            key={sig}
            signal={sig}
            // First seen is only news for a new issue.
            detail={sig === 'new' && firstSeen ? dayjs(firstSeen).fromNow() : undefined}
          />
        ))}
        {/* Unresolved is the default state and regressed has its signal; only other changes are flagged. */}
        {row.status !== IssueStatus.UNRESOLVED && row.status !== IssueStatus.REGRESSED && <IssueStatusBadge status={row.status} />}
        {row.provider && (
          <span className="flex min-w-0 items-center gap-1 text-[11px] text-white/45 light:text-black/45">
            <span className="inline-flex shrink-0 items-center [&_img]:!size-3 [&_svg]:!size-3">
              <ProviderDisplay providerName={row.provider} isActive size="sm" />
            </span>
            <span className="truncate">{[row.provider, row.model].filter(Boolean).join(' · ')}</span>
            {row.providers.length > 1 && (
              <Tooltip content={row.providers.join(', ')} side="bottom">
                <span className="shrink-0 text-white/30 light:text-black/30">+{row.providers.length - 1}</span>
              </Tooltip>
            )}
          </span>
        )}
        {!row.provider && whereLine(row.title || row.signature, row.where) && (
          // Where it happens when no provider says so: the failing span, or
          // the SDK observation's name.
          <Tooltip content={row.where} side="bottom" align="start">
            <span className="min-w-0 truncate font-mono text-[11px] text-white/40 light:text-black/40">{row.where}</span>
          </Tooltip>
        )}
        {row.assignee && (
          <Tooltip content={`Assigned to ${row.assignee}`} side="bottom">
            <span className="flex min-w-0 items-center gap-1 text-[11px] text-white/45 light:text-black/45">
              <User className="size-3 shrink-0" />
              <span className="truncate">{row.assignee}</span>
            </span>
          </Tooltip>
        )}
        <GitHubRowMark link={row.github} />
        <RowLabels labels={row.labels ?? []} />
      </div>
    </div>
  )
}

function EventsCell({ row, previousComplete }: { row: Issue; previousComplete: boolean }) {
  const change = changeVsPrevious(row.count, row.previousCount, previousComplete, row.isNew)
  const label = changeLabel(change)
  const tone =
    change.kind === 'up' || change.kind === 'from-zero'
      ? row.isSpiking
        ? 'text-danger'
        : 'text-white/55 light:text-black/55'
      : 'text-white/35 light:text-black/35'
  return (
    <div className="text-right leading-tight" title={`${Number(row.count).toLocaleString('en-US')} events${previousComplete && !row.isNew ? `, ${Number(row.previousCount).toLocaleString('en-US')} in the previous window` : ''}`}>
      <div className="font-mono text-sm font-semibold text-white/85 light:text-black/85">{formatCount(Number(row.count))}</div>
      {label && <div className={`mt-0.5 font-mono text-[10px] ${tone}`}>{label}</div>}
    </div>
  )
}
