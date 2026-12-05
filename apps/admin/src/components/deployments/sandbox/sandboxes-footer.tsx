/**
 * The sentence under the sandbox list: how many there are and what they are
 * doing. Each count is a control that narrows the list to that group; press
 * it again to see everything.
 *
 * "updating live" is only said while changes really arrive as they happen.
 */
import { cn } from '@/lib/utils'
import type { SandboxOverview } from '@/server/sandbox'
import { bytesWords, type ListBucket, type ListCounts } from './sandbox-model'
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
  const running = overview?.runningInstances ?? counts.started
  // The gateway sends 64-bit counts as text.
  const memory = Number(overview?.aggregateMemoryUsage ?? 0) || 0
  return (
    <StatusLine label="Sandboxes summary">
      {show || searching ? (
        <button type="button" className={PHRASE} onClick={() => onShow(undefined)} disabled={!show}>
          {shown} of {many(counts.total + (show === 'deleted' ? counts.deleted : 0), 'sandbox', 'sandboxes')}
        </button>
      ) : (
        <span>
          <Strong>{counts.total}</Strong> {counts.total === 1 ? 'sandbox' : 'sandboxes'}
        </span>
      )}
      {counts.started > 0 && <><Sep /><Count bucket="started" show={show} onShow={onShow}>{`${counts.started} started`}</Count></>}
      {counts.busy > 0 && <><Sep /><Count bucket="busy" show={show} onShow={onShow}>{`${counts.busy} ${counts.busyLabel}`}</Count></>}
      {counts.error > 0 && <><Sep /><Count bucket="error" show={show} onShow={onShow} bad>{many(counts.error, 'error', 'errors')}</Count></>}
      {counts.stopped > 0 && <><Sep /><Count bucket="stopped" show={show} onShow={onShow}>{`${counts.stopped} stopped or archived`}</Count></>}
      {counts.deleted > 0 && <><Sep /><Count bucket="deleted" show={show} onShow={onShow}>{`${counts.deleted} deleted`}</Count></>}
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
