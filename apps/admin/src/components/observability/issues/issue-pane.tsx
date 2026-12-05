/**
 * One issue, read top to bottom: what broke in plain words, how much, what
 * is wrong and how to fix it, where it failed as the evidence, then the
 * reference tabs. The same pane is the right side of the Issues split view
 * and the whole of the full-page route.
 *
 * The route owns the window (one clock for the list and the pane) and the
 * view controls; the pane takes the resolved window and never resolves one
 * of its own.
 */
import { useEffect, useRef, useState } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import { DiagnosisSource, IssueStatus, type Issue } from '@everstack/proto/everstack/issues/v1/issues_pb'
import { useIssue, useIssueExplanation, useUpdateIssueStatus } from '@/hooks/observability/use-issues'
import { useSession } from '@/hooks/auth/use-auth'
import { useAskAssistant } from '@/components/layout/shell/ask-palette'
import { issueStatusLabel } from '@/components/observability/issue-status-badge'
import { timestampToMillis } from '@/components/observability/metrics/buckets'
import { RANGE_PRESETS, type TimeWindow } from '@/components/observability/metrics/time-window'
import { issueAssistantPrompt } from './assistant-context'
import { spanChain } from './diagnosis'
import { IssuesErrorState, IssuesPageState } from './issue-states'
import { IssueEyebrow, IssueImpact, IssuePanelNavigation, IssueTitle, type PaneNav } from './issue-pane-header'
import { IssuePaneTabs, type PaneTab } from './issue-pane-tabs'
import { contextSearch, detailView, issueSignals, shortAgo, type IssuesContext } from './model'
import { WhatsWrong } from './whats-wrong'
import { StackTrace, WhereItFailed } from './where-it-failed'

const { Button } = ui

function rangeWords(range: string): string {
  const preset = RANGE_PRESETS.find((p) => p.key === range)
  return preset ? `the last ${preset.label}` : 'this window'
}

function iso(ms: number | null): string | undefined {
  return ms && ms > 0 ? new Date(ms).toISOString() : undefined
}

function PaneSkeleton({ withHeader }: { withHeader: boolean }) {
  const bar = 'rounded bg-[var(--es-skel)]'
  return (
    <div aria-busy="true" aria-label="Loading issue" className="w-full animate-pulse motion-reduce:animate-none">
      {withHeader && (
        <div className="mt-2.5 space-y-3">
          <div className={cn(bar, 'h-6 w-2/3')} />
          <div className={cn(bar, 'h-3.5 w-5/6')} />
        </div>
      )}
      <div className="mt-5 flex gap-3">
        <div className={cn(bar, 'h-4 w-1/5')} />
        <div className={cn(bar, 'h-4 w-1/4')} />
      </div>
      <div className="mt-[26px] space-y-3">
        <div className={cn(bar, 'h-4 w-28')} />
        {['w-full', 'w-4/5', 'w-2/3'].map(width => (
          <div key={width} className="grid grid-cols-[104px_minmax(0,1fr)] items-center @max-md:grid-cols-1 @max-md:gap-1.5">
            <div className={cn(bar, 'h-3 w-20')} />
            <div className={cn(bar, 'h-3.5', width)} />
          </div>
        ))}
      </div>
      <div className="mt-[26px] space-y-3">
        <div className={cn(bar, 'h-4 w-32')} />
        <div className={cn(bar, 'h-3.5 w-3/4')} />
        <div className={cn(bar, 'h-3.5 w-1/2')} />
      </div>
      <div className="mt-[26px] flex gap-3 border-b border-[var(--es-edge)] pb-3">
        {['w-14', 'w-16', 'w-12'].map(width => <div key={width} className={cn(bar, 'h-4', width)} />)}
      </div>
      <div className="mt-4 space-y-3">
        <div className={cn(bar, 'h-3.5 w-2/3')} />
        <div className={cn(bar, 'h-3.5 w-1/2')} />
      </div>
    </div>
  )
}

export function IssuePane({
  fingerprint,
  mode,
  context,
  window: win,
  from,
  to,
  seed,
  nav,
  onShow30Days,
}: {
  fingerprint: string
  mode: 'split' | 'page'
  /** The list's context: range, status, search and filters. */
  context: IssuesContext
  /** The route's resolved window. */
  window: TimeWindow
  from: Date
  to: Date
  /** The list's row for this issue, shown at once while the detail loads. */
  seed?: Issue
  /** Split view only: previous, next and close. */
  nav?: PaneNav
  /** Widens the window to 30 days, offered when the issue is not in this one. */
  onShow30Days: () => void
}) {
  const navigate = useNavigate()
  const update = useUpdateIssueStatus()
  const session = useSession()
  const sessionUser = (session.data as { user?: { user?: { id?: string; email?: string } } } | undefined)?.user?.user
  const me = sessionUser?.email
  const signedIn = !!sessionUser?.id

  const detail = useIssue(fingerprint, { from, to })
  const data = detail.data
  const view = detailView({ isPending: detail.isPending, isError: detail.isError, data })
  const explained = useIssueExplanation(fingerprint)

  // The assistant's agent is looked up on the first ask, never on page load:
  // the lookup creates it when missing, and it counts toward the plan.
  const { ask } = useAskAssistant(false)
  const [asking, setAsking] = useState(false)

  // The open tab is the pane's, not the tabs': the tabs unmount while the
  // next issue loads, and triage stays on one view while moving with j / k.
  const [tab, setTab] = useState<PaneTab>('details')

  // A new issue starts at its top.
  const scroller = useRef<HTMLDivElement>(null)
  useEffect(() => {
    scroller.current?.scrollTo({ top: 0 })
  }, [fingerprint])

  const period = RANGE_PRESETS.find((p) => p.key === context.range)?.label ?? 'window'
  const back = contextSearch(context)
  // relative: the frame is the containing block for anything absolutely
  // positioned inside it (sr-only labels, copy buttons). Without it they
  // resolve against the viewport, escape every overflow clip, and make the
  // document itself taller than the window, so scrolling past the end of the
  // pane scrolls the whole console up under the top bar.
  const frame = cn('@container relative min-h-0 flex-1 overflow-auto [scrollbar-gutter:stable]', mode === 'split' ? 'px-5 pt-3 pb-10 max-md:px-3' : 'px-10 pt-4 pb-12 max-md:px-4')
  const column = mode === 'page' ? 'mx-auto max-w-[860px]' : 'w-full min-w-0'

  const headerIssue = data?.issue ?? (view === 'loading' ? seed : undefined)
  const panelHeader = mode === 'split' && (
    <header data-slot="sheet-toolbar" className="flex shrink-0 items-center gap-2 border-b border-[var(--es-edge)] px-4">
      {headerIssue ? <IssueEyebrow issue={headerIssue} /> : (
        <div className="min-w-0 flex-1">
          {view === 'loading' && <div aria-hidden className="h-3 w-1/3 animate-pulse rounded bg-[var(--es-skel)] motion-reduce:animate-none" />}
        </div>
      )}
      {nav && <IssuePanelNavigation fingerprint={fingerprint} context={context} nav={nav} />}
    </header>
  )

  if (view !== 'ready' || !data?.issue) {
    const loadingIssue = view === 'loading' ? seed : undefined
    const wayOut = mode === 'page' && (
      <Button asChild variant="outline" size="sm" className="h-8">
        <Link to="/observability/issues" search={back}>Back to issues</Link>
      </Button>
    )
    return (
      <section aria-label="Issue" className="flex min-h-0 min-w-0 flex-1 flex-col">
        {panelHeader}
        <div ref={scroller} className={frame}>
          <div className={column}>
            {view === 'loading' &&
              (loadingIssue ? (
                <>
                  {mode === 'page' && <IssueEyebrow issue={loadingIssue} />}
                  <IssueTitle
                    issue={loadingIssue}
                    headline={loadingIssue.diagnosis?.headline ?? ''}
                    rawError={loadingIssue.title}
                    me={me}
                    pending
                    onStatus={() => {}}
                    onAssign={() => {}}
                  />
                  <PaneSkeleton withHeader={false} />
                </>
              ) : (
                <PaneSkeleton withHeader />
              ))}
            {view === 'error' && (
              <IssuesErrorState title="Could not load this issue" error={detail.error} onRetry={() => void detail.refetch()}>
                {wayOut}
              </IssuesErrorState>
            )}
            {view === 'unknown' && (
              <IssuesPageState
                icon="lucide:search-x"
                title="Issue not found"
                body={`There are no events or triage history for this issue in ${rangeWords(context.range)}. Events are kept for 30 days.`}
              >
                {context.range !== '30d' && (
                  <Button variant="outline" size="sm" className="h-8" onClick={onShow30Days}>
                    Show the last 30 days
                  </Button>
                )}
                {wayOut}
              </IssuesPageState>
            )}
          </div>
        </div>
      </section>
    )
  }

  const issue = data.issue
  const event = data.latestEvent
  const breadcrumbs = data.breadcrumbs ?? []
  const stacktrace = data.stacktrace ?? ''
  // A rule's diagnosis comes with the issue; an AI explanation is this session's.
  const diagnosis = issue.diagnosis ?? explained
  const rawError = event?.message || issue.title || issue.signature
  const eventAt = timestampToMillis(event?.timestamp)

  const setStatus = (status: IssueStatus) =>
    update.mutate({ fingerprint: issue.fingerprint, status, signature: issue.signature, title: issue.title })
  // Status left out: an assignment keeps the stored status, so a regressed
  // issue stays regressed.
  const assign = (assignee: string) =>
    update.mutate({ fingerprint: issue.fingerprint, signature: issue.signature, title: issue.title, assignee })

  // Drill-downs carry the issue's window, as the Metrics page does.
  const openTrace = (traceId: string) =>
    navigate({
      to: '/observability/traces',
      search: { live: 'false', range: 'custom', from: win.start, to: win.end, trace: traceId },
    })

  const askAssistant = async () => {
    if (asking) return
    setAsking(true)
    try {
      await ask(
        issueAssistantPrompt({
          fingerprint: issue.fingerprint,
          headline: diagnosis?.headline || issue.title || issue.signature,
          rawError,
          where: issue.where,
          provider: issue.provider,
          model: issue.model,
          status: [issueStatusLabel(issue.status), ...issueSignals(issue).filter((s) => s !== 'regressed')].join(', '),
          events: Number(issue.count),
          users: Number(data.users ?? 0),
          sessions: Number(data.sessions ?? 0),
          windowText: rangeWords(context.range),
          firstSeen: iso(timestampToMillis(issue.firstSeen)),
          lastSeen: iso(timestampToMillis(issue.lastSeen)),
          traceId: event?.traceId,
          spans: spanChain(breadcrumbs).map((r) => ({
            name: r.crumb.name,
            error: r.state === 'error',
            message: r.crumb.statusMessage,
            passedUpFrom: r.passedUpFrom,
          })),
          diagnosis: diagnosis
            ? {
                source: diagnosis.source === DiagnosisSource.AI ? 'ai' : 'rule',
                model: diagnosis.model,
                whatHappened: diagnosis.whatHappened,
                likelyCause: diagnosis.likelyCause,
                causeNote: diagnosis.causeNote,
                fix: diagnosis.fix,
              }
            : undefined,
        }),
      )
    } finally {
      setAsking(false)
    }
  }

  return (
    <section aria-label="Issue" className="flex min-h-0 min-w-0 flex-1 flex-col">
      {panelHeader}
      <div ref={scroller} className={frame}>
        <div className={column}>
          {mode === 'page' && <IssueEyebrow issue={issue} />}
          <IssueTitle
            issue={issue}
            headline={diagnosis?.headline ?? ''}
            rawError={rawError}
            me={me}
            pending={update.isPending}
            onStatus={setStatus}
            onAssign={assign}
          />
          <IssueImpact issue={issue} data={data} period={period} stale={detail.isPlaceholderData} />

          <div className="mt-[26px] space-y-[26px]">
            <WhatsWrong
              // Per issue: an explanation in flight or failed belongs to the issue it was asked for.
              key={issue.fingerprint}
              fingerprint={issue.fingerprint}
              diagnosis={diagnosis}
              window={{ from, to }}
              onAskAssistant={() => void askAssistant()}
              asking={asking}
            />
            <WhereItFailed
              event={event}
              crumbs={breadcrumbs}
              eventAgo={shortAgo(eventAt)}
              onOpenTrace={event?.traceId ? () => void openTrace(event.traceId) : undefined}
            />
            {stacktrace && <StackTrace trace={stacktrace} />}
            <IssuePaneTabs
              issue={issue}
              data={data}
              tab={tab}
              onTabChange={setTab}
              canComment={signedIn}
              onOpenTrace={(traceId) => void openTrace(traceId)}
            />
          </div>
        </div>
      </div>
    </section>
  )
}
