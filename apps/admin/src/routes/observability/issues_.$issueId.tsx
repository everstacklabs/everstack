import { useCallback } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { useIsFetching } from '@tanstack/react-query'
import { ui } from '@everstack/ui'
import { ISSUES_KEY } from '@/hooks/observability/use-issues'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { IssuePane } from '@/components/observability/issues/issue-pane'
import { IssuesViewControls } from '@/components/observability/issues/issues-toolbar'
import { useIssuesWindow } from '@/components/observability/issues/use-issues-window'
import { contextSearch, issuesContextSchema, type IssuesContext } from '@/components/observability/issues/model'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { DetailHeading } from '@/components/layout/shell/toolbar-controls'

const { TooltipProvider } = ui

// One issue as a page: the same pane the split view shows, at full width,
// for links and for reading without the list. It takes the list's search
// params as-is, so the window and filters survive list -> page -> back.
export const Route = createFileRoute('/observability/issues_/$issueId')({
  component: IssuePage,
  validateSearch: issuesContextSchema,
})

function IssuePage() {
  const { issueId } = Route.useParams()
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  const { window: win, from, to, refresh } = useIssuesWindow(search.range, search.from, search.to)
  const fetching = useIsFetching({ queryKey: [...ISSUES_KEY, 'detail', issueId] }) > 0

  const update = useCallback(
    (patch: Partial<IssuesContext>) => navigate({ search: (prev) => ({ ...prev, ...patch }), replace: true }),
    [navigate],
  )
  const show30Days = useCallback(() => update({ range: '30d', from: undefined, to: undefined }), [update])

  return (
    <TooltipProvider>
      <div className="flex h-full min-h-0 w-full flex-col overflow-hidden">
        <PageTabsTrailing>
          <IssuesViewControls
            range={search.range}
            from={search.from}
            to={search.to}
            isFetching={fetching}
            onRangeChange={(range) => update({ range, from: undefined, to: undefined })}
            onCustomRangeChange={(r) => update({ range: 'custom', from: r.start.toISOString(), to: r.end.toISOString() })}
            onRefresh={refresh}
          />
        </PageTabsTrailing>
        {/* The way back keeps the list's window and filters, and reopens this issue there. */}
        <PageToolbar>
          <DetailHeading
            backTo="/observability/issues"
            backSearch={{ ...contextSearch(search), issue: issueId }}
            backLabel="Issues"
            title={issueId}
            mono
          />
        </PageToolbar>
        <IssuePane
          fingerprint={issueId}
          mode="page"
          context={search}
          window={win}
          from={from}
          to={to}
          onShow30Days={show30Days}
        />
      </div>
    </TooltipProvider>
  )
}
