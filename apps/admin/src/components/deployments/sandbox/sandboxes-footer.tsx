/**
 * The sentence under the sandbox list: how many there are and what they are
 * doing. Each count is a control that narrows the list to that group; press
 * it again to see everything.
 *
 * "updating live" is only said while changes really arrive as they happen.
 */
import { cn } from '@/lib/utils'
import type { SandboxOverview } from '@/server/sandbox'
import { bytesWords, LIST_BUCKETS, type ListBucket, type ListCounts } from './sandbox-model'
import { PHRASE, Sep, StateWord, StatusLine, StatusRight, Strong } from './status-line'

const ON = 'rounded-sm bg-[var(--es-press)] text-brand-main-50 no-underline shadow-[0_0_0_3px_var(--es-press)]'

function Count({
  bucket,
  show,
  onShow,
  bad,
  children,
}: {
  bucket: ListBucket
  show: ListBucket | undefined
  onShow: (bucket: ListBucket | undefined) => void
  bad?: boolean
  children: string
}) {
  const on = show === bucket
  return (
    <button
      type="button"
      aria-pressed={on}
      onClick={() => onShow(on ? undefined : bucket)}
      className={cn(PHRASE, bad && !on && 'text-danger hover:text-danger', on && ON)}
    >
      {children}
    </button>
  )
}

export function SandboxesFooter({
  counts,
  shown,
  show,
  onShow,
  searching,
  overview,
  planWords,
  live,
}: {
  counts: ListCounts
  /** Rows on screen after the count filter and the search. */
  shown: number
  show: ListBucket | undefined
  onShow: (bucket: ListBucket | undefined) => void
  /** The search box has words in it. */
  searching: boolean
  overview: SandboxOverview | undefined
  /** "on this plan", where a plan sets the limit. */
  planWords: string
  live: boolean
}) {
  const many = (n: number, one: string, more: string) => `${n} ${n === 1 ? one : more}`
  const limit = overview?.maxSandboxes ?? 0
  const running = overview?.runningInstances ?? (counts.started + counts.idle)
  // The gateway sends 64-bit counts as text.
  const memory = Number(overview?.aggregateMemoryUsage ?? 0) || 0
  const states = LIST_BUCKETS.filter((bucket) => counts[bucket] > 0 || bucket === show)
  const countText = (bucket: ListBucket) => {
    if (bucket === 'error') return many(counts.error, 'error', 'errors')
    return `${counts[bucket]} ${bucket === 'busy' ? counts.busyLabel : bucket}`
  }
  return (
    <StatusLine label="Sandboxes summary" className="@container/summary">
      {show || searching ? (
        <button type="button" className={PHRASE} onClick={() => onShow(undefined)} disabled={!show}>
          {shown} of {many(counts.total + (show === 'deleted' ? counts.deleted : 0), 'sandbox', 'sandboxes')}
        </button>
      ) : (
        <span>
          <Strong>{counts.total}</Strong> {counts.total === 1 ? 'sandbox' : 'sandboxes'}
        </span>
      )}
      {states.length > 0 && (
        <>
          <select
            className="ml-auto h-8 min-w-0 max-w-full rounded-md bg-[var(--es-control-bg)] px-2 text-[13px] text-brand-main-100 @min-[56rem]/summary:hidden"
            aria-label="Filter by sandbox state"
            value={show ?? ''}
            onChange={(event) => onShow(states.find((bucket) => bucket === event.target.value))}
          >
            <option value="">All states</option>
            {states.map((bucket) => <option key={bucket} value={bucket}>{countText(bucket)}</option>)}
          </select>
          <div className="hidden @min-[56rem]/summary:contents">
            {states.map((bucket) => (
              <span key={bucket} className="inline-flex items-center gap-2.5">
                <Sep />
                <Count bucket={bucket} show={show} onShow={onShow} bad={bucket === 'error'}>{countText(bucket)}</Count>
              </span>
            ))}
          </div>
        </>
      )}
      {limit > 0 && (
        <>
          <Sep />
          <span>
            <Strong>{running}</Strong> of {limit} running at once{planWords && ` ${planWords}`}
          </span>
        </>
      )}
      <StatusRight>
        {overview && running > 0 && (
          <>
            <span>CPU <Strong>{Math.round(Number(overview.aggregateCpuPercent ?? 0) || 0)}%</Strong></span>
            {memory > 0 && <><Sep /><span><Strong>{bytesWords(memory)}</Strong> memory in use</span></>}
          </>
        )}
        {live && (
          <>
            {overview && running > 0 && <Sep />}
            <StateWord tone="ok" className="font-normal">updating live</StateWord>
          </>
        )}
      </StatusRight>
    </StatusLine>
  )
}
