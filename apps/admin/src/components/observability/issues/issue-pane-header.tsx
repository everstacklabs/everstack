/**
 * The top of the issue pane: the line above the title (signal, first seen,
 * where, and the split view's own controls), the headline with the raw error
 * under it, the triage actions beside it, and the impact line with its small
 * trend. Colour is only ever a signal: red for a spike, amber for a
 * regression, violet for new.
 */
import { useState, type ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { Bell, BellOff, Check, ChevronDown, ChevronLeft, ChevronUp, Maximize2, RotateCcw, User, UserMinus, X } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { IssueStatus, type GetIssueResponse, type Issue } from '@everstack/proto/everstack/issues/v1/issues_pb'
import { QUIET_ICON_BUTTON } from '@/components/traces/saved-views'
import { formatProviderName } from '@/components/providers/provider-icon'
import { formatCount } from '@/components/observability/metrics/format'
import { timestampToMillis } from '@/components/observability/metrics/buckets'
import { signalMeta } from '@/components/observability/issue-status-badge'
import { IssueMiniTrend } from './issue-mini-trend'
import {
  changeVsPrevious,
  contextSearch,
  impactComparison,
  intervalMs,
  issueSignals,
  shortAgo,
  triageActions,
  type IssuesContext,
  type Signal,
} from './model'
import { CopyButton, DiagnosisText, QUIET_ACTION } from './pane-ui'

const { Button, Tooltip } = ui

export type PaneNav = {
  onPrevious?: () => void
  onNext?: () => void
  onClose: () => void
}

const SIGNAL_TEXT: Record<Signal, string> = {
  spiking: 'text-danger',
  regressed: 'text-warning',
  new: 'text-[var(--es-info)]',
}

function Sep() {
  return (
    <span aria-hidden className="text-brand-main-450/60">
      ·
    </span>
  )
}

function initials(email: string): string {
  const name = email.split('@')[0] ?? email
  const parts = name.split(/[._\-\s]+/).filter(Boolean)
  const letters = parts.length > 1 ? `${parts[0]![0]}${parts[1]![0]}` : name.slice(0, 2)
  return letters.toUpperCase()
}

/** The line above the title. */
export function IssueEyebrow({
  issue,
  mode,
  context,
  nav,
}: {
  issue: Issue
  mode: 'split' | 'page'
  /** The list's context, carried by "Open as a page" and the way back. */
  context: IssuesContext
  nav?: PaneNav
}) {
  const signals = issueSignals(issue)
  const firstSeen = timestampToMillis(issue.firstSeen)
  const resolvedAt = timestampToMillis(issue.resolvedAt)
  const carried = contextSearch(context)
  const extraProviders = Math.max(0, issue.providers.length - 1)

  return (
    <div className="flex min-h-7 items-center gap-2 text-[12.5px] text-brand-main-400">
      <div className="flex min-w-0 flex-1 items-center gap-2 overflow-hidden whitespace-nowrap">
        {mode === 'page' && (
          <>
            <Link
              to="/observability/issues"
              search={{ ...carried, issue: issue.fingerprint }}
              className="-ml-1 inline-flex shrink-0 items-center gap-0.5 rounded-sm text-brand-main-200 outline-none transition-colors hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
            >
              <ChevronLeft className="size-3.5 text-brand-main-400" />
              Issues
            </Link>
            <Sep />
          </>
        )}
        {signals.map((s) => (
          <Tooltip key={s} content={signalMeta(s).hint} side="bottom" align="start">
            <span className={cn('inline-flex shrink-0 cursor-default items-center gap-2 font-medium', SIGNAL_TEXT[s])}>
              <span aria-hidden className={cn('size-[7px] rounded-full', signalMeta(s).dot)} />
              {signalMeta(s).label}
            </span>
          </Tooltip>
        ))}
        {issue.status === IssueStatus.RESOLVED && (
          <span className="shrink-0 font-medium text-brand-main-200">Resolved{resolvedAt ? ` ${shortAgo(resolvedAt)}` : ''}</span>
        )}
        {issue.status === IssueStatus.IGNORED && <span className="shrink-0 font-medium text-brand-main-200">Ignored</span>}
        {issue.status === IssueStatus.REGRESSED && resolvedAt ? (
          <span className="shrink-0">resolved {shortAgo(resolvedAt)}, then seen again</span>
        ) : null}
        {firstSeen ? <span className="shrink-0">first seen {shortAgo(firstSeen)}</span> : null}
        {(issue.provider || issue.where) && <Sep />}
        {issue.provider ? (
          <span className="min-w-0 truncate">
            <span className="font-mono text-xs text-brand-main-200">{[issue.provider, issue.model].filter(Boolean).join(' · ')}</span>
            {extraProviders > 0 && (
              <Tooltip content={issue.providers.map(formatProviderName).join(', ')} side="bottom">
                <span className="ml-2 cursor-default">
                  +{extraProviders} {extraProviders === 1 ? 'provider' : 'providers'}
                </span>
              </Tooltip>
            )}
          </span>
        ) : (
          issue.where && <span className="min-w-0 truncate font-mono text-xs text-brand-main-200">{issue.where}</span>
        )}
        {issue.assignee && (
          <>
            <Sep />
            <Tooltip content={`Assigned to ${issue.assignee}`} side="bottom">
              <span className="inline-flex min-w-0 cursor-default items-center gap-1.5">
                <span
                  aria-hidden
                  className="inline-grid size-[18px] shrink-0 place-items-center rounded-full bg-brand-main-100 text-[9px] font-semibold text-brand-main-950"
                >
                  {initials(issue.assignee)}
                </span>
                <span className="truncate">{issue.assignee.split('@')[0]}</span>
              </span>
            </Tooltip>
          </>
        )}
      </div>
      {mode === 'split' && nav && (
        <div className="-mr-1 flex shrink-0 items-center gap-0.5">
          <Tooltip content="Previous issue (K)">
            <button type="button" aria-label="Previous issue" disabled={!nav.onPrevious} onClick={nav.onPrevious} className={cn(QUIET_ICON_BUTTON, 'disabled:pointer-events-none disabled:opacity-40')}>
              <ChevronUp className="size-3.5" />
            </button>
          </Tooltip>
          <Tooltip content="Next issue (J)">
            <button type="button" aria-label="Next issue" disabled={!nav.onNext} onClick={nav.onNext} className={cn(QUIET_ICON_BUTTON, 'disabled:pointer-events-none disabled:opacity-40')}>
              <ChevronDown className="size-3.5" />
            </button>
          </Tooltip>
          <Tooltip content="Open as a page">
            <Link
              to="/observability/issues/$issueId"
              params={{ issueId: issue.fingerprint }}
              search={carried}
              aria-label="Open as a page"
              className={QUIET_ICON_BUTTON}
            >
              <Maximize2 className="size-3.5" />
            </Link>
          </Tooltip>
          <Tooltip content="Close (Esc)">
            <button type="button" aria-label="Close" onClick={nav.onClose} className={QUIET_ICON_BUTTON}>
              <X className="size-3.5" />
            </button>
          </Tooltip>
        </div>
      )}
    </div>
  )
}

/**
 * The raw error under a headline: one muted line that opens to the whole
 * message on click, with copy. Customer text, so it is only ever visible
 * text, never an attribute.
 */
function RawError({ text }: { text: string }) {
  const [open, setOpen] = useState(false)
  return (
    <div className="mt-1.5 flex min-w-0 items-start gap-1.5">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
        className={cn(
          'min-w-0 rounded-sm text-left font-mono text-[12.5px] leading-6 text-brand-main-400 outline-none transition-colors hover:text-brand-main-200 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]',
          open ? 'break-words whitespace-pre-wrap' : 'truncate',
        )}
      >
        {text}
        <span className="sr-only">{open ? ' (show less)' : ' (show the whole error)'}</span>
      </button>
      <CopyButton value={text} label="Copy error" />
    </div>
  )
}

/** A title past this length is clamped to three lines, with the whole error on the line below. */
const LONG_TITLE = 160

const TRIAGE_BUTTON = 'h-[30px] gap-1.5 px-2.5 text-[13px]'

/** Headline, raw error and the triage actions. */
export function IssueTitle({
  issue,
  headline,
  rawError,
  me,
  pending,
  onStatus,
  onAssign,
}: {
  issue: Issue
  /** The diagnosis headline; empty when no rule or explanation names the error. */
  headline: string
  /** The latest event's message, or the issue title. */
  rawError: string
  /** The signed-in user's email. */
  me?: string
  pending: boolean
  onStatus: (status: IssueStatus) => void
  onAssign: (assignee: string) => void
}) {
  const actions = triageActions(issue.status)
  const title = issue.title || issue.signature || '(no message)'
  // Without a headline the title is the error itself: the line under it only
  // appears when the latest event says more than the title shows, because it
  // differs or because the title is long enough to be cut.
  const showRaw = headline ? rawError !== '' : rawError !== '' && (rawError !== title || title.length > LONG_TITLE)

  return (
    <div className="mt-2.5 grid grid-cols-1 items-start gap-x-7 @3xl:grid-cols-[minmax(0,1fr)_auto]">
      <h2 className="min-w-0 text-[21px] leading-[1.36] font-semibold tracking-[-0.012em] text-pretty text-brand-main-50">
        {headline ? (
          <DiagnosisText text={headline} codeClassName="text-[0.88em] font-medium tracking-[-0.01em]" />
        ) : (
          // Clamped only when the whole error follows on the line below.
          <span className={cn('[overflow-wrap:anywhere]', showRaw && 'line-clamp-3')}>
            {title}
            {!showRaw && <CopyButton value={title} label="Copy error" className="ml-1.5 align-[-4px]" />}
          </span>
        )}
      </h2>
      {/* The raw error runs the pane's full width, under the headline and the actions. */}
      {showRaw && (
        <div className="min-w-0 @3xl:order-3 @3xl:col-span-2">
          <RawError text={rawError} />
        </div>
      )}
      <div className="mt-3 -ml-2.5 flex flex-wrap items-center gap-1 @3xl:order-2 @3xl:mt-0 @3xl:ml-0 @3xl:pt-0.5">
        {issue.assignee ? (
          <button type="button" className={QUIET_ACTION} disabled={pending} onClick={() => onAssign('')}>
            <UserMinus />
            Unassign
          </button>
        ) : (
          <button type="button" className={QUIET_ACTION} disabled={pending || !me} onClick={() => me && onAssign(me)}>
            <User />
            Assign to me
          </button>
        )}
        {actions.includes('ignore') && (
          <button type="button" className={QUIET_ACTION} disabled={pending} onClick={() => onStatus(IssueStatus.IGNORED)}>
            <BellOff />
            Ignore
          </button>
        )}
        {actions.includes('resolve') && (
          <Button size="sm" className={cn(TRIAGE_BUTTON, 'ml-1')} disabled={pending} onClick={() => onStatus(IssueStatus.RESOLVED)}>
            <Check className="size-3.5" />
            Resolve
          </Button>
        )}
        {actions.includes('reopen') && (
          <Button variant="outline" size="sm" className={cn(TRIAGE_BUTTON, 'ml-1')} disabled={pending} onClick={() => onStatus(IssueStatus.UNRESOLVED)}>
            <RotateCcw className="size-3.5" />
            Reopen
          </Button>
        )}
        {actions.includes('unignore') && (
          <Button variant="outline" size="sm" className={cn(TRIAGE_BUTTON, 'ml-1')} disabled={pending} onClick={() => onStatus(IssueStatus.UNRESOLVED)}>
            <Bell className="size-3.5" />
            Stop ignoring
          </Button>
        )}
      </div>
    </div>
  )
}

function Figure({ children }: { children: ReactNode }) {
  return <b className="font-semibold text-brand-main-50 tabular-nums">{children}</b>
}

function plural(n: number, one: string, many: string): string {
  return n === 1 ? one : many
}

/** Who is hurt, how often, how that moved, and the window's trend. */
export function IssueImpact({
  issue,
  data,
  period,
  stale,
}: {
  issue: Issue
  data: GetIssueResponse
  /** The window in short form ("24h"), or "window" for a custom range. */
  period: string
  /** The figures still belong to the previous window while the new one loads. */
  stale: boolean
}) {
  const events = Number(issue.count)
  const users = Number(data.users ?? 0)
  const sessions = Number(data.sessions ?? 0)
  const previousComplete = data.previousWindowComplete ?? false
  const change = changeVsPrevious(issue.count, issue.previousCount, previousComplete, issue.isNew)
  const comparison = impactComparison(change, period, { isNew: issue.isNew, previousComplete })
  const missing = events > 0 ? [users === 0 ? 'user' : '', sessions === 0 ? 'session' : ''].filter(Boolean) : []

  const points = data.trend ?? []
  const first = timestampToMillis(points[0]?.timestamp)
  const last = timestampToMillis(points[points.length - 1]?.timestamp)
  const step = intervalMs(data.interval)

  const exact = [
    `${events.toLocaleString('en-US')} ${plural(events, 'event', 'events')}`,
    users > 0 ? `${users.toLocaleString('en-US')} ${plural(users, 'user', 'users')}` : '',
    sessions > 0 ? `${sessions.toLocaleString('en-US')} ${plural(sessions, 'session', 'sessions')}` : '',
    previousComplete && !issue.isNew ? `${Number(issue.previousCount).toLocaleString('en-US')} events in the previous ${period}` : '',
  ]
    .filter(Boolean)
    .join(' · ')

  return (
    <div className={cn('mt-[18px] flex flex-wrap items-center gap-x-[18px] gap-y-2 text-sm text-brand-main-300 transition-opacity', stale && 'opacity-50')}>
      <Tooltip content={exact} side="bottom" align="start">
        <p className="min-w-0">
          <Figure>{formatCount(events)}</Figure> {plural(events, 'event', 'events')}
          {users > 0 && (
            <>
              {' '}
              from <Figure>{formatCount(users)}</Figure> {plural(users, 'user', 'users')}
            </>
          )}
          {sessions > 0 && (
            <>
              {' '}
              in <Figure>{formatCount(sessions)}</Figure> {plural(sessions, 'session', 'sessions')}
            </>
          )}
          {missing.length > 0 && (
            <>
              {' '}
              <Sep /> no {missing.join(' or ')} ids on these events
            </>
          )}
          {(comparison.delta || comparison.text) && (
            <>
              {' '}
              <Sep />{' '}
              {comparison.delta && (
                <span className={cn('font-mono text-[13px] font-semibold', issue.isSpiking ? 'text-danger' : 'text-brand-main-100')}>{comparison.delta}</span>
              )}{' '}
              <span className={comparison.delta ? undefined : 'text-brand-main-450'}>{comparison.text}</span>
            </>
          )}
        </p>
      </Tooltip>
      {first !== null && last !== null && (
        <div className="ml-auto flex shrink-0 items-end gap-2 font-mono text-[11.5px] text-brand-main-450">
          <IssueMiniTrend
            counts={points.map((p) => Number(p.count))}
            from={new Date(first)}
            to={new Date(last + step)}
            tone={issue.isSpiking ? 'spiking' : issue.isNew ? 'new' : 'neutral'}
          />
          {period === 'window' ? '' : period}
        </div>
      )}
    </div>
  )
}
