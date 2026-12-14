import { type ReactNode } from 'react'
import { useReviewQuality } from '@/hooks/evaluations/use-evals'
import { SendForReview } from './send-for-review'
import { Link } from '@tanstack/react-router'
import { cn } from '@everstack/utils/functions/cn'
import { useDatasetVersions } from '@/hooks/evaluations/use-datasets'
import { usePermissions } from '@/hooks/auth'
import { useSetBaseline } from '@/hooks/evaluations/use-evals'
import { Button, toast } from '@everstack/ui/components'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { type EvalRun } from '@/server/evals'
import { replayMask } from '@/lib/replay-privacy'
import {
  compareInputs,
  comparisonLead,
  costText,
  deltaText,
  latencyText,
  meanText,
  measureSummary,
  pairNames,
  relativeChange,
  runName,
  verdict,
  type Measure,
  type Report,
} from './comparison'

const muted = 'text-xs leading-5 text-brand-main-300'
const link =
  'text-brand-main-100 underline decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50'
const line = 'border-b border-[var(--es-edge)]'
const danger = 'text-danger'

function Interval({ measure: s }: { measure: Measure }) {
  if (s.n < 5) return <span className={muted}>Needs five pairs</span>
  const range =
    Math.max(
      Math.abs(s.ciLow),
      Math.abs(s.ciHigh),
      Math.abs(s.meanDiff),
      s.isBoolean ? 0.1 : 0.01,
    ) * 1.15
  const pos = (v: number) => 50 + (50 * v) / range
  const low = pos(s.ciLow)
  return (
    <span className="group relative block h-5 w-40 max-w-full">
      <span className="sr-only">
        {deltaText(s.ciLow, s.isBoolean)} to {deltaText(s.ciHigh, s.isBoolean)}
      </span>
      <span
        aria-hidden
        className="absolute inset-x-0 top-1/2 h-px bg-[var(--es-edge-strong)]"
      />
      <span
        aria-hidden
        className="absolute left-1/2 top-1/2 h-3 w-px -translate-y-1/2 bg-brand-main-300"
      />
      <span
        aria-hidden
        className={cn(
          'absolute top-1/2 h-1.5 min-w-0.5 -translate-y-1/2 rounded-sm opacity-45',
          s.verdict === 'regression' ? 'bg-danger' : 'bg-brand-main-100',
        )}
        style={{ left: `${low}%`, width: `${pos(s.ciHigh) - low}%` }}
      />
      <span
        aria-hidden
        className={cn(
          'absolute top-1/2 h-2.5 w-0.5 -translate-x-1/2 -translate-y-1/2',
          s.verdict === 'regression' ? 'bg-danger' : 'bg-brand-main-50',
        )}
        style={{ left: `${pos(s.meanDiff)}%` }}
      />
      <span
        className="es-floating absolute left-1/2 top-full z-10 hidden -translate-x-1/2 whitespace-nowrap rounded-md px-2 py-1 text-xs group-hover:block group-focus-within:block"
        aria-hidden
      >
        {deltaText(s.ciLow, s.isBoolean)} to {deltaText(s.ciHigh, s.isBoolean)}
      </span>
    </span>
  )
}

export function ComparisonSummary({
  report,
  focus,
  onFocus,
  onDiff,
}: {
  report: Report
  focus?: Measure
  onFocus: (m: Measure) => void
  onDiff: () => void
}) {
  const [a, b] = report.evalRuns
  const [before, after] = pairNames(a, b)
  const { can } = usePermissions()
  const pin = useSetBaseline()
  const reviews = useReviewQuality({ runId: b.id, days: 30 })
  const pending = reviews.data?.measures.find(
    (m) => m.scorerId === focus?.scorerId && m.nextItemId && m.waiting > 0,
  )
  const canReview =
    !!focus?.worse &&
    can('resource:edit') &&
    !!report.comparisonId &&
    !!focus.scorerId
  const { data: versions } = useDatasetVersions(
    a.datasetVersionId && a.datasetId === b.datasetId ? a.datasetId : '',
  )
  const version = (id: string) =>
    versions?.find((v) => v.id === id)?.versionNumber
  const info = compareInputs(a, b)
  const overall = report.overall
  if (!overall) return null
  const maxCount = Math.max(overall.baselineCount, overall.candidateCount)
  const changed = overall.changedScorers
  const failed = a.failedItems > 0 || b.failedItems > 0
  const latency = relativeChange(
    overall.baselineP50Ms,
    overall.candidateP50Ms,
    'faster',
    'slower',
  )
  const cost =
    overall.baselineCostUsd === 0 && overall.candidateCostUsd > 0
      ? 'up from $0.00'
      : relativeChange(
          overall.baselineCostUsd,
          overall.candidateCostUsd,
          'cheaper',
          'more expensive',
        )
  const same: string[] = []
  if (!info.model) same.push(`model (${a.evalTargetId})`)
  if (!info.dataset)
    same.push(
      a.datasetVersionId
        ? `dataset version${version(a.datasetVersionId) ? ' ' + version(a.datasetVersionId) : ''}`
        : 'dataset',
    )
  if (!info.scorers && !changed.length && a.scorerConfigIds.length)
    same.push('scorers')
  return (
    <section aria-label="Comparison summary" {...replayMask}>
      <div className={cn(line, 'px-4 py-3.5')}>
        <div className="flex flex-wrap items-start justify-between gap-x-5 gap-y-2">
          <div className="min-w-[min(27rem,100%)] flex-1 text-sm leading-relaxed text-brand-main-100">
            <strong className="font-medium text-brand-main-50">
              {comparisonLead(report, runName(b))}
            </strong>{' '}
            {measureSummary(focus)}
            {overall.paired < maxCount / 2 &&
              ' Fewer than half the rows matched.'}
            {overall.latencyPairs > 0 &&
              latency !== 'No change' &&
              overall.baselineP50Ms > 0 &&
              ` The median response was ${latency}.`}
            {overall.costPairs > 0 &&
              cost !== 'No change' &&
              ` Estimated answer costs were ${cost} across the priced pairs.`}
            {failed &&
              ` ${a.failedItems} failed in ${runName(a)} and ${b.failedItems} in ${runName(b)}.`}
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            {canReview &&
              (pending ? (
                <Button size="sm" className="h-7 px-2.5 text-xs" asChild>
                  <Link
                    to="/evaluations/annotation-queues/$queueId/annotate"
                    params={{ queueId: pending.queueId }}
                    search={{ item: pending.nextItemId }}
                  >
                    Continue review, {pending.waiting} left
                  </Link>
                </Button>
              ) : (
                <SendForReview
                  selection={{
                    comparisonId: report.comparisonId,
                    scorerId: focus.scorerId,
                  }}
                >
                  Review {focus.worse} {focus.worse === 1 ? 'drop' : 'drops'}
                </SendForReview>
              ))}
            {overall.paired > 0 &&
              b.completedItems > 0 &&
              can('resource:create') && (
                <Button
                  size="sm"
                  variant={canReview ? 'ghost' : 'default'}
                  className="h-7 px-2.5 text-xs"
                  asChild
                >
                  <Link
                    to="/evaluations/playground"
                    search={{
                      against: a.id,
                      candidate: b.id,
                      measure: focus?.scorerId || undefined,
                    }}
                  >
                    Improve in Playground
                  </Link>
                </Button>
              )}
            {can('resource:edit') &&
              !b.isBaseline &&
              b.trigger !== 'playground' &&
              b.status === 'completed' &&
              b.totalItems > 0 &&
              b.failedItems === 0 && (
                <button
                  type="button"
                  className={QUIET_BUTTON}
                  disabled={pin.isPending}
                  onClick={() =>
                    pin.mutate(b.id, {
                      onSuccess: () => toast.success('Baseline updated'),
                      onError: (e) => toast.error(e.message),
                    })
                  }
                >
                  Make {runName(b).toLowerCase()} the baseline
                </button>
              )}
            {b.isBaseline && (
              <span className={muted}>{runName(b)} is pinned</span>
            )}
          </div>
        </div>
        <div
          className={cn(
            'mt-3 flex flex-wrap items-center gap-x-5 gap-y-0.5',
            muted,
          )}
        >
          <span>
            {overall.paired} of {maxCount} rows matched by{' '}
            {report.matchMode === 'hash' ? 'input' : 'example'}
          </span>
          {info.prompt && (
            <button type="button" className={link} onClick={onDiff}>
              Prompt changed{info.versions ? `, ${info.versions}` : ''}
            </button>
          )}
          {info.model && (
            <span>
              Model changed from {a.evalTargetId} to {b.evalTargetId}
            </span>
          )}
          {info.dataset && (
            <span>
              {a.datasetId !== b.datasetId
                ? 'Different datasets'
                : version(a.datasetVersionId) && version(b.datasetVersionId)
                  ? `Dataset v${version(a.datasetVersionId)} to v${version(b.datasetVersionId)}`
                  : 'Different dataset snapshots'}
            </span>
          )}
          {info.settings && (
            <button type="button" className={link} onClick={onDiff}>
              Run settings changed
            </button>
          )}
          {!!changed.length && (
            <span className="text-warning">
              Excluded changed or unshared scorers (
              {[...new Set(changed)].join(', ')})
            </span>
          )}
          {!!same.length && (
            <span>Same {new Intl.ListFormat('en').format(same)}</span>
          )}
          {!!report.scorerResults.length && (
            <span className="sr-only">
              Choose a scorer to filter the rows below. The vertical line on
              each interval marks zero.
            </span>
          )}
        </div>
      </div>
      <div className="overflow-x-auto scrollbar-macos">
        <table className="eval-comparison-measures w-full min-w-[830px] table-fixed text-left text-[13px] tabular-nums [&_td]:px-2 [&_td]:py-2 [&_th]:px-2 [&_th]:py-2 [&_tr>:first-child]:pl-4 [&_tr>:last-child]:pr-4">
          <thead className="text-xs text-brand-main-300 [&_th]:font-normal">
            <tr className={line}>
              <th className="w-[18%]">Scorer</th>
              <th className="w-[10%]">
                <OpenRun run={a}>{before}</OpenRun>
              </th>
              <th className="w-[10%]">
                <OpenRun run={b}>{after}</OpenRun>
              </th>
              <th className="w-[11%]">Change</th>
              <th className="w-[18%]">95% interval of the change</th>
              <th className="w-[21%]">Rows</th>
              <th>Verdict</th>
            </tr>
          </thead>
          <tbody>
            {report.scorerResults.map((s) => {
              const bad = s.verdict === 'regression'
              return (
                <tr
                  key={s.name}
                  className={cn(line, 'hover:bg-[var(--es-hover)]')}
                >
                  <th scope="row" className="font-medium text-brand-main-50">
                    <button
                      type="button"
                      className="block max-w-full truncate text-left hover:underline focus-visible:underline"
                      aria-pressed={focus === s}
                      onClick={() => onFocus(s)}
                    >
                      {s.name}
                    </button>
                  </th>
                  <td>{meanText(s.baselineMean, s.isBoolean)}</td>
                  <td>{meanText(s.candidateMean, s.isBoolean)}</td>
                  <td className={bad ? danger : undefined}>
                    {deltaText(s.meanDiff, s.isBoolean)}
                  </td>
                  <td>
                    <span className="eval-answer-caption">95% interval</span>
                    <Interval measure={s} />
                  </td>
                  <td className="text-xs text-brand-main-300">
                    <button
                      type="button"
                      className="text-left hover:underline"
                      onClick={() => onFocus(s)}
                    >
                      <span className={bad ? danger : undefined}>
                        {s.worse} worse
                      </span>{' '}
                      · {s.better} better · {s.unchanged} same
                    </button>
                  </td>
                  <td className={bad ? danger : 'text-brand-main-300'}>
                    {verdict(s)}
                  </td>
                </tr>
              )
            })}
            {overall.latencyPairs > 0 && (
              <tr className={line}>
                <th scope="row" className="font-medium text-brand-main-50">
                  p50 latency
                </th>
                <td>{latencyText(overall.baselineP50Ms)}</td>
                <td>{latencyText(overall.candidateP50Ms)}</td>
                <td colSpan={2}>{latency}</td>
                <td className={muted}>{overall.latencyPairs} paired</td>
                <td className="text-brand-main-300">
                  {overall.candidateP50Ms === overall.baselineP50Ms
                    ? 'Same'
                    : overall.candidateP50Ms < overall.baselineP50Ms
                      ? 'Faster'
                      : 'Slower'}
                </td>
              </tr>
            )}
            {overall.costPairs > 0 && (
              <tr className={line}>
                <th scope="row" className="font-medium text-brand-main-50">
                  Est. answer cost
                </th>
                <td>{costText(overall.baselineCostUsd)}</td>
                <td>{costText(overall.candidateCostUsd)}</td>
                <td colSpan={2}>{cost}</td>
                <td className={muted}>{overall.costPairs} priced pairs</td>
                <td className="text-brand-main-300">
                  {overall.baselineCostUsd === overall.candidateCostUsd
                    ? 'Same'
                    : overall.candidateCostUsd < overall.baselineCostUsd
                      ? 'Cheaper'
                      : 'Costlier'}
                </td>
              </tr>
            )}
            {failed && (
              <tr className={line}>
                <th scope="row" className="font-medium text-brand-main-50">
                  Failed responses
                </th>
                <td>{a.failedItems}</td>
                <td>{b.failedItems}</td>
                <td colSpan={2}>{deltaText(overall.errorRateDelta, true)}</td>
                <td colSpan={2} className={muted}>
                  Across all rows
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
    </section>
  )
}

function OpenRun({ run, children }: { run: EvalRun; children: ReactNode }) {
  return (
    <Link
      className="block truncate underline-offset-4 hover:underline"
      to="/evaluations/runs/$runId"
      params={{ runId: run.id }}
    >
      {children}
    </Link>
  )
}
