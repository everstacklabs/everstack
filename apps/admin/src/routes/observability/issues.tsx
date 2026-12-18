import { Bug, FilterX } from 'lucide-react'
import { replayMask } from '@/lib/replay-privacy'
import { FloatingPanelContent } from '@/components/layout/shell/floating-panel'
import { startTransition, useCallback, useEffect, useMemo, useRef } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { useIssueLabels, useIssues } from '@/hooks/observability/use-issues'
import { useSession } from '@/hooks/auth/use-auth'
import { useKeyboardKeys } from '@/hooks/use-keyboard-key'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { IssueConnectSheet } from '@/components/observability/issue-connect-sheet'
import { RANGE_PRESETS } from '@/components/observability/metrics/time-window'
import { IssueList } from '@/components/observability/issues/issue-list'
import { IssuePane } from '@/components/observability/issues/issue-pane'
import {
  IssuesSearchInput,
  IssuesSortMenu,
  IssuesStatusTabs,
  IssuesViewControls,
  issueFilterDimensions,
} from '@/components/observability/issues/issues-toolbar'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { FilterMenu } from '@/components/layout/shell/toolbar-controls'
import { IssuesErrorState, IssuesListSkeleton, IssuesPageState } from '@/components/observability/issues/issue-states'
import { shortcutBlocked } from '@/components/observability/issues/shortcuts'
import { useIssuesWindow } from '@/components/observability/issues/use-issues-window'
import {
  CATEGORY_KEYS,
  CLEARED_FILTERS,
  PAGE_SIZE,
  SORT_TO_PROTO,
  STATUS_TAB_FILTER,
  STATUS_TAB_LABELS,
  assigneeFilter,
  contextSearch,
  formatTotal,
  hasListFilters,
  issuesListSchema,
  listView,
  pageInfo,
  statusTabCount,
  type IssuesListSearch,
} from '@/components/observability/issues/model'
import type { Issue } from '@everstack/proto/everstack/issues/v1/issues_pb'

const { Button, TooltipProvider } = ui

// `issue` (the open issue's fingerprint) belongs to this route alone: the
// full-page issue route validates the shared context schema, which drops it.
export const Route = createFileRoute('/observability/issues')({
  component: IssuesPage,
  validateSearch: issuesListSchema,
})

const EMPTY_ISSUES: Issue[] = []
const NAV_KEYS = ['j', 'k', '/']

function rangeLabel(range: string): string {
  const preset = RANGE_PRESETS.find((p) => p.key === range)
  return preset ? `the last ${preset.label}` : 'this window'
}

function IssuesPage() {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  const { window: win, from, to, refresh } = useIssuesWindow(search.range, search.from, search.to)

  const update = useCallback(
    (patch: Partial<IssuesListSearch>) =>
      navigate({ search: (prev) => ({ ...prev, ...patch }), replace: true }),
    [navigate],
  )
  // A new filter starts from the first page.
  const filter = useCallback((patch: Partial<IssuesListSearch>) => update({ ...patch, page: undefined }), [update])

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

  // ── The open issue ──
  const focusSearchOnClose = useRef(false)
  const selected = search.issue
  const selectedIndex = selected ? issues.findIndex((i) => i.fingerprint === selected) : -1
  // Opening an issue adds a history entry, so Back closes it; moving between
  // issues replaces it, so Back does not walk the whole triage.
  const open = useCallback(
    (fingerprint: string | undefined) =>
      startTransition(() => {
        void navigate({ search: (prev) => ({ ...prev, issue: fingerprint }), replace: !!fingerprint && !!selected })
      }),
    [navigate, selected],
  )
  const previous = selectedIndex > 0 ? issues[selectedIndex - 1] : undefined
  // With an issue open that is not on this page (a link, or one just
  // resolved out of the tab), "next" starts from the top.
  const next = selected && selectedIndex < issues.length - 1 ? issues[selectedIndex + 1] : undefined

  // j / k move through the list (k and j, as in the pane's tooltips), Esc
  // closes the open issue. j opens the first issue when none is open.
  useKeyboardKeys(NAV_KEYS, (key, event) => {
    if (shortcutBlocked(event, 'issue')) return
    if (key === '/') {
      if (!selected) return
      event.preventDefault()
      focusSearchOnClose.current = true
      open(undefined)
      return
    }
    const target = key === 'k' ? previous : selected ? next : issues[0]
    if (!target) return
    event.preventDefault()
    open(target.fingerprint)
  })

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

  const state = (() => {
    if (view === 'loading' || pastEnd) return <IssuesListSkeleton />
    if (view === 'error')
      return <IssuesErrorState title="Could not load issues" error={list.error} onRetry={() => void list.refetch()} />
    if (view === 'no-issues') {
      return (
        <IssuesPageState
          icon={Bug}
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
        <IssuesPageState icon={FilterX} title="No issues match these filters" body={message}>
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
    return undefined
  })()

  const filterDimensions = issueFilterDimensions({
    search,
    environments: data?.environments ?? [],
    providers: data?.providers ?? [],
    labels: workspaceLabels,
    canFilterMine: !!myEmail,
    summary: data?.summary,
    spikesKnown: previousComplete || !data,
    onChange: filter,
  })

  return (
    <TooltipProvider>
      <div className="flex h-full min-h-0 w-full flex-col overflow-hidden">

        <PageToolbar>
          <IssuesStatusTabs
            status={search.status}
            counts={counts}
            truncated={truncated}
            onChange={(status) => filter({ status })}
          />
        </PageToolbar>
        <PageTabsTrailing>
          <div className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5" {...replayMask}>
            <IssuesSearchInput value={search.q ?? ''} onChange={(q) => filter({ q: q || undefined })} />
            <FilterMenu
              compact
              dimensions={filterDimensions}
              onClearAll={() => filter({ ...CLEARED_FILTERS, q: search.q })}
            />
            <IssuesSortMenu value={search.sort} onChange={(sort) => filter({ sort })} />
            <IssuesViewControls
              range={search.range}
              from={search.from}
              to={search.to}
              isFetching={list.isFetching && !list.isPending}
              onRangeChange={(range) => filter({ range, from: undefined, to: undefined })}
              onCustomRangeChange={(r) => filter({ range: 'custom', from: r.start.toISOString(), to: r.end.toISOString() })}
              onRefresh={refresh}
            />
          </div>
        </PageTabsTrailing>
                <div className="flex min-h-0 flex-1">
          <IssueList
            issues={issues}
            selected={selected}
            sort={search.sort}
            wide
            usersUnavailable={usersUnavailable}
            previousComplete={previousComplete}
            truncated={truncated}
            total={data?.total ?? 0}
            page={page}
            usersAffected={data?.summary ? Number(data.summary.usersAffected) : undefined}
            state={state}
            onSelect={(fingerprint) => open(fingerprint)}
            onPage={(p) => update({ page: p > 1 ? p : undefined })}
          />
          <ui.Sheet open={!!selected} onOpenChange={(next) => { if (!next) open(undefined) }}>
            <FloatingPanelContent record="issue" aria-describedby={undefined}
              onCloseAutoFocus={(event) => {
                if (!focusSearchOnClose.current) return
                event.preventDefault()
                focusSearchOnClose.current = false
                document.querySelector<HTMLInputElement>('input[aria-label="Search issues"]')?.focus()
              }}
            >
              <ui.SheetTitle className="sr-only">Issue details</ui.SheetTitle>
              {selected && <IssuePane
              fingerprint={selected}
              mode="split"
              context={contextSearch(search)}
              window={win}
              from={from}
              to={to}
              seed={selectedIndex >= 0 ? issues[selectedIndex] : undefined}
              nav={{
                onPrevious: previous ? () => open(previous.fingerprint) : undefined,
                onNext: next ? () => open(next.fingerprint) : undefined,
                onClose: () => open(undefined),
              }}
              onShow30Days={() => filter({ range: '30d', from: undefined, to: undefined })}
            />}
            </FloatingPanelContent>
          </ui.Sheet>
        </div>
      </div>
    </TooltipProvider>
  )
}
