import { Link, useLocation, useSearch } from '@tanstack/react-router'
import { Button, Tooltip, TooltipProvider } from '@everstack/ui/components'
import { Check, BellOff, RotateCcw, Bell } from 'lucide-react'
import { type ActionGroup } from '@/components/layout/topbar/types'
import { useCachedIssue, useUpdateIssueStatus } from '@/hooks/observability/use-issues'
import { contextSearch, detailView, issuesContextSchema, triageActions } from '@/components/observability/issues/model'
import { IssueStatus } from '@everstack/proto/everstack/issues/v1/issues_pb'
import { replayMask } from '@/lib/replay-privacy'

// The page owns the window and loads the issue; these widgets read the
// newest loaded detail from the query cache, so they never resolve a window
// of their own that drifts from the page's.
function useIssueFingerprint(): string {
  const { pathname } = useLocation()
  return pathname.split('/').filter(Boolean).pop() ?? ''
}

function IssueBreadcrumb() {
  const fingerprint = useIssueFingerprint()
  const raw = useSearch({ strict: false })
  const context = contextSearch(issuesContextSchema.parse(raw ?? {}))
  const data = useCachedIssue(fingerprint)
  const title = data?.issue?.title || data?.issue?.signature || fingerprint.slice(0, 16)
  return (
    <div className="flex min-w-0 items-center gap-1.5">
      <Link
        to="/observability/issues"
        search={context}
        className="text-sm font-normal text-brand-main-300 transition-colors hover:text-white/80 light:hover:text-black/80"
      >
        Issues
      </Link>
      <span className="text-sm text-brand-main-400">/</span>
      {data ? (
        // The topbar sits outside the masked <main>, so the title is masked here.
        <TooltipProvider>
          <Tooltip content={title} side="bottom" align="start">
            <span {...replayMask} className="max-w-[420px] truncate text-sm font-normal text-white light:text-brand-main-50">
              {title}
            </span>
          </Tooltip>
        </TooltipProvider>
      ) : (
        <span className="inline-block h-4 w-32 animate-pulse rounded bg-white/10 light:bg-black/10" />
      )}
    </div>
  )
}

const OUTLINE =
  'gap-1 border-brand-main-600 bg-brand-main-800 text-brand-main-100 hover:bg-brand-main-700 hover:text-white light:hover:text-brand-main-50'

function IssueActions() {
  const fingerprint = useIssueFingerprint()
  const data = useCachedIssue(fingerprint)
  const update = useUpdateIssueStatus()
  const issue = data?.issue
  // An unknown fingerprint has nothing to triage, and an update would store
  // a state row with no title.
  if (!issue || detailView({ isPending: false, isError: false, data }) !== 'ready') return null

  const apply = (status: IssueStatus) =>
    update.mutate({ fingerprint: issue.fingerprint, status, signature: issue.signature, title: issue.title })
  const actions = triageActions(issue.status)

  return (
    <div className="flex items-center gap-2">
      {actions.includes('resolve') && (
        <Button variant="outline" className={OUTLINE} disabled={update.isPending} onClick={() => apply(IssueStatus.RESOLVED)}>
          <Check className="size-3.5" />
          Resolve
        </Button>
      )}
      {actions.includes('ignore') && (
        <Button variant="ghost" className="gap-1 text-white/70 light:text-black/70" disabled={update.isPending} onClick={() => apply(IssueStatus.IGNORED)}>
          <BellOff className="size-3.5" />
          Ignore
        </Button>
      )}
      {actions.includes('reopen') && (
        <Button variant="outline" className={OUTLINE} disabled={update.isPending} onClick={() => apply(IssueStatus.UNRESOLVED)}>
          <RotateCcw className="size-3.5" />
          Reopen
        </Button>
      )}
      {actions.includes('unignore') && (
        <Button variant="outline" className={OUTLINE} disabled={update.isPending} onClick={() => apply(IssueStatus.UNRESOLVED)}>
          <Bell className="size-3.5" />
          Stop ignoring
        </Button>
      )}
    </div>
  )
}

export const ObservabilityIssueDetailActions: ActionGroup[] = [
  { title: <IssueBreadcrumb /> },
  {
    actions: [{ type: 'custom', key: 'issue-actions', label: 'Issue actions', component: IssueActions }],
  },
]
