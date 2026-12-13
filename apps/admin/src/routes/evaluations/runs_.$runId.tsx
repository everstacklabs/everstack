import { optionalPage } from '@/components/evaluations/route-values'
import { useEffect, useRef, useState } from 'react'
import { Link, createFileRoute } from '@tanstack/react-router'
import { useDebounce } from '@/hooks/use-debounce'
import { z } from 'zod'
import { cn } from '@everstack/utils/functions/cn'
import { RelativeTime } from '@everstack/admin-core'
import { ui } from '@everstack/ui'
import { Button } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import {
  CircleAlert,
  FlaskConical,
  ListChecks,
  ChevronRight,
  Flag,
} from 'lucide-react'
import { Code, ConnectError } from '@everstack/client'
import { FeatureKey } from '@/config/features'
import { FeatureGatedError } from '@/components/ee/feature-gated-error'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import {
  DetailHeading,
  QUIET_BUTTON,
  ToolbarSearch,
} from '@/components/layout/shell/toolbar-controls'
import { PageViews } from '@/components/layout/shell/page-views'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import {
  useEvalRun,
  useEvalRunItems,
  useEvaluation,
} from '@/hooks/evaluations/use-evals'
import { useDataset } from '@/hooks/evaluations/use-datasets'
import { EvalItemSheet } from '@/components/evaluations/eval-item-sheet'
import {
  EvaluationsGate,
  OutcomeLabel,
} from '@/components/evaluations/overview-controls'
import {
  countLabel,
  runOutcome,
  runScores,
  summaryValue,
  scoreText,
  targetName,
  triggerText,
} from '@/components/evaluations/outcomes'
import { RunActions } from '@/components/evaluations/run-actions'
import {
  inputPreview,
  readable,
  scoresFor,
} from '@/components/evaluations/results'
import type { EvalRun } from '@/server/evals'

const searchSchema = z.object({
  item: z.string().optional(),
  page: optionalPage,
  filter: z.enum(['failed', 'zero']).optional().catch(undefined),
})
export const Route = createFileRoute('/evaluations/runs_/$runId')({
  validateSearch: searchSchema,
  component: () => (
    <EvaluationsGate>
      <RunPage />
    </EvaluationsGate>
  ),
})

const muted = 'text-xs leading-5 text-brand-main-300'
const columns =
  'grid grid-cols-[minmax(0,1fr)_1rem] gap-x-4 gap-y-1 px-4 py-3 text-left @[720px]:grid-cols-[minmax(0,1fr)_minmax(0,1.4fr)_minmax(0,1fr)_5rem_1rem] @[1000px]:grid-cols-[minmax(0,1fr)_minmax(0,1.3fr)_minmax(0,1fr)_minmax(0,1fr)_5rem_1rem]'

function RunPage() {
  const { runId } = Route.useParams()
  const query = useEvalRun(runId)
  if (query.data) return <Results key={runId} run={query.data} />
  return (
    <>
      <PageToolbar>
        <DetailHeading
          backTo="/evaluations/runs"
          backLabel="All runs"
          title="Run results"
        />
      </PageToolbar>
      {query.isPending ? (
        <SkelRows label="Loading run" count={6} />
      ) : query.error instanceof ConnectError &&
        query.error.code !== Code.NotFound ? (
        <FeatureGatedError
          featureKey={FeatureKey.EVALUATIONS}
          featureName="Run results"
          error={query.error}
          onRetry={query.refetch}
        />
      ) : query.error && !(query.error instanceof ConnectError) ? (
        <ListEmpty
          icon={CircleAlert}
          title="Could not load this run"
          action={
            <Button variant="outline" onClick={() => void query.refetch()}>
              Retry
            </Button>
          }
        >
          {query.error.message}
        </ListEmpty>
      ) : (
        <ListEmpty icon={FlaskConical} title="Run unavailable">
          This run was deleted or is outside this workspace.
        </ListEmpty>
      )}
    </>
  )
}

function Results({ run }: { run: EvalRun }) {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  const update = (fields: Partial<z.infer<typeof searchSchema>>) =>
    void navigate({ search: (prev) => ({ ...prev, ...fields }), replace: true })
  const { data: dataset } = useDataset(run.datasetId)
  const evaluation = useEvaluation(run.evaluationId)
  const active = run.status === 'running' || run.status === 'pending'
  const limit = 50
  const page = search.page ?? 1
  const offset = (page - 1) * limit
  // Search may contain customer content. Only opaque identifiers and
  // predefined filters belong in links or browser history.
  const [term, setTerm] = useState('')
  const keyword = useDebounce(term.trim(), 250)
  const filter = search.filter
  const params = {
    runId: run.id,
    offset,
    limit,
    status: filter === 'failed' ? 'failed' : undefined,
    zeroScores: filter === 'zero',
    search: keyword || undefined,
  }
  const examples = useEvalRunItems(params, active)
  const refetch = examples.refetch
  const wasActive = useRef(active)
  useEffect(() => {
    if (wasActive.current && !active) void refetch()
    wasActive.current = active
  }, [active, refetch])
  const rows = examples.data?.items ?? []
  const total = examples.data?.total ?? 0
  const selected = rows.findIndex((row) => row.id === search.item)
  const exact = useEvalRunItems(
    { runId: run.id, itemId: search.item, limit: 1 },
    active,
    !!search.item && selected < 0,
  )
  const item =
    selected >= 0
      ? rows[selected]
      : search.item
        ? exact.data?.items.find((row) => row.id === search.item)
        : undefined
  const processed = run.completedItems + run.failedItems
  const scores = runScores(run)
  const pinned = evaluation.data?.baselineRunId || run.baselineRunId
  const head = evaluation.data
  return (
    <div className="@container flex h-full min-w-0 flex-col text-[13px] text-brand-main-100">
      <PageToolbar>
        <div className="min-w-0 flex-1 basis-0">
          <DetailHeading
            backTo={head ? `/evaluations/${head.id}` : '/evaluations/runs'}
            backLabel={head ? 'Eval' : 'All runs'}
            title={run.name || 'Run results'}
            meta={run.runNumber ? `Run ${run.runNumber}` : undefined}
          />
        </div>
        <RunActions run={run} baseline={pinned} />
      </PageToolbar>
      <div className="min-h-0 flex-1 overflow-y-auto scrollbar-macos">
        <div className="space-y-2 border-b border-[var(--es-edge)] px-4 py-4">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <OutcomeLabel result={runOutcome(run)} />
            <span className="break-words font-medium text-brand-main-50">
              {targetName(run)}
            </span>
            {dataset && (
              <Link
                className="max-w-full truncate underline decoration-[var(--es-edge-strong)] underline-offset-4"
                to="/evaluations/datasets/$datasetId"
                params={{ datasetId: run.datasetId }}
              >
                {dataset.name}
                {run.datasetVersionId ? ' · pinned' : ''}
              </Link>
            )}
            {run.isBaseline && (
              <span className="inline-flex items-center gap-1 text-xs">
                <Flag className="size-3" />
                Pinned baseline
              </span>
            )}
            <span className={cn(muted, 'ml-auto')}>
              {triggerText(run)} · <RelativeTime value={run.createdAt} />
            </span>
          </div>
          {run.description && <p className={muted}>{run.description}</p>}
          {run.failureReason && (
            <p role="alert" className="break-words text-danger">
              {run.failureReason}
            </p>
          )}
          {typeof run.regressionResult?.rationale === 'string' && (
            <p className="leading-5 text-brand-main-200">
              {run.regressionResult.rationale}
            </p>
          )}
          <div className="flex flex-wrap items-center gap-3 text-xs tabular-nums text-brand-main-300">
            <span>
              {run.totalItems
                ? `${processed} of ${countLabel(run.totalItems, 'example')} processed`
                : active
                  ? 'Preparing examples…'
                  : 'No examples processed'}
            </span>
            {run.failedItems > 0 && (
              <button
                className="text-danger underline underline-offset-4"
                onClick={() => update({ filter: 'failed', page: undefined })}
              >
                {run.failedItems} failed
              </button>
            )}
            {run.evaluationRevision > 0 && (
              <span>Revision {run.evaluationRevision}</span>
            )}
            {head && head.name !== run.name && (
              <Link
                to="/evaluations/$evaluationId"
                params={{ evaluationId: head.id }}
                className="underline"
              >
                {head.name}
              </Link>
            )}
            {active && (
              <ui.Progress
                value={
                  run.totalItems
                    ? Math.round((processed / run.totalItems) * 100)
                    : 0
                }
                className="h-1 w-32"
              />
            )}
          </div>
          {!!(scores.length || run.gateResults.length) && (
            <div className="flex flex-wrap gap-x-6 gap-y-2 pt-1">
              {Array.from(
                new Set([
                  ...run.gateResults.map((g) => g.scorerName),
                  ...scores.map((s) => s.name),
                ]),
              ).map((name) => {
                const gate = run.gateResults.find((g) => g.scorerName === name)
                const score = scores.find((s) => s.name === name)
                const failed = gate && !gate.passed && !active
                return (
                  <div key={name} className="max-w-full">
                    <span className={cn(muted, 'block truncate')}>{name}</span>
                    <span
                      className={cn(
                        'break-words font-medium tabular-nums text-brand-main-50',
                        failed && 'text-danger',
                      )}
                    >
                      {score
                        ? summaryValue(score)
                        : active
                          ? 'Pending'
                          : 'Missing'}
                    </span>
                    {gate && (
                      <span
                        className={cn(
                          'ml-2 text-xs text-brand-main-300',
                          failed && 'text-danger',
                        )}
                      >
                        Minimum {scoreText(gate.gate?.minimum)}
                        {!active &&
                          (gate.passed
                            ? ' · Passed'
                            : gate.actual === undefined
                              ? ' · Incomplete'
                              : ' · Failed')}
                      </span>
                    )}
                  </div>
                )
              })}
            </div>
          )}
        </div>
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--es-edge)] px-3 py-2">
          <PageViews<'all' | 'failed' | 'zero'>
            label="Example filters"
            value={filter ?? 'all'}
            tabs={[
              { key: 'all', label: 'All examples', count: run.totalItems },
              {
                key: 'failed',
                label: 'Failed',
                count: run.failedItems,
                countTone: run.failedItems ? 'alert' : 'muted',
              },
              { key: 'zero', label: 'Zero or false' },
            ]}
            onChange={(v) => {
              update({ filter: v === 'all' ? undefined : v, page: undefined })
            }}
          />
          <ToolbarSearch
            label="Search examples"
            placeholder="Find input or response"
            compact
            value={term}
            onChange={(q) => {
              setTerm(q)
              if (page !== 1) update({ page: undefined })
            }}
          />
        </div>
        {search.item && !item && !exact.isPending && (
          <div role="alert" className="flex gap-3 px-4 py-2 text-danger">
            Could not open that example.{' '}
            <button onClick={() => update({ item: undefined })}>Dismiss</button>
          </div>
        )}
        {examples.isPending ? (
          <SkelRows label="Loading examples" count={5} bare />
        ) : examples.isError ? (
          <FeatureGatedError
            featureKey={FeatureKey.EVALUATIONS}
            featureName="Examples"
            error={examples.error}
            onRetry={examples.refetch}
          />
        ) : !rows.length ? (
          <ListEmpty
            icon={ListChecks}
            title={
              filter || keyword
                ? 'No matching examples'
                : active
                  ? 'Preparing examples'
                  : 'No results recorded'
            }
            action={
              (filter || keyword || offset > 0) && (
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => {
                    setTerm('')
                    update({ filter: undefined, page: undefined })
                  }}
                >
                  Clear filters
                </Button>
              )
            }
          >
            {active && !filter
              ? 'Results will appear as the run progresses.'
              : undefined}
          </ListEmpty>
        ) : (
          <>
            <div
              className={cn(
                columns,
                muted,
                'hidden border-b border-[var(--es-edge)] py-2 @[720px]:grid',
              )}
            >
              <span>Input</span>
              <span>Response</span>
              <span className="hidden @[1000px]:block">Expected</span>
              <span>Scores</span>
              <span className="text-right">Latency</span>
            </div>
            <ul className="divide-y divide-[var(--es-edge)]">
              {rows.map((row) => (
                <li key={row.id}>
                  <button
                    className={cn(
                      columns,
                      'w-full items-start hover:bg-[var(--es-hover)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[var(--es-focus)]',
                    )}
                    onClick={() => update({ item: row.id })}
                  >
                    <span className="line-clamp-2 whitespace-pre-wrap break-words text-brand-main-50">
                      {inputPreview(row.input) || 'Empty input'}
                    </span>
                    <span
                      className={cn(
                        'line-clamp-2 whitespace-pre-wrap break-words text-brand-main-200',
                        row.error && 'text-danger',
                      )}
                    >
                      {row.error || readable(row.output) || row.status}
                    </span>
                    <span className="hidden whitespace-pre-wrap break-words text-brand-main-300 @[1000px]:line-clamp-2">
                      {readable(row.expectedOutput) || 'None'}
                    </span>
                    <span className="flex flex-wrap gap-x-2 gap-y-1 text-xs leading-5 text-brand-main-300">
                      {scoresFor(row).map((s) => (
                        <span
                          key={s.name}
                          className={cn(
                            'max-w-full truncate',
                            s.low && 'text-danger',
                          )}
                        >
                          {s.name}{' '}
                          <b className="font-medium tabular-nums">{s.label}</b>
                        </span>
                      ))}
                    </span>
                    <span className="hidden text-right text-xs tabular-nums text-brand-main-300 @[720px]:block">
                      {row.latencyMs > 0n
                        ? `${row.latencyMs.toLocaleString()} ms`
                        : 'N/A'}
                    </span>
                    <ChevronRight className="size-4 text-brand-main-400 @max-[720px]:col-start-2 @max-[720px]:row-start-1" />
                  </button>
                </li>
              ))}
            </ul>
          </>
        )}
      </div>
      {(total > limit || page > 1) && (
        <div className="flex items-center justify-end gap-3 border-t border-[var(--es-edge)] px-4 py-2">
          <span className={cn(muted, 'mr-auto')}>
            {offset + 1} to {offset + rows.length} of {total}
          </span>
          <button
            className={QUIET_BUTTON}
            disabled={page === 1}
            onClick={() => update({ page: page - 1 })}
          >
            Previous
          </button>
          <button
            className={QUIET_BUTTON}
            disabled={offset + limit >= total}
            onClick={() => update({ page: page + 1 })}
          >
            Next
          </button>
        </div>
      )}
      {item && (
        <EvalItemSheet
          item={item}
          run={run}
          onClose={() => update({ item: undefined })}
          onPrevious={
            selected > 0
              ? () => update({ item: rows[selected - 1].id })
              : undefined
          }
          onNext={
            selected >= 0 && selected + 1 < rows.length
              ? () => update({ item: rows[selected + 1].id })
              : undefined
          }
        />
      )}
    </div>
  )
}
