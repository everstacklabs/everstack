/**
 * The issue list: the inbox of the Issues page. Each row is the headline
 * (the plain-language one when a rule names the error, the raw error
 * otherwise), one quiet line of context (signal, where, last seen) and the
 * number the list is ordered by. It is the whole page until an issue is
 * opened, then the narrow column beside the open issue.
 */
import { useEffect, useRef, type ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { ChevronLeft, ChevronRight } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { IssueStatus, type Issue } from '@everstack/proto/everstack/issues/v1/issues_pb'
import { formatCount } from '@/components/observability/metrics/format'
import { timestampToMillis } from '@/components/observability/metrics/buckets'
import { QUIET_ICON_BUTTON } from '@/components/traces/saved-views'
import { issueStatusLabel, signalMeta } from '@/components/observability/issue-status-badge'
import { plainDiagnosisText } from './diagnosis'
import { GitHubRowMark } from './issue-github'
import {
  changeLabel,
  changeVsPrevious,
  formatTotal,
  issueSignals,
  rowNumber,
  shortAgo,
  whereLine,
  type PageInfo,
  type Signal,
  type SortKey,
} from './model'

const { Tooltip } = ui

const SIGNAL_TEXT: Record<Signal, string> = {
  spiking: 'text-danger',
  regressed: 'text-warning',
  new: 'text-[var(--es-info)]',
}

/**
 * With the page to itself the list keeps a reading measure, so a row's
 * headline, context and number stay one unit instead of the number sitting
 * across the whole panel. The header and footer keep the same measure, so
 * the sort label still heads the number column.
 */
const WIDE_MEASURE = 'w-full max-w-[1000px]'

function Dot() {
  return <span aria-hidden> · </span>
}

/** The quiet line under a row's headline. */
function ContextLine({
  row,
  sort,
  wide,
  previousComplete,
}: {
  row: Issue
  sort: SortKey
  wide: boolean
  previousComplete: boolean
}) {
  const parts: ReactNode[] = []
  const signals = issueSignals(row)
  if (signals.length > 0) {
    const change = changeVsPrevious(row.count, row.previousCount, previousComplete, row.isNew)
    parts.push(
      <span key="signal" className="font-medium">
        {signals.map((s, i) => (
          <span key={s} className={SIGNAL_TEXT[s]}>
            {i > 0 && ' '}
            {signalMeta(s).label}
            {/* How far it jumped, for a spike. */}
            {s === 'spiking' && change.kind === 'up' && ` ${changeLabel(change)}`}
          </span>
        ))}
      </span>,
    )
  }
  // Unresolved is the default and regressed has its signal; only other states are named.
  if (row.status === IssueStatus.RESOLVED || row.status === IssueStatus.IGNORED) {
    parts.push(
      <span key="status" className="text-brand-main-300">
        {issueStatusLabel(row.status)}
      </span>,
    )
  }
  if (row.provider) {
    parts.push(
      <span key="where">
        {[row.provider, row.model].filter(Boolean).join(' · ')}
        {row.providers.length > 1 && ` +${row.providers.length - 1}`}
      </span>,
    )
  } else if (whereLine(row.title || row.signature, row.where)) {
    // Where it happens when no provider says so: the failing span, or the
    // SDK observation's name.
    parts.push(
      <span key="where" className="font-mono text-[11.5px]">
        {row.where}
      </span>,
    )
  }
  const seen = sort === 'newest' ? shortAgo(timestampToMillis(row.firstSeen)) : shortAgo(timestampToMillis(row.lastSeen))
  if (seen) parts.push(<span key="seen">{sort === 'newest' ? `first seen ${seen}` : seen}</span>)
  // With room, who has it and how it is filed.
  if (wide && row.assignee) parts.push(<span key="assignee">{row.assignee.split('@')[0]}</span>)
  if (wide && row.labels.length > 0) parts.push(<span key="labels">{row.labels.join(', ')}</span>)
  if (wide && row.github) parts.push(<GitHubRowMark key="github" link={row.github} />)

  return (
    <span className="mt-[3px] block truncate text-xs leading-[17px] text-brand-main-450">
      {parts.map((p, i) => (
        <span key={i}>
          {i > 0 && <Dot />}
          {p}
        </span>
      ))}
    </span>
  )
}

function Row({
  row,
  selected,
  sort,
  wide,
  usersUnavailable,
  previousComplete,
  onSelect,
  rowRef,
}: {
  row: Issue
  selected: boolean
  sort: SortKey
  wide: boolean
  usersUnavailable: boolean
  previousComplete: boolean
  onSelect: () => void
  rowRef: (el: HTMLButtonElement | null) => void
}) {
  const raw = row.title || row.signature
  const headline = row.diagnosis?.headline ? plainDiagnosisText(row.diagnosis.headline) : raw || '(no message)'
  const number = rowNumber(row, sort, usersUnavailable)
  const users = Number(row.users)
  const events = Number(row.count)
  const exact = [
    usersUnavailable ? 'Users could not be counted' : `${users.toLocaleString('en-US')} ${users === 1 ? 'user' : 'users'}`,
    `${events.toLocaleString('en-US')} ${events === 1 ? 'event' : 'events'}`,
  ].join(' · ')
  return (
    <li>
      <button
        ref={rowRef}
        type="button"
        aria-current={selected ? 'true' : undefined}
        onClick={onSelect}
        className={cn(
          'grid w-full grid-cols-[minmax(0,1fr)_auto] items-start gap-x-3.5 rounded-lg pt-2.5 pr-2.5 pb-[11px] pl-3 text-left outline-none transition-colors focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] focus-visible:ring-inset',
          selected ? 'bg-[var(--es-press)]' : 'hover:bg-[var(--es-hover)]',
        )}
      >
        <span className="block min-w-0">
          {/* The raw error, on hover. Customer text: a Tooltip, never a title attribute. */}
          <Tooltip content={raw} disabled={!raw} side="bottom" align="start" contentClassName="[overflow-wrap:anywhere]">
            <span className={cn('block truncate text-[13.5px] leading-[19px]', selected ? 'font-medium text-brand-main-50' : 'text-brand-main-100')}>
              {headline}
            </span>
          </Tooltip>
          <ContextLine row={row} sort={sort} wide={wide} previousComplete={previousComplete} />
        </span>
        <Tooltip content={exact} side="left">
          <span
            className={cn(
              'block text-right font-mono text-[13px] leading-[19px] tabular-nums',
              number.value ? 'text-brand-main-100' : 'text-brand-main-450/60',
            )}
          >
            {number.value === null ? '-' : formatCount(number.value)}
          </span>
        </Tooltip>
      </button>
    </li>
  )
}

export function IssueList({
  header,
  issues,
  selected,
  sort,
  wide,
  usersUnavailable,
  previousComplete,
  truncated,
  total,
  page,
  usersAffected,
  state,
  onSelect,
  onPage,
}: {
  /** Search, filter, status tabs and sort. */
  header: ReactNode
  issues: readonly Issue[]
  /** The open issue's fingerprint. */
  selected?: string
  sort: SortKey
  /** The list has the page to itself (no issue open). */
  wide: boolean
  usersUnavailable: boolean
  previousComplete: boolean
  /** The window has more issue groups than one read counts: totals are lower bounds. */
  truncated: boolean
  total: number
  page: PageInfo
  /** Distinct users across every issue matching the filters; undefined until loaded. */
  usersAffected?: number
  /** Shown in place of the rows: loading, empty, filtered to nothing, failed. */
  state?: ReactNode
  onSelect: (fingerprint: string) => void
  onPage: (page: number) => void
}) {
  const rows = useRef(new Map<string, HTMLButtonElement>())
  // Keep the open issue in view as j / k move through the list.
  useEffect(() => {
    if (selected) rows.current.get(selected)?.scrollIntoView({ block: 'nearest' })
  }, [selected])

  return (
    <section
      aria-label="Issues"
      className={cn(
        'relative z-[1] flex min-h-0 min-w-0 flex-col',
        // Beside an open issue the list is a narrow column; on a narrow
        // screen the open issue takes the page.
        wide ? 'flex-1' : 'w-[416px] shrink-0 shadow-[0.5px_0_0_0_var(--es-edge)] max-lg:hidden',
      )}
    >
      <div className={cn('shrink-0 px-2.5 pt-2.5 pb-1.5', wide && WIDE_MEASURE)}>{header}</div>
      <div className="min-h-0 flex-1 overflow-auto px-1.5 py-1">
        {state ?? (
          <ul className={cn('space-y-px', wide && WIDE_MEASURE)}>
            {issues.map((row) => (
              <Row
                key={row.fingerprint}
                row={row}
                selected={row.fingerprint === selected}
                sort={sort}
                wide={wide}
                usersUnavailable={usersUnavailable}
                previousComplete={previousComplete}
                onSelect={() => onSelect(row.fingerprint)}
                rowRef={(el) => {
                  if (el) rows.current.set(row.fingerprint, el)
                  else rows.current.delete(row.fingerprint)
                }}
              />
            ))}
          </ul>
        )}
      </div>
      {!state && (
        <div
          className={cn(
            'flex h-[38px] shrink-0 items-center justify-between gap-3 pr-2.5 pl-[18px] text-xs text-brand-main-450 tabular-nums',
            wide && WIDE_MEASURE,
          )}
        >
          <span className="min-w-0 truncate">
            {usersUnavailable
              ? 'Users could not be counted for this window'
              : usersAffected === undefined
                ? ''
                : `${formatTotal(usersAffected, truncated)} ${usersAffected === 1 ? 'user' : 'users'} affected`}
          </span>
          <span className="flex shrink-0 items-center gap-0.5">
            {truncated ? (
              <Tooltip content="The window has more issue groups than one read counts, so totals are lower bounds.">
                <span className="mr-1.5 cursor-default">
                  {page.first.toLocaleString('en-US')}–{page.last.toLocaleString('en-US')} of {formatTotal(total, true)}
                </span>
              </Tooltip>
            ) : (
              <span className="mr-1.5">
                {page.first.toLocaleString('en-US')}–{page.last.toLocaleString('en-US')} of {formatTotal(total, false)}
              </span>
            )}
            <button
              type="button"
              aria-label="Previous page"
              disabled={!page.hasPrev}
              onClick={() => onPage(page.page - 1)}
              className={cn(QUIET_ICON_BUTTON, 'size-6 disabled:pointer-events-none disabled:opacity-40')}
            >
              <ChevronLeft className="size-3.5" />
            </button>
            <button
              type="button"
              aria-label="Next page"
              disabled={!page.hasNext}
              onClick={() => onPage(page.page + 1)}
              className={cn(QUIET_ICON_BUTTON, 'size-6 disabled:pointer-events-none disabled:opacity-40')}
            >
              <ChevronRight className="size-3.5" />
            </button>
          </span>
        </div>
      )}
    </section>
  )
}
