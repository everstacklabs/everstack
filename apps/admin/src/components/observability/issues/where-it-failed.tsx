/**
 * "Where it failed": the latest event's span chain as the evidence under the
 * diagnosis, then the stack trace when the event carries one. A span that
 * only repeats the error of a span below it says so instead of printing the
 * same message twice.
 */
import { ListEmpty } from '@/components/layout/shell/list-empty'
import dayjs from 'dayjs'
import { ChevronRight, GitFork } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import type { EventDetail, SpanCrumb } from '@everstack/proto/everstack/issues/v1/issues_pb'
import { formatLatency } from '@/components/observability/metrics/format'
import { timestampToMillis } from '@/components/observability/metrics/buckets'
import { spanChain } from './diagnosis'
import { CopyButton, QUIET_LINK, SectionHead } from './pane-ui'

function Chain({ crumbs }: { crumbs: readonly SpanCrumb[] }) {
  const rows = spanChain(crumbs)
  return (
    <ol className="relative mt-3.5">
      {/* The line the nodes sit on. */}
      {rows.length > 1 && <span aria-hidden className="absolute top-3.5 bottom-3.5 left-[4.5px] w-px bg-[var(--es-edge-strong)]" />}
      {rows.map(({ crumb, state, passedUpFrom }, i) => {
        const error = state === 'error'
        const ms = timestampToMillis(crumb.timestamp)
        return (
          <li key={`${crumb.spanId}-${i}`} className="relative grid grid-cols-[10px_minmax(0,1fr)_auto] items-start gap-x-4 py-1.5">
            <span
              aria-hidden
              className={cn(
                'mt-1 size-2.5 rounded-full',
                error
                  ? 'bg-danger-solid shadow-[0_0_0_3px_var(--es-bad-soft)]'
                  : 'bg-[var(--es-raised-bg)] shadow-[inset_0_0_0_1.5px_var(--color-brand-main-400)]',
              )}
            />
            <div className="min-w-0">
              <div className={cn('font-mono text-[13px] leading-[18px] [overflow-wrap:anywhere]', error ? 'text-danger' : 'text-brand-main-100')}>
                {crumb.name}
                {error && <span className="sr-only"> (error)</span>}
              </div>
              {passedUpFrom ? (
                <div className="mt-1 text-[12.5px] leading-normal text-brand-main-450">
                  The same error, passed up from <span className="font-mono text-xs">{passedUpFrom}</span>
                </div>
              ) : (
                crumb.statusMessage && (
                  <div className="mt-1 max-w-[560px] text-[12.5px] leading-normal text-brand-main-200 [overflow-wrap:anywhere]">
                    {crumb.statusMessage}
                  </div>
                )
              )}
            </div>
            <div className="text-right font-mono text-xs leading-[18px] whitespace-nowrap text-brand-main-200 tabular-nums">
              {crumb.durationMs > 0 && formatLatency(crumb.durationMs)}
              {ms ? <span className="ml-3 text-[11.5px] text-brand-main-450 @max-md:hidden">{dayjs(ms).format('HH:mm:ss.SSS')}</span> : null}
            </div>
          </li>
        )
      })}
    </ol>
  )
}

export function WhereItFailed({
  event,
  crumbs,
  eventAgo,
  onOpenTrace,
}: {
  event?: EventDetail
  crumbs: readonly SpanCrumb[]
  /** The latest event's age in words ("19h ago"). */
  eventAgo: string
  onOpenTrace?: () => void
}) {
  return (
    <section aria-label="Where it failed">
      <SectionHead
        title="Where it failed"
        aside={
          <>
            {event ? (
              <span className="min-w-0 truncate">
                latest event <span className="font-mono text-[11.5px] text-brand-main-200">{event.spanId.slice(0, 12)}</span>
                {eventAgo && <> · {eventAgo}</>}
              </span>
            ) : (
              <span>no event in this window</span>
            )}
            {onOpenTrace && (
              <button type="button" onClick={onOpenTrace} className={QUIET_LINK}>
                Open trace
                <ChevronRight />
              </button>
            )}
          </>
        }
      />
      {crumbs.length > 0 ? (
        <Chain crumbs={crumbs} />
      ) : (
        <ListEmpty compact icon={GitFork} title="No spans">
          {event ? "This event has no recorded spans." : "Try a wider time range to find an event."}
        </ListEmpty>
      )}
    </section>
  )
}

/** The latest event's stack trace. Frames never wrap: a long line scrolls sideways inside the block. */
export function StackTrace({ trace }: { trace: string }) {
  return (
    <section aria-label="Stack trace">
      <SectionHead title="Stack trace" aside={<CopyButton value={trace} label="Copy stack trace" className="-my-1" />} />
      <pre
        tabIndex={0}
        className="mt-3 max-h-96 w-full max-w-full overflow-auto rounded-lg bg-[var(--es-hover)] px-3.5 py-3 font-mono text-xs leading-relaxed whitespace-pre text-brand-main-200 outline-none [scrollbar-width:thin] focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
      >
        {trace}
      </pre>
    </section>
  )
}
