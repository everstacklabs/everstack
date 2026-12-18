import { useState } from 'react'
import { ui } from '@everstack/ui'
import { Link } from '@tanstack/react-router'
import { ArrowUpRight, ChevronRight } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { useRequestTrace } from '@/components/playground/use-run-trace'
import { usePermissions } from '@/hooks/auth'
import { useReviewQuality } from '@/hooks/evaluations/use-evals'
import type { EvalRun, PlaygroundPage, PlaygroundMetric } from '@/server/evals'
import { InlineReview } from './inline-review'
import { ReviewAction } from '../eval-item-sheet'
import { InputDetails } from '../input-details'
import { inputPreview, readable } from '../results'
import { costText, meanText, responseText, type Pair } from '../comparison'
import { metricDetail, metricValue, sourceName } from './draft'

const muted = 'text-xs leading-[1.55] text-brand-main-300'
const line = 'border-b border-[var(--es-edge)]'
const arrow = (
  <ChevronRight
    className="size-3 shrink-0 text-brand-main-400"
    aria-label="to"
  />
)

function MetricValues({ metric: m }: { metric: PlaygroundMetric }) {
  const values = (
    <span className="flex min-w-0 flex-wrap items-center gap-x-1 gap-y-0.5 text-xs tabular-nums">
      {m.original !== undefined && (
        <span className="min-w-0 text-brand-main-300 [overflow-wrap:anywhere]">
          {metricValue(m, m.original)}
        </span>
      )}
      {m.draft !== undefined && (
        <span className="inline-flex min-w-0 items-center gap-0.5 font-medium text-brand-main-50">
          {m.original !== undefined && arrow}
          <span className="min-w-0 [overflow-wrap:anywhere]">
            {metricValue(m, m.draft)}
          </span>
        </span>
      )}
    </span>
  )
  if (m.kind !== 'cost') return values
  const costs = [m.original, m.draft]
    .filter((n): n is number => n !== undefined)
    .map(costText)
  return (
    <ui.TooltipProvider>
      <ui.Tooltip
        content={`Estimated response cost · ${costs.join(' → ')} · ${m.count} priced ${m.count === 1 ? 'pair' : 'pairs'}`}
        openOnClick
      >
        <button
          type="button"
          className="block max-w-full cursor-help text-start"
        >
          {values}
        </button>
      </ui.Tooltip>
    </ui.TooltipProvider>
  )
}

export function BenchScores({
  page,
  focus,
}: {
  page: PlaygroundPage
  focus?: string
}) {
  const metrics = [...page.metrics].sort(
    (a, b) => Number(b.scorerId === focus) - Number(a.scorerId === focus),
  )
  if (!metrics.length && !page.changedScorers.length) return null
  return (
    <section aria-label="Draft results" className={cn(line, 'shrink-0')}>
      {metrics.length > 0 && (
        <div className="grid auto-cols-[minmax(8rem,1fr)] grid-flow-col divide-x divide-[var(--es-edge)] overflow-auto scrollbar-macos">
          {metrics.map((m) => (
            <div
              className="min-w-0 space-y-0.5 px-3 py-2 first:pl-4"
              key={m.kind + '-' + m.name}
            >
              <div className={cn(muted, 'line-clamp-2 break-words')}>
                {m.name}
              </div>
              <MetricValues metric={m} />
              <div className={cn(muted, 'text-[11.5px]')}>
                {metricDetail(m)}
              </div>
            </div>
          ))}
        </div>
      )}
      {!!page.changedScorers.length && (
        <p className={cn(muted, 'px-4 py-1.5')}>
          Scorers added, removed or edited since the original run have no delta.{' '}
          {page.changedScorers.join(', ')}.
        </p>
      )}
    </section>
  )
}

function GradeValues({ row, started }: { row: Pair; started: boolean }) {
  const values = started ? row.candidateScores : row.baselineScores
  const entries = Object.entries(values ?? {}).filter(
    ([k, v]) =>
      !k.endsWith('_reason') &&
      ['number', 'string', 'boolean'].includes(typeof v),
  )
  if (!entries.length) return null
  return (
    <span className="col-start-2 flex min-w-0 flex-wrap items-start gap-x-4 gap-y-1.5 text-xs @[520px]:col-auto @[520px]:flex-col @[520px]:items-end @[520px]:text-right">
      {entries.map(([name, value]) => {
        const d = row.scorerDeltas.find((s) => s.name === name)
        const bool = typeof value === 'boolean' || d?.isBoolean
        const format = (v: number) => (bool ? (v ? 'Yes' : 'No') : meanText(v))
        return (
          <span
            key={name}
            className="flex min-w-0 max-w-full flex-col-reverse @[520px]:flex-col"
          >
            <span
              className={cn(
                'flex flex-wrap items-center gap-1 tabular-nums text-brand-main-50 @[520px]:justify-end',
                d && d.delta < 0 && 'text-danger',
              )}
            >
              {d && (
                <>
                  <span className="text-brand-main-300">
                    {format(d.baseline)}
                  </span>
                  {arrow}
                </>
              )}
              <span className="min-w-0 break-words">
                {typeof value === 'number'
                  ? format(value)
                  : typeof value === 'boolean'
                    ? value
                      ? 'Yes'
                      : 'No'
                    : String(value)}
              </span>
            </span>
            <span className="mt-0.5 block break-words text-[11.5px] leading-4 text-brand-main-300">
              {name}
            </span>
          </span>
        )
      })}
    </span>
  )
}

function RowEvidence({
  row,
  draft,
  source,
}: {
  row: Pair
  draft?: EvalRun
  source: EvalRun
}) {
  const { can } = usePermissions()
  const expected = readable(row.expectedOutput)
  const [grading, setGrading] = useState(false)
  const ready = !!draft && row.candidateStatus === 'completed'
  const review = useReviewQuality(
    { runId: draft?.id, itemIds: [row.candidateItemId], days: 30 },
    ready,
  )
  const queue = review.data?.links[0]
  const trace = useRequestTrace(
    row.candidateTraceId ? undefined : row.candidateCorrelationId,
    row.candidateUpdatedAt
      ? Number(row.candidateUpdatedAt.seconds) * 1000
      : undefined,
  )
  const traceId = row.candidateTraceId || trace?.traceId
  const notes = Object.entries(
    (draft ? row.candidateScores : row.baselineScores) ?? {},
  ).filter(
    ([k, v]) => k.endsWith('_reason') && typeof v === 'string' && v.trim(),
  )
  return (
    <div className="space-y-2 px-4 pb-3 pl-12 text-xs leading-5 [overflow-wrap:anywhere]">
      {expected && (
        <p className="whitespace-pre-wrap">
          <span className="font-medium text-brand-main-50">Reference</span> ·{' '}
          {expected}
        </p>
      )}
      <InputDetails value={row.input} />
      {notes.map(([k, v]) => (
        <p key={k}>
          <span className="font-medium text-brand-main-50">
            {k.slice(0, -7)}
          </span>{' '}
          · {String(v)}
        </p>
      ))}
      <div className="-ml-2 flex flex-wrap items-center gap-1">
        {ready && can('resource:edit') && !grading && (
          <button
            type="button"
            className={QUIET_BUTTON}
            onClick={() => setGrading(true)}
          >
            Grade here
          </button>
        )}
        {ready &&
          !grading &&
          (queue ? (
            <Link
              to="/evaluations/annotation-queues/$queueId/annotate"
              params={{ queueId: queue.queueId }}
              search={{ item: queue.queueItemId }}
              className={QUIET_BUTTON}
            >
              Open review
            </Link>
          ) : (
            can('resource:edit') && (
              <ReviewAction exampleId={row.candidateItemId} />
            )
          ))}
        {traceId && (
          <Link
            className={QUIET_BUTTON}
            to="/observability/traces"
            search={{ trace: traceId }}
          >
            Open trace
            <ArrowUpRight />
          </Link>
        )}
        <Link
          className={QUIET_BUTTON}
          to="/evaluations/runs/$runId"
          params={{ runId: source.id }}
          search={{ item: row.baselineItemId }}
        >
          Original row
        </Link>
        {draft && (
          <Link
            className={QUIET_BUTTON}
            to="/evaluations/runs/$runId"
            params={{ runId: draft.id }}
            search={{ item: row.candidateItemId }}
          >
            Draft row
          </Link>
        )}
      </div>
      {grading && ready && can('resource:edit') && (
        <InlineReview
          key={row.candidateItemId}
          answerId={row.candidateItemId}
          scorerIds={draft.scorerConfigIds}
          linked={queue}
          close={() => setGrading(false)}
        />
      )}
    </div>
  )
}

function Answer({
  row,
  draft,
  source,
}: {
  row: Pair
  draft?: EvalRun
  source: EvalRun
}) {
  const [open, setOpen] = useState(false)
  const original = responseText(row.baselineOutput)
  const next = responseText(row.candidateOutput)
  const ended = draft?.status === 'cancelled' || draft?.status === 'failed'
  const pending = draft && ['pending', 'running'].includes(row.candidateStatus)
  const message = ended
    ? 'Stopped before this answer'
    : row.candidateStatus === 'running'
      ? 'Answering…'
      : 'Waiting…'
  return (
    <li className={cn(line, 'last:border-0', open && 'bg-[var(--es-hover)]')}>
      <button
        type="button"
        aria-expanded={open}
        className="grid w-full grid-cols-[1.65rem_minmax(0,1fr)] items-start gap-2 px-4 py-2.5 text-left text-[13px] leading-[1.55] hover:bg-[var(--es-hover)] focus-visible:outline-offset-[-3px] @[520px]:grid-cols-[2rem_minmax(0,1fr)_minmax(5.5rem,16%)]"
        onClick={() => setOpen(!open)}
      >
        <span className="tabular-nums text-brand-main-300">
          {row.rowNumber}
        </span>
        <span className="min-w-0 space-y-1 whitespace-pre-wrap [overflow-wrap:anywhere]">
          <span
            className={cn('block text-brand-main-300', !open && 'line-clamp-2')}
          >
            {inputPreview(row.input) ||
              responseText(row.inputPreview) ||
              'Empty input'}
          </span>
          {draft && (
            <span
              className={cn(
                'block',
                !open && 'line-clamp-5',
                row.candidateError && 'text-danger',
                pending && 'text-brand-main-300',
              )}
            >
              {pending ? message : row.candidateError || next || 'No response'}
            </span>
          )}
          <span
            className={cn(
              'block',
              draft && muted,
              !open && (draft ? 'line-clamp-2' : 'line-clamp-4'),
            )}
          >
            {draft ? sourceName(source) + ' · ' : ''}
            {row.baselineError || original || 'No original answer'}
          </span>
        </span>
        {pending ? (
          <span
            className={cn(
              'col-start-2 mt-1.5 h-2 w-12 max-w-full rounded bg-[var(--es-press)] @[520px]:col-auto @[520px]:ml-auto',
              !ended && 'motion-safe:animate-pulse',
            )}
          />
        ) : (
          <GradeValues row={row} started={!!draft} />
        )}
      </button>
      {open && (
        <RowEvidence
          key={draft?.id ?? source.id}
          row={row}
          draft={draft}
          source={source}
        />
      )}
    </li>
  )
}

export function Answers({
  page,
  source,
  draft,
  offset,
  setOffset,
  limit,
}: {
  page: PlaygroundPage
  source: EvalRun
  draft?: EvalRun
  offset: number
  setOffset: (next: number) => void
  limit: number
}) {
  if (!page.rows.length)
    return (
      <p className="p-4 text-sm text-brand-main-300">
        No rows matched this selection.
      </p>
    )
  return (
    <>
      <ul
        className="min-h-0 flex-1 overflow-y-auto scrollbar-macos"
        key={offset}
        aria-label="Answers"
      >
        {page.rows.map((row) => (
          <Answer
            key={row.baselineItemId}
            row={row}
            source={source}
            draft={draft}
          />
        ))}
      </ul>
      {page.total > limit && (
        <div
          className={cn(
            muted,
            'flex shrink-0 items-center justify-between gap-3 border-t border-[var(--es-edge)] px-4 py-1',
          )}
        >
          <span>
            {offset + 1} to {Math.min(offset + limit, page.total)} of{' '}
            {page.total.toLocaleString()}
          </span>
          <div>
            <button
              type="button"
              className={QUIET_BUTTON}
              disabled={!offset}
              onClick={() => setOffset(offset - limit)}
            >
              Previous
            </button>
            <button
              type="button"
              className={QUIET_BUTTON}
              disabled={offset + limit >= page.total}
              onClick={() => setOffset(offset + limit)}
            >
              Next
            </button>
          </div>
        </div>
      )}
    </>
  )
}
