import { type ReactNode } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { Database, UsersRound, Zap } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { SkelRows } from '@everstack/ui/rows'
import { FeatureGatedError } from '@/components/ee/feature-gated-error'
import { FeatureKey } from '@/config/features'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PrimaryAction } from '@/components/layout/shell/toolbar-controls'
import { usePermissions } from '@/hooks/auth'
import {
  useEvaluations,
  useEvaluation,
  useDatasetQuality,
  useReviewQuality,
  useSamplingEvalRules,
  useTrafficQuality,
} from '@/hooks/evaluations/use-evals'
import { useScoreConfigs } from '@/hooks/evaluations/use-score-configs'
import { useAnnotationQueues } from '@/hooks/evaluations/use-annotations'
import { QueueStatus } from '@/server/annotations'
import { replayMask } from '@/lib/replay-privacy'
import { EvaluationViews } from './overview-controls'
import { Picker } from './definition-fields'
import { countLabel } from './outcomes'
import {
  describeMeasure,
  buildQualityRows,
  datasetIssue,
  qualityComparison,
  type QualityRow,
} from './quality'
import { EvidenceCells, type EvidenceState } from './quality-evidence'

const columns =
  'grid min-w-0 grid-cols-1 divide-[var(--es-edge)] border-b border-[var(--es-edge)] @[810px]:grid-cols-[minmax(0,0.72fr)_repeat(3,minmax(0,1.12fr))] @[810px]:divide-x'
const label =
  'flex flex-wrap items-center gap-x-2 gap-y-0.5 px-4 py-2 text-xs font-medium text-brand-main-100 [&_svg]:size-3 [&_svg]:text-brand-main-300'
const subtle = 'text-xs font-normal text-brand-main-300'
const link =
  'text-brand-main-100 underline decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50'
const picker = 'h-7 min-w-0 max-w-48 shrink-0 gap-2 px-2.5 text-xs'
type Filters = { days?: number; evaluation?: string }
const periods = [1, 7, 14, 30].map((n) => ({
  id: String(n),
  label: n === 1 ? 'Last 24 hours' : `Last ${n} days`,
}))
const status = (q: { isPending: boolean; isError: boolean }) =>
  q.isPending ? 'loading' : q.isError ? 'unavailable' : 'ready'

function QualitySummary({
  rows,
  total,
  partial,
}: {
  rows: QualityRow[]
  total: number
  partial: boolean
}) {
  const regressed = rows.find((row) => row.datasets.some(datasetIssue))
  const run = regressed?.datasets.find(datasetIssue)
  const flagged = rows.find((row) =>
    row.live.some((m) => m.flags > 0 || m.failed),
  )
  const sample = flagged?.live.find((m) => m.flags > 0 || m.failed)
  const review = rows
    .find((row) => row.reviews.some((m) => m.waiting))
    ?.reviews.find((m) => m.waiting)
  const issue = run && datasetIssue(run)
  const comparison =
    run && issue === 'regression' ? qualityComparison(run) : undefined
  const headline = run && regressed && (
    <>
      {issue === 'failed'
        ? `The latest ${regressed.scorer.name} run failed`
        : issue === 'incomplete'
          ? `${regressed.scorer.name} has incomplete results`
          : `${regressed.scorer.name} ${issue === 'regression' ? 'fell' : 'missed its minimum'}`}{' '}
      on {run.datasetName}.
    </>
  )
  const count = rows.length
  return (
    <div className="px-4 py-3.5 text-sm leading-relaxed [overflow-wrap:anywhere]">
      <strong className="font-medium text-brand-main-50">
        {count
          ? `${count} of ${countLabel(total, 'measure')} ${count === 1 ? 'needs' : 'need'} you.`
          : partial
            ? 'Some sources are unavailable.'
            : `No open issues across ${countLabel(total, 'measure')}.`}
      </strong>{' '}
      {headline && (
        <>
          {comparison ? (
            <Link
              to="/evaluations/runs/compare"
              search={comparison}
              className="text-danger hover:underline"
            >
              {headline}
            </Link>
          ) : (
            <Link
              to="/evaluations/runs/$runId"
              params={{ runId: run.runId }}
              className="text-danger hover:underline"
            >
              {headline}
            </Link>
          )}{' '}
        </>
      )}
      {sample && flagged && (
        <>
          <Link
            className={cn(
              sample.failed ? 'text-danger' : 'text-warning',
              'hover:underline',
            )}
            to="/evaluations/online-evals"
            search={{ rule: sample.rule?.id }}
          >
            {sample.failed
              ? `${sample.rule?.name} could not score live traffic.`
              : `${flagged.scorer.name} flagged ${countLabel(sample.flags, 'live answer')}.`}
          </Link>{' '}
        </>
      )}
      {review && (
        <Link
          className="hover:underline"
          to="/evaluations/annotation-queues/$queueId"
          params={{ queueId: review.queueId }}
        >
          {review.queueName} has {countLabel(review.waiting, 'answer')} waiting.
        </Link>
      )}
      {!partial &&
        !rows.length &&
        'This view shows the latest dataset run for each measure, live scores and recent reviews.'}
    </div>
  )
}

export function Quality({
  filters,
  needs,
  children,
}: {
  filters: Filters
  needs: boolean
  children: ReactNode
}) {
  const { can } = usePermissions()
  const navigate = useNavigate()
  const { days = 7, evaluation: evaluationId } = filters
  const scorers = useScoreConfigs()
  const saved = useEvaluations()
  const options = saved.data?.pages.flatMap((p) => p.evaluations) ?? []
  const inPage = options.find((e) => e.id === evaluationId)
  const other = useEvaluation(evaluationId && !inPage ? evaluationId : '')
  const current = inPage ?? other.data
  const results = useDatasetQuality(evaluationId)
  const live = useTrafficQuality({ days, evaluationId })
  const rules = useSamplingEvalRules(false, evaluationId)
  const reviews = useReviewQuality({ days, evaluationId })
  const queues = useAnnotationQueues()
  const waiting = queues.data?.reduce(
    (n, q) =>
      n +
      (q.status === QueueStatus.ACTIVE
        ? q.itemsPending + q.itemsInProgress
        : 0),
    0,
  )
  const rows = buildQualityRows({
    scorers: scorers.data ?? [],
    datasets: results.data?.measures,
    traffic: live.data?.measures,
    reviews: reviews.data?.measures,
    rules: rules.data,
    evaluationId,
    selectedScorers: current?.scorerConfigIds,
  })
  const attention = rows.filter((row) => row.priority > 0)
  const shown = needs ? attention : rows
  const state: EvidenceState = {
    datasets: status(results),
    live: status(live),
    reviews: status(reviews),
  }
  const loading =
    scorers.isPending ||
    results.isPending ||
    saved.isPending ||
    !!(evaluationId && !inPage && other.isPending)
  const failures = [
    { source: 'Dataset results', q: results },
    { source: 'Live scores', q: live },
    { source: 'Review activity', q: reviews },
    { source: 'Live rules', q: rules },
    { source: 'Saved evals', q: saved },
  ].filter((f) => f.q.isError)
  const filter = (change: Filters) =>
    void navigate({
      to: '/evaluations',
      search: { ...filters, ...change, view: needs ? 'needs' : undefined },
    })
  const selectors = (
    <>
      <Picker
        options={periods}
        value={String(days)}
        onChange={(d) => filter({ days: Number(d) })}
        className={picker}
        placeholder="Period for live scores and grades"
      />
      <Picker
        value={evaluationId ?? 'all'}
        placeholder="Filter by evaluation"
        className={picker}
        onChange={(v) => {
          if (v === 'more') {
            void saved.fetchNextPage()
            return
          }
          filter({ evaluation: v === 'all' ? undefined : v })
        }}
        options={[
          { id: 'all', label: 'All evaluations' },
          ...(evaluationId && !inPage
            ? [
                {
                  id: evaluationId,
                  label:
                    current?.name ??
                    (other.isError ? 'Eval unavailable' : 'Loading…'),
                },
              ]
            : []),
          ...options.map((e) => ({ id: e.id, label: e.name })),
          ...(saved.hasNextPage
            ? [
                {
                  id: 'more',
                  label: saved.isFetchingNextPage
                    ? 'Loading…'
                    : 'Load more evals',
                },
              ]
            : []),
        ]}
      />
    </>
  )
  return (
    <div className="@container flex h-full min-w-0 flex-col text-[13px] text-brand-main-100">
      <PageToolbar>
        <EvaluationViews
          view={needs ? 'needs' : 'quality'}
          total={loading ? undefined : rows.length}
          attention={loading ? undefined : attention.length}
          filters={filters}
        />
        <div
          className="ml-auto hidden items-center gap-1.5 lg:flex"
          {...replayMask}
        >
          {selectors}
        </div>
      </PageToolbar>
      {can('resource:create') && (
        <PageTabsTrailing>
          <PrimaryAction
            label="New eval"
            compact
            className="h-7"
            onClick={() => void navigate({ to: '/evaluations/new' })}
          />
        </PageTabsTrailing>
      )}
      <div
        className="min-h-0 flex-1 overflow-y-auto scrollbar-macos"
        {...replayMask}
      >
        <div className="flex flex-wrap items-center gap-1.5 border-b border-[var(--es-edge)] px-4 py-2 lg:hidden">
          {selectors}
        </div>
        {failures.map(({ source, q }) => (
          <div
            key={source}
            role="alert"
            className="flex items-center gap-2 border-b border-[var(--es-edge)] px-4 py-2 text-xs text-brand-main-300"
          >
            {source} unavailable.{' '}
            <button
              type="button"
              className={link}
              onClick={() => void q.refetch()}
            >
              Try again
            </button>
          </div>
        ))}
        {scorers.isError && !scorers.data ? (
          <FeatureGatedError
            featureKey={FeatureKey.EVALUATIONS}
            featureName="Evaluations"
            error={scorers.error}
            onRetry={scorers.refetch}
          />
        ) : loading ? (
          <SkelRows count={6} label="Loading measures" bare />
        ) : other.isError && evaluationId && !inPage ? (
          <div className="px-4 py-8">
            Could not load the selected eval.{' '}
            <button
              type="button"
              className={link}
              onClick={() => filter({ evaluation: undefined })}
            >
              Show all
            </button>
          </div>
        ) : !rows.length && !evaluationId && !options.length ? (
          children
        ) : !rows.length ? (
          <div className="px-4 py-8">
            No active measures yet.{' '}
            <Link
              className={link}
              to={
                evaluationId
                  ? '/evaluations/$evaluationId'
                  : '/evaluations/score-configs'
              }
              params={{ evaluationId: evaluationId ?? '' }}
            >
              {evaluationId ? 'Open eval' : 'Choose a scorer'}
            </Link>
          </div>
        ) : (
          <>
            <QualitySummary
              total={rows.length}
              rows={attention}
              partial={failures.length > 0}
            />
            {!shown.length ? (
              <div className="px-4 py-3">
                <Link to="/evaluations" search={filters} className={link}>
                  Show every measure
                </Link>
              </div>
            ) : (
              <div role="table" aria-label="Quality by measure">
                <div role="row" className={cn(columns, 'hidden @[810px]:grid')}>
                  <div className={label} role="columnheader">
                    Measure
                  </div>
                  <div className={label} role="columnheader">
                    <Database />
                    On datasets
                    <span className={subtle}>latest run vs. baseline</span>
                  </div>
                  <div className={label} role="columnheader">
                    <Zap />
                    On live traffic
                    <span className={subtle}>
                      {days === 1 ? 'last 24 hours' : `last ${days} days`}
                    </span>
                  </div>
                  <div className={label} role="columnheader">
                    <UsersRound />
                    By people<span className={subtle}>grades vs. scorer</span>
                  </div>
                </div>
                {shown.map((row) => {
                  const s = row.scorer
                  return (
                    <div role="row" className={columns} key={s.id}>
                      <div
                        role="rowheader"
                        className="space-y-1 px-4 py-2.5 leading-5 [overflow-wrap:anywhere] @max-[810px]:bg-[var(--es-hover)]"
                      >
                        <Link
                          className="font-medium text-brand-main-50 hover:underline"
                          to="/evaluations/score-configs/$configId"
                          params={{ configId: s.id }}
                          search={{
                            history: row.datasets.length
                              ? 'run'
                              : row.live.length
                                ? 'traffic'
                                : 'review',
                          }}
                        >
                          {s.name}
                        </Link>
                        <p
                          className={cn(subtle, 'line-clamp-4 leading-[1.55]')}
                        >
                          {s.description.trim()}
                          {s.description.trim() &&
                          !/[.!?]$/.test(s.description.trim())
                            ? '. '
                            : s.description
                              ? ' '
                              : ''}
                          {describeMeasure(s)}
                        </p>
                      </div>
                      <EvidenceCells
                        state={state}
                        row={row}
                        days={days}
                        evaluationId={evaluationId}
                      />
                    </div>
                  )
                })}
              </div>
            )}
          </>
        )}
      </div>
      {!loading && rows.length > 0 && (
        <footer
          className={cn(
            subtle,
            'flex flex-wrap gap-x-5 gap-y-1 border-t border-[var(--es-edge)] px-4 py-2.5',
          )}
        >
          <span>{countLabel(shown.length, 'measure')}</span>
          <span className="hidden @[760px]:inline">
            Live scores and grades cover{' '}
            {days === 1 ? 'the last 24 hours' : `the last ${days} days`}.
            Pending reviews stay visible.
          </span>
          {waiting !== undefined && (
            <Link
              className="hover:text-brand-main-50"
              to="/evaluations/annotation-queues"
            >
              {countLabel(waiting, 'response')} waiting across all queues
            </Link>
          )}
        </footer>
      )}
    </div>
  )
}
