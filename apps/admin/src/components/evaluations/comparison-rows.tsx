import './comparison.css'
import { Fragment, useMemo, useState, type ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { ChevronDown, ChevronRight, ArrowUpRight } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { SkelRows } from '@everstack/ui/rows'
import { PageViews, type PageView } from '@/components/layout/shell/page-views'
import {
  QUIET_BUTTON,
  ToolbarSearch,
} from '@/components/layout/shell/toolbar-controls'
import {
  useComparisonPages,
  useReviewQuality,
} from '@/hooks/evaluations/use-evals'
import { usePermissions } from '@/hooks/auth'
import { useRequestTrace } from '@/components/playground/use-run-trace'
import { replayMask } from '@/lib/replay-privacy'
import { diffText } from '@/utils/text-diff'
import { ReviewAction } from './eval-item-sheet'
import { Picker } from './definition-fields'
import {
  deltaText,
  meanText,
  pairNames,
  responseText,
  runName,
  type ComparisonChange,
  type ComparisonOrder,
  type Measure,
  type Pair,
  type Report,
} from './comparison'
import { InputDetails } from './input-details'
import { inputPreview, readable } from './results'

const line = 'border-b border-[var(--es-edge)]'
const muted = 'text-xs text-brand-main-300'
const inline =
  'text-brand-main-100 underline decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50'

export function AnswerDiff({
  a,
  b,
  side = 'candidate',
  bad = false,
}: {
  a: string
  b: string
  side?: 'baseline' | 'candidate'
  bad?: boolean
}) {
  const spans = useMemo(() => diffText(a, b), [a, b])
  return (
    <>
      {spans.map((part, i) => {
        if (part.type === 'equal') return part.text
        if (side === 'baseline')
          return part.type === 'del' ? (
            <del
              key={i}
              className="bg-[var(--es-press)] decoration-brand-main-400"
            >
              {part.text}
            </del>
          ) : null
        if (part.type === 'add')
          return (
            <ins
              key={i}
              className={cn(
                'decoration-2 underline-offset-4',
                bad ? 'decoration-danger' : 'decoration-brand-main-300',
              )}
            >
              {part.text}
            </ins>
          )
        return null
      })}
    </>
  )
}

export function ComparisonRows({
  report,
  focus,
  onFocus,
  headerAction,
}: {
  report: Report
  focus?: Measure
  onFocus: (m: Measure) => void
  headerAction?: ReactNode
}) {
  const {
    comparisonId,
    evalRuns: [a, b],
    scorerResults: measures,
  } = report
  const [before, after] = pairNames(a, b)
  const [term, setTerm] = useState('')
  const [change, setChange] = useState<ComparisonChange>(
    focus?.worse ? 'worse' : focus?.better ? 'better' : 'all',
  )
  const [order, setOrder] = useState<ComparisonOrder>(
    change === 'worse' ? 'drop' : change === 'better' ? 'gain' : 'row',
  )
  const [expanded, setExpanded] = useState<string | null>()
  const page = useComparisonPages(comparisonId, {
    limit: 20,
    change: change === 'all' ? undefined : change,
    search: term.trim(),
    sort: order,
    scorer: focus?.name,
  })
  const stats = page.data?.pages[0]
  const rows = page.data?.pages.flatMap((p) => p.rows) ?? []
  const all = stats
    ? stats.worse + stats.better + stats.unchanged + stats.unscored
    : undefined
  const tabs: PageView<ComparisonChange>[] = [
    { key: 'worse', label: 'Got worse', count: stats?.worse ?? focus?.worse },
    {
      key: 'better',
      label: 'Got better',
      count: stats?.better ?? focus?.better,
    },
    {
      key: 'unchanged',
      label: 'No change',
      count: stats?.unchanged ?? focus?.unchanged,
    },
  ]
  if (stats?.unscored || change === 'unscored')
    tabs.push({ key: 'unscored', label: 'Unscored', count: stats?.unscored })
  tabs.push({
    key: 'all',
    label: 'All rows',
    count: all ?? report.overall?.paired,
  })
  const sortOptions = measures.flatMap((m, i) => [
    { id: 'drop-' + i, label: `Biggest ${m.name} drop first` },
    { id: 'gain-' + i, label: `Biggest ${m.name} gain first` },
  ])
  const focused = focus ? measures.indexOf(focus) : -1
  const selected = expanded === undefined ? rows[0]?.candidateItemId : expanded
  const reset = () => {
    setChange('all')
    setTerm('')
    setOrder('row')
    setExpanded(undefined)
  }
  const columns = 5 + measures.length
  const extra = measures.length > 3 ? measures.length - 3 : 0
  const percent = 100 / Math.max(900, 1120 + extra * 105)
  return (
    <section aria-label="Paired answers" {...replayMask}>
      <div
        className={cn(
          line,
          'flex flex-wrap items-center gap-x-4 gap-y-1.5 px-4 py-1.5',
        )}
      >
        <PageViews
          label="How responses changed"
          value={change}
          tabs={tabs}
          className="max-w-full"
          onChange={(next) => {
            setChange(next)
            setOrder(
              next === 'worse' ? 'drop' : next === 'better' ? 'gain' : 'row',
            )
            setExpanded(undefined)
          }}
        />
        <div className="ml-auto flex min-w-0 flex-wrap items-center gap-2">
          <ToolbarSearch
            className="h-7 w-44 border border-[var(--es-edge-strong)] @[1050px]:w-56"
            label="Search rows"
            placeholder="Search rows"
            value={term}
            onChange={(value) => {
              setTerm(value)
              setExpanded(undefined)
            }}
          />
          {!!measures.length && (
            <Picker
              className="h-7 max-w-56 text-xs"
              placeholder="Order rows"
              value={order === 'row' ? 'row' : order + '-' + focused}
              options={[...sortOptions, { id: 'row', label: 'Row order' }]}
              onChange={(id) => {
                const [direction, index] = id.split('-')
                if (direction === 'drop' || direction === 'gain') {
                  const m = measures[Number(index)]
                  if (m !== focus) onFocus(m)
                  setChange(direction === 'drop' ? 'worse' : 'better')
                  setOrder(direction)
                } else setOrder('row')
                setExpanded(undefined)
              }}
            />
          )}
          {headerAction}
        </div>
      </div>
      {page.isPending ? (
        <SkelRows label="Matching answers" count={5} bare />
      ) : page.isError && !rows.length ? (
        <div className="p-4 text-[13px]" role="alert">
          {page.error.message}{' '}
          <button
            type="button"
            className={inline}
            onClick={() => void page.refetch()}
          >
            Retry
          </button>
        </div>
      ) : !rows.length ? (
        <div className="px-4 py-8 text-center text-[13px] text-brand-main-300">
          {!report.overall?.paired ? (
            'No rows could be matched. Compare runs with the same input examples.'
          ) : (
            <>
              No matching rows.{' '}
              <button type="button" onClick={reset} className={inline}>
                Show all rows
              </button>
            </>
          )}
        </div>
      ) : (
        <div className="overflow-x-auto scrollbar-macos">
          <table
            className="eval-paired-answers w-full table-fixed text-left text-[13px] leading-[1.5] [overflow-wrap:anywhere] [&_td]:align-top [&_td]:px-2.5 [&_td]:py-2.5 [&_tr>:first-child]:pl-4"
            style={{ minWidth: 842 + measures.length * 91 }}
          >
            <colgroup>
              <col style={{ width: '3.5rem' }} />
              <col style={{ width: `${percent * 190}%` }} />
              <col />
              <col />
              {measures.map((m) => (
                <col
                  key={m.name}
                  style={{
                    width: `${percent * (measures.length < 3 ? 125 : 105)}%`,
                  }}
                />
              ))}
              <col className="w-9" />
            </colgroup>
            <thead
              className={cn(
                muted,
                '[&_th]:px-2.5 [&_th]:py-2 [&_th]:font-normal',
              )}
            >
              <tr className={line}>
                <th>Row</th>
                <th>Question</th>
                <th>{before} answered</th>
                <th>{after} answered</th>
                {measures.map((m) => (
                  <th key={m.name}>
                    <button
                      className={cn(
                        'line-clamp-2 w-full text-left leading-4 hover:underline',
                        m === focus && 'text-brand-main-100',
                      )}
                      type="button"
                      aria-pressed={m === focus}
                      onClick={() => onFocus(m)}
                    >
                      {m.name}
                    </button>
                  </th>
                ))}
                <th>
                  <span className="sr-only">Details</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {rows.map((row) => {
                const open = selected === row.candidateItemId
                const delta = row.scorerDeltas.find(
                  (d) => d.name === focus?.name,
                )
                const worse = focus ? (delta?.delta ?? 0) < 0 : row.regression
                const left = responseText(row.baselineOutput),
                  right = responseText(row.candidateOutput)
                const toggle = () =>
                  setExpanded(open ? null : row.candidateItemId)
                const clamp = cn(
                  'select-text whitespace-pre-wrap',
                  !open && 'line-clamp-2',
                )
                const selectedClass = cn(
                  open && 'bg-[var(--es-hover)]',
                  worse && 'shadow-[inset_2px_0_0_var(--color-danger)]',
                )
                return (
                  <Fragment key={row.candidateItemId}>
                    <tr
                      className={cn(
                        'cursor-pointer hover:bg-[var(--es-hover)]',
                        !open && line,
                        selectedClass,
                      )}
                      onClick={() => {
                        if (!window.getSelection()?.toString()) toggle()
                      }}
                    >
                      <td className="font-mono text-xs leading-5 text-brand-main-300">
                        {row.rowNumber}
                      </td>
                      <td className="text-brand-main-50">
                        <span className={clamp}>
                          {inputPreview(row.input) ||
                            responseText(row.inputPreview) ||
                            'Empty input'}
                        </span>
                      </td>
                      <td>
                        <span className="eval-answer-caption">
                          {before} answered
                        </span>
                        <span className={clamp}>
                          {left || row.baselineError || 'No answer'}
                        </span>
                      </td>
                      <td>
                        <span className="eval-answer-caption">
                          {after} answered
                        </span>
                        <span className={clamp}>
                          {right ? (
                            <AnswerDiff a={left} b={right} bad={worse} />
                          ) : (
                            row.candidateError || 'No answer'
                          )}
                        </span>
                      </td>
                      {measures.map((m) => {
                        const d = row.scorerDeltas.find(
                          (d) => d.name === m.name,
                        )
                        if (!d)
                          return (
                            <td key={m.name} className={muted}>
                              <span className="eval-answer-caption">
                                {m.name}
                              </span>
                              Unscored
                            </td>
                          )
                        const value = (v: number) =>
                          m.isBoolean ? (v ? 'yes' : 'no') : meanText(v)
                        return (
                          <td
                            key={m.name}
                            className={cn(
                              'tabular-nums',
                              d.delta < 0 && 'text-danger',
                            )}
                          >
                            <span className="eval-answer-caption">
                              {m.name}
                            </span>
                            <div>
                              {value(d.baseline)}{' '}
                              <span className="opacity-60">→</span>{' '}
                              {value(d.candidate)}
                            </div>
                            <div
                              className={cn(
                                'text-xs',
                                d.delta === 0 && 'text-brand-main-300',
                              )}
                            >
                              {d.delta === 0
                                ? 'same'
                                : m.isBoolean
                                  ? d.delta < 0
                                    ? 'now fails'
                                    : 'now passes'
                                  : deltaText(d.delta)}
                            </div>
                          </td>
                        )
                      })}
                      <td>
                        <button
                          type="button"
                          aria-expanded={open}
                          onClick={(e) => {
                            e.stopPropagation()
                            toggle()
                          }}
                          className="flex size-5 items-center justify-center rounded text-brand-main-300 hover:text-brand-main-50"
                        >
                          {open ? (
                            <ChevronDown className="size-3.5" />
                          ) : (
                            <ChevronRight className="size-3.5" />
                          )}
                          <span className="sr-only">
                            {open ? 'Collapse' : 'Expand'} row {row.rowNumber}
                          </span>
                        </button>
                      </td>
                    </tr>
                    {open && (
                      <tr className={cn(selectedClass, line)}>
                        <td colSpan={columns} className="!pb-3 !pr-4 !pt-1">
                          <ExpandedAnswer
                            row={row}
                            measure={focus}
                            a={a.id}
                            b={b.id}
                          />
                        </td>
                      </tr>
                    )}
                  </Fragment>
                )
              })}
            </tbody>
          </table>
        </div>
      )}
      {!!rows.length && (
        <footer
          className={cn(
            muted,
            'flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-2.5',
          )}
        >
          <span>
            {rows.length} of {stats?.total} shown
          </span>
          {page.hasNextPage && (
            <button
              type="button"
              className={inline}
              disabled={page.isFetchingNextPage}
              onClick={() => void page.fetchNextPage()}
            >
              {page.isFetchingNextPage
                ? 'Loading…'
                : page.isFetchNextPageError
                  ? 'Retry loading rows'
                  : `Show ${Math.min(20, (stats?.total ?? 0) - rows.length)} more`}
            </button>
          )}
          <span aria-hidden>·</span>
          <span>
            Underlined text is what {runName(b).toLowerCase()} says differently
          </span>
          {focus && measures.length > 1 && (
            <span>· Counts use {focus.name}</span>
          )}
        </footer>
      )}
    </section>
  )
}

function ExpandedAnswer({
  row,
  measure,
  a,
  b,
}: {
  row: Pair
  measure?: Measure
  a: string
  b: string
}) {
  const { can } = usePermissions()
  const queue = useReviewQuality({
    runId: b,
    itemIds: [row.candidateItemId],
    days: 30,
  }).data?.links[0]
  const trace = useRequestTrace(
    row.candidateTraceId ? undefined : row.candidateCorrelationId,
    row.candidateUpdatedAt
      ? Number(row.candidateUpdatedAt.seconds) * 1000
      : undefined,
  )
  const traceId = row.candidateTraceId || trace?.traceId
  const score = row.scorerDeltas.find((d) => d.name === measure?.name)
  const expected = readable(row.expectedOutput)
  const [showMore, setShowMore] = useState(false)
  const others = row.scorerDeltas.filter((s) => s !== score && s.reason)
  return (
    <div className="sticky left-4 ml-10 flex max-w-full flex-wrap items-center gap-x-6 gap-y-2 rounded-[9px] border border-[var(--es-edge)] bg-[var(--es-raised-bg)] px-3 py-2.5">
      <div className="min-w-60 flex-1 space-y-0.5">
        {row.candidateError && (
          <p className="text-danger">{row.candidateError}</p>
        )}
        {row.baselineError && (
          <p className="text-brand-main-300">
            Earlier run failed. {row.baselineError}
          </p>
        )}
        {score?.reason && (
          <p>
            <strong className="font-medium text-brand-main-50">
              Why {score.name}{' '}
              {score.isBoolean
                ? score.candidate
                  ? 'passed'
                  : 'failed'
                : `scored ${meanText(score.candidate)}`}
              .{' '}
            </strong>
            {score.reason}
          </p>
        )}
        {expected && (
          <p className="whitespace-pre-wrap">
            <span className="text-brand-main-300">Expected. </span>
            {expected}
          </p>
        )}
        <InputDetails value={row.input} />
        {!expected &&
          !score?.reason &&
          !row.candidateError &&
          !row.baselineError && (
            <p className={muted}>
              No reference answer or scorer explanation was recorded.
            </p>
          )}
        {!!(others.length || score?.baselineReason) && (
          <button
            type="button"
            onClick={() => setShowMore((v) => !v)}
            className={cn(inline, 'text-xs')}
            aria-expanded={showMore}
          >
            {showMore ? 'Hide explanations' : 'Other explanations'}
          </button>
        )}
        {showMore && (
          <>
            {score?.baselineReason && (
              <p>
                Earlier {score.name} score. {score.baselineReason}
              </p>
            )}
            {others.map((d) => (
              <p key={d.name}>
                {d.name} · {d.reason}
              </p>
            ))}
          </>
        )}
      </div>
      <div className="flex flex-wrap items-center gap-1">
        {queue ? (
          <Link
            className={cn(
              QUIET_BUTTON,
              'border border-[var(--es-edge-strong)]',
            )}
            to="/evaluations/annotation-queues/$queueId/annotate"
            params={{ queueId: queue.queueId }}
            search={{ item: queue.queueItemId }}
          >
            Open in review
          </Link>
        ) : (
          can('resource:edit') &&
          row.candidateStatus === 'completed' && (
            <ReviewAction exampleId={row.candidateItemId} />
          )
        )}
        {traceId && (
          <Link
            className={QUIET_BUTTON}
            to="/observability/traces"
            search={{ trace: traceId }}
          >
            Open trace <ArrowUpRight />
          </Link>
        )}
        <Link
          className={QUIET_BUTTON}
          to="/evaluations/runs/$runId"
          params={{ runId: b }}
          search={{ item: row.candidateItemId }}
        >
          Open row {row.rowNumber}
        </Link>
        <Link
          className={QUIET_BUTTON}
          to="/evaluations/runs/$runId"
          params={{ runId: a }}
          search={{ item: row.baselineItemId }}
        >
          Earlier row
        </Link>
      </div>
    </div>
  )
}
