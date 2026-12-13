import { useState } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { useQueryClient } from '@tanstack/react-query'
import { ArrowLeft, Play, RotateCcw, Square, Zap } from 'lucide-react'
import { Button, toast } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import { cn } from '@everstack/utils/functions/cn'
import { usePermissions } from '@/hooks/auth'
import {
  useCancelEvalRun,
  useRetryEvalRun,
  useCompareEvalRuns,
  useCreateEvalRun,
  useEvalRun,
  usePlaygroundPage,
} from '@/hooks/evaluations/use-evals'
import { useScoreConfigs } from '@/hooks/evaluations/use-score-configs'
import { useOrganizationId } from '@/hooks/evaluations/use-evaluation-org'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { PageViews } from '@/components/layout/shell/page-views'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { getActiveOrgId } from '@/lib/active-org'
import { replayMask } from '@/lib/replay-privacy'
import { newId } from '@/stores/playground-store'
import type {
  EvalRun,
  PlaygroundPage,
  PlaygroundSelection,
} from '@/server/evals'
import type { ScoreConfig } from '@/server/datasets'
import { automatic, countLabel } from '../outcomes'
import { primaryMeasure, runName, type Report } from '../comparison'
import { trafficScorer } from '../traffic'
import { Editor, SaveDraftPrompt } from './editor'
import { Answers, BenchScores } from './answers'
import {
  changes,
  draftProblem,
  experiment,
  initialDraft,
  payload,
  previousSelection,
  sourceName,
  type Draft,
  type Selection,
} from './draft'

type Search = {
  draft?: string
  candidate?: string
  against?: string
  measure?: string
}
const line = 'border-b border-[var(--es-edge)]'
const muted = 'text-xs leading-5 text-brand-main-300'
const inline =
  'text-xs text-brand-main-100 underline decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50'
const limit = 25

export function Workbench({ search }: { search: Search }) {
  const draft = useEvalRun(search.draft ?? '')
  const previous = previousSelection(draft.data)
  const id = search.draft ? previous?.runId : search.candidate
  const against = search.draft ? previous?.against : search.against
  const scorerId = search.draft ? previous?.scorerId : search.measure
  const source = useEvalRun(id ?? '')
  const comparison = useCompareEvalRuns(
    against && id && against !== id ? [against, id] : [],
    { persist: true },
  )
  const scorers = useScoreConfigs()
  const tenant = useOrganizationId()
  const failed =
    search.draft && draft.isError
      ? draft
      : source.isError
        ? source
        : scorers.isError
          ? scorers
          : !search.draft && against && comparison.isError
            ? comparison
            : undefined
  if (
    failed ||
    (search.draft && draft.data && !previous) ||
    (source.data && source.data.status !== 'completed')
  ) {
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 px-6 text-center text-sm text-brand-main-100">
        <p role="alert">
          {failed?.error?.message ??
            'This draft needs a completed original run.'}
        </p>
        {failed && (
          <Button
            variant="outline"
            size="sm"
            onClick={() => void failed.refetch()}
          >
            Try again
          </Button>
        )}
        <Link className={inline} to="/evaluations/runs">
          Back to runs
        </Link>
      </div>
    )
  }
  if (
    !source.data ||
    !scorers.data ||
    (against && against !== id && comparison.isPending) ||
    (search.draft && !draft.data)
  )
    return <SkelRows label="Loading original answers" count={6} bare />
  return (
    <Bench
      key={JSON.stringify([tenant, id, against, scorerId, search.draft])}
      source={source.data}
      run={draft.data}
      report={comparison.data}
      scorerId={scorerId}
      scorers={scorers.data.filter(automatic)}
    />
  )
}

function explanation(
  page: PlaygroundPage | undefined,
  subset: Selection,
  run: EvalRun | undefined,
  dirty: boolean,
  focus?: string,
) {
  if (dirty)
    return 'The results below use your last run. Run again to test the edits.'
  if (run?.status === 'failed')
    return (
      run.failureReason || 'The run failed. Open the run to inspect errors.'
    )
  if (run?.status === 'cancelled')
    return 'Run stopped. Completed answers stay available.'
  if (!run)
    return 'These are the original answers. Running the draft uses the selected model and scorers.'
  const m =
    page?.metrics.find((v) => v.kind === 'score' && v.scorerId === focus) ??
    page?.metrics.find((v) => v.kind === 'score')
  const errors = page?.failed ?? run.failedItems
  if (errors)
    return `${countLabel(errors, 'row')} failed. Open this run to inspect errors or retry failed rows.`
  const lead =
    m?.original !== undefined && m.draft !== undefined
      ? `${m.name} improved on ${m.better} of ${countLabel(m.count, 'row')} and fell on ${m.worse}. `
      : ''
  if (subset === 'worse')
    return (
      lead +
      'These rows were chosen because the original score fell. Check the full dataset before deciding.'
    )
  if (subset === 'random')
    return lead + 'This is a random sample. Run all rows for a full comparison.'
  return (
    lead +
    (run.status === 'completed'
      ? 'The full set of captured examples has been run.'
      : 'Responses appear here as they finish.')
  )
}

function Bench({
  source,
  run,
  report,
  scorerId,
  scorers,
}: {
  source: EvalRun
  run?: EvalRun
  report?: Report
  scorerId?: string
  scorers: ScoreConfig[]
}) {
  const { can } = usePermissions()
  const canCreate = can('resource:create')
  const client = useQueryClient()
  const navigate = useNavigate()
  const org = useOrganizationId()
  const start = useCreateEvalRun()
  const cancel = useCancelEvalRun()
  const retry = useRetryEvalRun()
  const previous = previousSelection(run)
  const focus = primaryMeasure(report?.scorerResults ?? [], scorerId)
  const against = report?.evalRuns[0]?.id ?? previous?.against
  const measurement = focus?.scorerId || scorerId
  const [key] = useState(() => [
    'playground-editor',
    org,
    source.id,
    against,
    measurement,
    run?.id,
  ])
  const [initial] = useState(() => initialDraft(run ?? source))
  const [draft, setDraft] = useState(
    () => client.getQueryData<Draft>(key) ?? initial,
  )
  const [subset, setSubset] = useState<Selection>(
    () =>
      previous?.subset ??
      (report?.comparisonId && focus?.worse ? 'worse' : 'all'),
  )
  const [seed, setSeed] = useState(() => previous?.seed || newId())
  const [offset, setOffset] = useState(0)
  const [pane, setPane] = useState<'draft' | 'answers'>(
    run ? 'answers' : 'draft',
  )
  const active = run?.status === 'pending' || run?.status === 'running'
  const busy = active || start.isPending || retry.isPending || cancel.isPending
  const dirty = !!changes(initial, draft)
  const original = sourceName(source)
  const selection: PlaygroundSelection = {
    runId: source.id,
    comparisonId: report?.comparisonId || undefined,
    scorerId: measurement,
    subset,
    seed: subset === 'random' ? seed : undefined,
  }
  const showing =
    run &&
    previous?.subset === subset &&
    (subset !== 'random' || seed === previous?.seed)
      ? run
      : undefined
  const query = usePlaygroundPage(
    {
      draftRunId: showing?.id,
      selection: showing ? undefined : selection,
      limit,
      offset,
    },
    showing?.status,
  )
  const page = query.data
  const size =
    page?.total ??
    (subset === 'all'
      ? source.totalItems
      : subset === 'random'
        ? Math.min(source.totalItems, 20)
        : (focus?.worse ?? 0))
  const problem =
    draftProblem(draft) ??
    (draft.scorers.some((id) => !scorers.some((s) => s.id === id))
      ? 'Remove unavailable scorers before starting.'
      : undefined)
  const resumable =
    showing &&
    !dirty &&
    can('resource:edit') &&
    (showing.status === 'cancelled' || showing.status === 'failed')
      ? showing
      : undefined
  const full =
    !!showing && showing.status === 'completed' && subset !== 'all' && !dirty
  const done =
    (page?.completed ?? showing?.completedItems ?? 0) +
    (page?.failed ?? showing?.failedItems ?? 0)
  const onChange = (value: Draft) => {
    setDraft(value)
    client.setQueryData(key, value)
  }
  const select = (next: Selection) => {
    if (busy) return
    if (next === 'random' && subset === 'random') setSeed(newId())
    setSubset(next)
    setOffset(0)
  }
  async function launch(next: Selection) {
    if (!canCreate || problem || busy) return
    try {
      const result = await start.mutateAsync({
        playground: {
          ...selection,
          subset: next,
          seed: next === 'random' ? seed : undefined,
        },
        datasetId: source.datasetId,
        datasetVersionId: source.datasetVersionId,
        evalTargetType: 'model',
        evalTargetId: draft.model,
        evalConfig: payload(draft),
        scorerConfigIds: draft.scorers,
        name: `${source.name.slice(0, 100)} · Draft`,
      })
      const id = result.evalRun?.id
      if (!id) throw new Error('The server did not return a draft run.')
      void navigate({ to: '/evaluations/playground', search: { draft: id } })
    } catch (e) {
      toast.error(e instanceof Error ? e.message : 'Could not start the run.')
    }
  }
  const stage = (live: boolean) => {
    const task = newId()
    const staged = experiment(source, draft)
    if (live)
      staged.scorerConfigIds = staged.scorerConfigIds.filter((id) =>
        scorers.some((s) => s.id === id && trafficScorer(s)),
      )
    client.setQueryData(['eval-draft', getActiveOrgId(), task], staged)
    if (live)
      void navigate({
        to: '/evaluations/online-evals',
        search: { new: true, task, from: source.evaluationId || undefined },
      })
    else void navigate({ to: '/evaluations/new', search: { task } })
  }
  const controls = (
    <div className="mt-auto flex shrink-0 flex-wrap items-center gap-3 border-t border-[var(--es-edge)] px-4 py-3">
      <p
        className={cn(
          muted,
          'min-w-[min(15rem,100%)] flex-1',
          problem && 'text-danger',
        )}
        role={problem ? 'alert' : undefined}
      >
        {problem ??
          explanation(page, subset, showing, dirty && !!showing, measurement)}
      </p>
      {!active && (canCreate || resumable) && (
        <div className="flex flex-wrap items-center gap-1">
          {canCreate && full && (
            <button
              type="button"
              className={QUIET_BUTTON}
              disabled={busy || !!problem || !page}
              onClick={() => void launch(subset)}
            >
              <RotateCcw />
              Rerun {size}
            </button>
          )}
          {resumable ? (
            <Button
              size="sm"
              className="h-8 px-3 text-[13px]"
              disabled={busy}
              onClick={() =>
                retry.mutate(
                  { id: resumable.id, retryAll: false },
                  { onError: (e) => toast.error(e.message) },
                )
              }
            >
              <Play className="size-3.5" />
              {retry.isPending
                ? 'Starting…'
                : resumable.status === 'cancelled'
                  ? 'Resume run'
                  : resumable.failedItems
                    ? 'Retry failed rows'
                    : 'Retry run'}
            </Button>
          ) : (
            <Button
              size="sm"
              className="h-8 px-3 text-[13px]"
              disabled={busy || !!problem || !size || !page}
              onClick={() => void launch(full ? 'all' : subset)}
            >
              <Play className="size-3.5" />
              {start.isPending
                ? 'Starting…'
                : full
                  ? `Run all ${source.totalItems}`
                  : `Run ${countLabel(size, 'row')}`}
            </Button>
          )}
        </div>
      )}
    </div>
  )
  const back = against ? (
    <Link
      className={QUIET_BUTTON}
      to="/evaluations/runs/compare"
      search={{ runs: `${against},${source.id}`, measure: measurement }}
    >
      <ArrowLeft />
      Compare
    </Link>
  ) : (
    <Link
      className={QUIET_BUTTON}
      to="/evaluations/runs/$runId"
      params={{ runId: source.id }}
    >
      <ArrowLeft />
      {runName(source)}
    </Link>
  )
  return (
    <div
      className="@container flex h-full min-w-0 flex-col text-[13px] text-brand-main-100"
      {...replayMask}
    >
      <PageToolbar>
        <div
          className="-ml-2 flex min-w-0 flex-1 items-center gap-1.5"
          {...replayMask}
        >
          {back}
          <h1 className="truncate border-l border-[var(--es-edge-strong)] pl-3 font-medium text-brand-main-50">
            {source.name}
          </h1>
          {run && (
            <Link
              className={cn(inline, 'shrink-0')}
              to="/evaluations/runs/$runId"
              params={{ runId: run.id }}
            >
              View run
            </Link>
          )}
          <span className={cn(muted, 'hidden truncate xl:inline')}>
            {dirty
              ? 'Edits kept in this tab'
              : run
                ? 'Draft saved with this run'
                : 'Edit a draft'}
          </span>
        </div>
        <div className="ml-auto hidden items-center gap-1 lg:flex">
          <SaveDraftPrompt source={source} draft={draft} onChange={onChange} />
          {canCreate && (
            <>
              <button
                className={QUIET_BUTTON}
                type="button"
                onClick={() => stage(true)}
              >
                <Zap />
                Watch live
              </button>
              <Button
                size="sm"
                className="h-7 px-2.5 text-xs"
                variant="outline"
                disabled={!!problem}
                onClick={() => stage(false)}
              >
                Save as eval
              </Button>
            </>
          )}
        </div>
      </PageToolbar>
      <div
        className={cn(
          line,
          'flex shrink-0 flex-wrap items-center gap-1 px-3 py-1 lg:hidden',
        )}
      >
        <SaveDraftPrompt source={source} draft={draft} onChange={onChange} />
        {canCreate && (
          <>
            <button
              className={QUIET_BUTTON}
              type="button"
              onClick={() => stage(true)}
            >
              <Zap />
              Watch live
            </button>
            <button
              type="button"
              className={QUIET_BUTTON}
              disabled={!!problem}
              onClick={() => stage(false)}
            >
              Save as eval
            </button>
          </>
        )}
      </div>
      <div
        className={cn(
          line,
          'flex shrink-0 items-center gap-2 px-3 py-1 @[825px]:hidden',
        )}
      >
        <PageViews<'draft' | 'answers'>
          label="Playground view"
          value={pane}
          onChange={setPane}
          tabs={[
            { key: 'draft', label: 'Draft' },
            { key: 'answers', label: 'Answers', count: showing ? done : size },
          ]}
        />
        {active && pane === 'draft' && (
          <button
            className={cn(inline, 'ml-auto')}
            type="button"
            onClick={() => setPane('answers')}
          >
            View progress
          </button>
        )}
      </div>
      <div className="grid min-h-0 flex-1 grid-cols-1 grid-rows-1 overflow-hidden @[825px]:grid-cols-[minmax(22rem,39%)_minmax(0,1fr)] @[825px]:grid-rows-1 @[825px]:divide-x @[825px]:divide-[var(--es-edge)] @[825px]:overflow-hidden">
        <div
          className={cn(
            'min-h-0 min-w-0 flex-col @[825px]:flex',
            pane === 'draft' ? 'flex' : 'hidden',
          )}
        >
          <Editor
            source={source}
            draft={draft}
            onChange={onChange}
            scorers={scorers}
            subset={subset}
            select={select}
            worse={
              previous?.subset === 'worse'
                ? (run?.totalItems ?? 0)
                : (focus?.worse ?? 0)
            }
            active={busy}
          />
          <div className="mt-auto shrink-0 @[825px]:hidden">{controls}</div>
        </div>
        <div
          className={cn(
            '@container min-h-0 min-w-0 flex-col @[825px]:flex',
            pane === 'answers' ? 'flex' : 'hidden',
          )}
        >
          <div
            className={cn(
              line,
              'flex min-h-10 shrink-0 flex-wrap items-center gap-x-2 gap-y-1 px-4 py-1.5',
            )}
          >
            <h2 className="max-w-full truncate font-medium text-brand-main-50">
              {showing ? 'Draft against ' + original : 'Original answers'}
            </h2>
            <span className={muted}>
              {subset === 'worse'
                ? `on ${countLabel(size, 'row')} that got worse`
                : subset === 'random'
                  ? `on ${size} random rows`
                  : `on all ${countLabel(size, 'row')}`}
            </span>
            {showing && (
              <div className="ml-auto flex items-center gap-2">
                <span className={cn(muted, 'tabular-nums')} aria-live="polite">
                  {done} of {size}
                </span>
                {active && (
                  <progress
                    aria-label="Draft progress"
                    className="h-1.5 w-16 appearance-none overflow-hidden rounded-sm bg-[var(--es-press)] [&::-moz-progress-bar]:bg-brand-main-200 [&::-webkit-progress-bar]:bg-[var(--es-press)] [&::-webkit-progress-value]:bg-brand-main-200"
                    max={Math.max(1, size)}
                    value={done}
                  />
                )}
                {active && can('resource:edit') && (
                  <button
                    type="button"
                    disabled={cancel.isPending}
                    className={QUIET_BUTTON}
                    onClick={() =>
                      cancel.mutate(showing.id, {
                        onError: (e) => toast.error(e.message),
                      })
                    }
                  >
                    <Square />
                    Stop
                  </button>
                )}
                {!active && showing.status === 'completed' && (
                  <Link
                    className={inline}
                    to="/evaluations/runs/compare"
                    search={{
                      runs: `${source.id},${showing.id}`,
                      measure: measurement,
                    }}
                  >
                    Compare
                  </Link>
                )}
              </div>
            )}
          </div>
          {query.isError ? (
            <div className="space-y-3 px-4 py-6" role="alert">
              <p>{query.error.message}</p>
              <button
                type="button"
                className={inline}
                onClick={() => void query.refetch()}
              >
                Reload rows
              </button>
            </div>
          ) : page ? (
            <>
              <BenchScores page={page} focus={measurement} />
              <Answers
                page={page}
                draft={showing}
                source={source}
                offset={offset}
                setOffset={setOffset}
                limit={limit}
              />
            </>
          ) : (
            <SkelRows count={4} label="Loading draft examples" bare />
          )}
          {controls}
        </div>
      </div>
    </div>
  )
}
