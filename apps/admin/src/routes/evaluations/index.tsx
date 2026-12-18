import { Quality } from '@/components/evaluations/quality-overview'
import { createFileRoute, Link, useNavigate } from '@tanstack/react-router'
import {
  FlaskConical,
  ArrowRight,
  Clock3,
  Database,
  GitCompare,
  Play,
  SearchX,
  Zap,
} from 'lucide-react'
import { z } from 'zod'
import { RelativeTime } from '@everstack/admin-core'
import { Button, toast } from '@everstack/ui/components'
import { SkelLine, SkelRows } from '@everstack/ui/rows'
import { cn } from '@everstack/utils/functions/cn'
import { FeatureGatedError } from '@/components/ee/feature-gated-error'
import { FeatureKey } from '@/config/features'
import { usePermissions } from '@/hooks/auth'
import {
  useEvaluations,
  useLaunchEvaluation,
  useSamplingEvalRules,
} from '@/hooks/evaluations/use-evals'
import { useAnnotationQueues } from '@/hooks/evaluations/use-annotations'
import { useDatasets } from '@/hooks/evaluations/use-datasets'
import { useScoreConfigs } from '@/hooks/evaluations/use-score-configs'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import {
  PrimaryAction,
  QUIET_BUTTON,
  ToolbarSearch,
} from '@/components/layout/shell/toolbar-controls'
import {
  ActivityStrip,
  EvaluationViews,
  EvaluationsGate,
  OutcomeLabel,
} from '@/components/evaluations/overview-controls'
import {
  automatic,
  countLabel,
  evaluationOutcome,
  runSummary,
  scheduleText,
  targetName,
  triggerText,
} from '@/components/evaluations/outcomes'
import type { Evaluation } from '@/server/evals'
import type { Dataset } from '@/server/datasets'

export const Route = createFileRoute('/evaluations/')({
  validateSearch: z.object({
    view: z.enum(['saved', 'needs', 'attention']).optional().catch(undefined),
    days: z.coerce
      .number()
      .refine((value) => [1, 7, 14, 30].includes(value))
      .optional()
      .catch(undefined),
    evaluation: z.string().min(1).optional().catch(undefined),
    q: z.string().optional().catch(undefined),
  }),
  component: Home,
})

function Home() {
  const search = Route.useSearch()
  const { can } = usePermissions()
  const saved =
    search.view === 'saved' || search.view === 'attention' || !!search.q
  return (
    <EvaluationsGate>
      {saved ? (
        <EvaluationsHome />
      ) : (
        <Quality
          filters={{ days: search.days, evaluation: search.evaluation }}
          needs={search.view === 'needs'}
        >
          <FirstEval canCreate={can('resource:create')} />
        </Quality>
      )}
    </EvaluationsGate>
  )
}

const columns =
  'grid items-center gap-x-4 gap-y-2 px-4 grid-cols-[minmax(0,1fr)_auto] @[760px]:grid-cols-[minmax(0,1.25fr)_minmax(0,1fr)_minmax(0,1.4fr)_6.25rem] @[935px]:grid-cols-[minmax(0,1.25fr)_minmax(0,1fr)_minmax(0,1.4fr)_7.5rem_6.25rem] @[1150px]:grid-cols-[minmax(0,1.25fr)_minmax(0,1fr)_minmax(0,1.4fr)_7.5rem_minmax(0,1fr)_6.25rem]'
const subline = 'block truncate text-xs leading-5 text-brand-main-300'
const textLink =
  'text-brand-main-100 underline decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50'

function EvaluationsHome() {
  const navigate = Route.useNavigate()
  const search = Route.useSearch()
  const { can } = usePermissions()
  const query = useEvaluations()
  const { data: datasets } = useDatasets()
  const { data: rules } = useSamplingEvalRules()
  const { data: queues } = useAnnotationQueues()
  const create = can('resource:create')
  const q = search.q?.toLowerCase().trim() ?? ''
  const datasetsById = new Map(datasets?.map((ds) => [ds.id, ds]))
  const list = query.data?.pages.flatMap((page) => page.evaluations) ?? []
  const total = query.data?.pages[0]?.total ?? 0
  const pending =
    queues?.reduce(
      (sum, queue) =>
        sum +
        (queue.status === 1 ? queue.itemsPending + queue.itemsInProgress : 0),
      0,
    ) ?? 0
  const liveErrors =
    rules?.filter((rule) => !!rule.lastRunError && rule.enabled) ?? []
  const attention = list.filter((e) => evaluationOutcome(e).attention)
  const filtered = (search.view === 'attention' ? attention : list)
    .filter(
      (e) =>
        !q ||
        [
          e.name,
          targetName(e),
          e.description,
          datasetsById.get(e.datasetId)?.name,
        ].some((v) => v?.toLowerCase().includes(q)),
    )
    .sort(
      (a, b) =>
        Number(evaluationOutcome(b).attention) -
        Number(evaluationOutcome(a).attention),
    )
  const newEval = () => void navigate({ to: '/evaluations/new' })

  return (
    <div className="@container flex h-full min-w-0 flex-col text-[13px] text-brand-main-100">
      <PageToolbar>
        <EvaluationViews
          view={search.view === 'attention' ? 'attention' : 'saved'}
          attention={attention.length + liveErrors.length}
        />
        <div className="ml-auto flex shrink-0 items-center">
          <ToolbarSearch
            compact
            label="Search evaluations"
            placeholder="Search evals"
            value={search.q ?? ''}
            onChange={(value) =>
              void navigate({
                search: (prev) => ({ ...prev, q: value || undefined }),
                replace: true,
              })
            }
          />
        </div>
      </PageToolbar>
      {create && (
        <PageTabsTrailing>
          <PrimaryAction
            label="New eval"
            compact
            className="h-7"
            onClick={newEval}
          />
        </PageTabsTrailing>
      )}
      <div className="min-h-0 flex-1 overflow-y-auto scrollbar-macos">
        {query.isPending ? (
          <>
            <SkelLine className="my-6 ml-4 w-2/5" />
            <SkelRows label="Loading evaluations" count={5} bare />
          </>
        ) : query.isError && !query.data ? (
          <FeatureGatedError
            featureKey={FeatureKey.EVALUATIONS}
            featureName="Evaluations"
            error={query.error}
            onRetry={query.refetch}
          />
        ) : (
          <>
            {(total > 0 || liveErrors.length > 0) && (
              <div className="flex flex-wrap items-baseline gap-x-1.5 gap-y-1 px-4 py-4 text-sm leading-relaxed">
                <span className="font-medium text-brand-main-50">
                  {countLabel(total, 'saved eval')}.
                </span>
                {attention.length ? (
                  <Link
                    to="/evaluations/$evaluationId"
                    params={{ evaluationId: attention[0].id }}
                    className="max-w-full truncate text-danger hover:underline"
                  >
                    {attention[0].name} ·{' '}
                    {evaluationOutcome(attention[0]).label.toLowerCase()}.
                  </Link>
                ) : query.hasNextPage ? (
                  'No issues on this page.'
                ) : total > 0 && list.every((e) => !e.latestRun) ? (
                  'Ready for a first run.'
                ) : total > 0 ? (
                  'No flagged results in the latest runs.'
                ) : null}
                {attention.length > 1 && (
                  <Link
                    className={textLink}
                    to="/evaluations"
                    search={{ view: 'attention' }}
                  >
                    {attention.length - 1} more need attention.
                  </Link>
                )}
                {liveErrors.length > 0 && (
                  <Link
                    to="/evaluations/online-evals"
                    className="text-warning hover:underline"
                  >
                    {countLabel(liveErrors.length, 'live rule')} failed.
                  </Link>
                )}
                {pending > 0 && (
                  <Link
                    to="/evaluations/annotation-queues"
                    className={textLink}
                  >
                    {countLabel(pending, 'response')} awaiting review.
                  </Link>
                )}
              </div>
            )}
            {total === 0 && search.view !== 'attention' && !q ? (
              <FirstEval canCreate={create} />
            ) : filtered.length ? (
              <>
                <div
                  aria-hidden
                  className={cn(
                    columns,
                    'hidden border-b border-[var(--es-edge)] pb-2 pt-1 text-xs text-brand-main-400 @[760px]:grid',
                  )}
                >
                  <span>Evaluation</span>
                  <span>Dataset</span>
                  <span>Latest result</span>
                  <span className="hidden @[935px]:block">Last 12 runs</span>
                  <span className="hidden @[1150px]:block">Runs when</span>
                </div>
                <ul className="divide-y divide-[var(--es-edge)]">
                  {filtered.map((e) => (
                    <EvaluationRow
                      key={e.id}
                      e={e}
                      dataset={datasetsById.get(e.datasetId)}
                      canRun={create}
                    />
                  ))}
                </ul>
              </>
            ) : (
              <div className="flex flex-col items-center gap-2 px-6 py-16 text-center">
                <SearchX className="mb-1 size-5 text-brand-main-400" />
                <p>
                  {q
                    ? 'No matching evaluations'
                    : liveErrors.length
                      ? 'Open live traffic to inspect failed rules.'
                      : 'No saved evaluations need attention.'}
                </p>
                <Link
                  className={textLink}
                  to="/evaluations"
                  search={{ view: 'saved' }}
                >
                  Show all saved evals
                </Link>
              </div>
            )}
            {query.isFetchNextPageError && (
              <p className="px-4 pt-3 text-danger" role="alert">
                More evaluations could not be loaded.
              </p>
            )}
            {query.hasNextPage && (
              <div className="flex items-center gap-3 border-t border-[var(--es-edge)] px-4 py-3 text-xs text-brand-main-300">
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => void query.fetchNextPage()}
                  disabled={query.isFetchingNextPage}
                >
                  Load more
                </Button>
                {list.length} of {total} loaded. Filters apply to loaded
                evaluations.
              </div>
            )}
          </>
        )}
      </div>
      <footer className="flex flex-wrap items-center gap-x-5 gap-y-1 border-t border-[var(--es-edge)] px-4 py-2.5 text-xs text-brand-main-300">
        {total > 0 && <span>{countLabel(filtered.length, 'eval')} shown</span>}
        <Link className="hover:text-brand-main-50" to="/evaluations/runs">
          All runs and comparisons
        </Link>
        <Link
          className="inline-flex items-center gap-1.5 hover:text-brand-main-50"
          to="/evaluations/online-evals"
        >
          <Zap className="size-3" />
          Live traffic{rules ? ` · ${countLabel(rules.length, 'rule')}` : ''}
        </Link>
        <Link
          className="hover:text-brand-main-50"
          to="/evaluations/annotation-queues"
        >
          Review{queues ? ` · ${pending} pending` : ''}
        </Link>
      </footer>
    </div>
  )
}

function EvaluationRow({
  e,
  dataset,
  canRun,
}: {
  e: Evaluation
  dataset?: Dataset
  canRun: boolean
}) {
  const run = e.latestRun
  const outcome = evaluationOutcome(e)
  const navigate = useNavigate()
  const launch = useLaunchEvaluation()
  const isRunning = run?.status === 'running' || run?.status === 'pending'
  const baseline = run?.baselineRunId || e.baselineRunId
  const diff =
    run &&
    baseline &&
    baseline !== run.id &&
    run.status === 'completed' &&
    outcome.attention
  async function start() {
    try {
      const next = await launch.mutateAsync(e)
      void navigate({
        to: '/evaluations/runs/$runId',
        params: { runId: next.id },
      })
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : 'Could not start this evaluation.',
      )
    }
  }
  return (
    <li
      className={cn(
        columns,
        'relative py-3 transition-colors hover:bg-[var(--es-hover)] focus-within:bg-[var(--es-hover)]',
      )}
    >
      <div className="min-w-0">
        <Link
          to="/evaluations/$evaluationId"
          params={{ evaluationId: e.id }}
          className="block truncate font-medium text-brand-main-50 outline-none after:absolute after:inset-0 focus-visible:after:ring-2 focus-visible:after:ring-inset focus-visible:after:ring-[var(--es-focus)]"
        >
          {e.name}
        </Link>
        <span className={subline}>{targetName(e)}</span>
      </div>
      <div className="hidden min-w-0 @[760px]:block">
        <span className="block truncate">
          {dataset?.name || 'Dataset unavailable'}
        </span>
        <span className={subline}>
          {e.datasetVersionId
            ? 'Pinned version'
            : dataset
              ? countLabel(dataset.itemCount, 'example')
              : 'Check dataset'}
        </span>
      </div>
      <div className="min-w-0 @max-[760px]:col-span-2 @max-[760px]:row-start-2">
        <OutcomeLabel result={outcome} />
        <span className={subline}>{e.scheduleError || runSummary(run)}</span>
        {run && (
          <span className="text-xs text-brand-main-400 @[1150px]:hidden">
            {triggerText(run)} · <RelativeTime value={run.createdAt} />
          </span>
        )}
      </div>
      <div className="hidden min-w-0 @[935px]:block">
        <ActivityStrip evaluation={e} />
      </div>
      <div className="hidden min-w-0 @[1150px]:block">
        <span className="block truncate">{scheduleText(e)}</span>
        <span className={subline}>
          {run ? (
            <>
              {triggerText(run)} · <RelativeTime value={run.createdAt} />
            </>
          ) : (
            'No history'
          )}
        </span>
      </div>
      <div className="relative z-[1] justify-self-end @max-[760px]:col-start-2 @max-[760px]:row-start-1">
        {diff ? (
          <Link
            className={QUIET_BUTTON}
            to="/evaluations/runs/compare"
            search={{ runs: `${baseline},${run.id}` }}
          >
            <GitCompare />
            Compare
          </Link>
        ) : run && (isRunning || outcome.attention || !canRun) ? (
          <Link
            className={QUIET_BUTTON}
            to="/evaluations/runs/$runId"
            params={{ runId: run.id }}
          >
            View run
            <ArrowRight />
          </Link>
        ) : (
          canRun && (
            <button
              type="button"
              className={QUIET_BUTTON}
              disabled={launch.isPending}
              onClick={() => void start()}
            >
              <Play />
              {launch.isPending ? 'Starting…' : 'Run now'}
            </button>
          )
        )}
      </div>
    </li>
  )
}

function FirstEval({ canCreate }: { canCreate: boolean }) {
  const { data: datasets } = useDatasets()
  const { data: scorers } = useScoreConfigs()
  const ready =
    datasets?.some((ds) => ds.itemCount > 0) && scorers?.some(automatic)
  return (
    <div>
      <ListEmpty
        icon={FlaskConical}
        title="Run the same test every time you change a prompt"
        action={
          canCreate && (
            <Button asChild size="sm">
              <Link to="/evaluations/new">
                Create your first eval
                <ArrowRight className="size-3.5" />
              </Link>
            </Button>
          )
        }
      >
        Choose a model, a set of examples and a way to grade each response. Save
        a minimum score to check every run.
      </ListEmpty>
      <div className="mx-auto grid max-w-2xl gap-1 px-5 pb-8">
        <Link
          to="/evaluations/datasets"
          className="flex items-center gap-3 rounded-md px-3 py-3 hover:bg-[var(--es-hover)]"
        >
          <Database className="size-4 text-brand-main-400" />
          <span>
            {datasets?.length
              ? 'Explore your datasets'
              : 'Import examples or add them by hand'}
          </span>
          <ArrowRight className="ml-auto size-3.5" />
        </Link>
        {!ready && (
          <Link
            to="/evaluations/score-configs"
            className="flex items-center gap-3 rounded-md px-3 py-3 hover:bg-[var(--es-hover)]"
          >
            <GitCompare className="size-4 text-brand-main-400" />
            Choose how to grade responses
            <ArrowRight className="ml-auto size-3.5" />
          </Link>
        )}
        <Link
          to="/evaluations/runs"
          className="flex items-center gap-3 rounded-md px-3 py-3 hover:bg-[var(--es-hover)]"
        >
          <Clock3 className="size-4 text-brand-main-400" />
          Find a previous run to reuse
          <ArrowRight className="ml-auto size-3.5" />
        </Link>
      </div>
    </div>
  )
}
