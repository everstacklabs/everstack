import { optionalFlag } from '@/components/evaluations/route-values'
import { createFileRoute, Link, useNavigate } from '@tanstack/react-router'
import { useState } from 'react'
import { z } from 'zod'
import { ui } from '@everstack/ui'
import { Button, toast } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import { RelativeTime } from '@everstack/admin-core'
import { cn } from '@everstack/utils/functions/cn'
import {
  Clock3,
  Copy,
  Flag,
  Radio,
  GitCompare,
  Pencil,
  Play,
  Terminal,
  Trash2,
} from 'lucide-react'
import { usePermissions } from '@/hooks/auth'
import { FeatureGatedError } from '@/components/ee/feature-gated-error'
import { FeatureKey } from '@/config/features'
import {
  useDataset,
  useDatasetVersions,
} from '@/hooks/evaluations/use-datasets'
import {
  useEvaluation,
  useEvaluationHistory,
  useSamplingEvalRules,
  useSaveEvaluation,
  useDeleteEvaluation,
  useLaunchEvaluation,
  useSetBaseline,
} from '@/hooks/evaluations/use-evals'
import { useScoreConfigs } from '@/hooks/evaluations/use-score-configs'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import {
  DetailHeading,
  OverflowMenu,
  PrimaryAction,
  QUIET_BUTTON,
  QuietIconButton,
} from '@/components/layout/shell/toolbar-controls'
import {
  OutcomeLabel,
  EvaluationsGate,
} from '@/components/evaluations/overview-controls'
import {
  countLabel,
  evaluationOutcome,
  runOutcome,
  runSummary,
  scheduleText,
  scoreText,
  targetName,
  triggerText,
} from '@/components/evaluations/outcomes'
import { savedDraft } from '@/components/evaluations/definition'
import { CreateEvalRunPage } from '@/components/evaluations/create-eval-run-page'
import type { Evaluation, EvalRun } from '@/server/evals'
import { PlanLimitNotice } from '@/components/billing/plan-limit-notice'
import { isPlanLimitError } from '@/lib/plan-limit-error'

const {
  AlertDialog,
  AlertDialogContent,
  AlertDialogTitle,
  AlertDialogDescription,
  AlertDialogCancel,
  AlertDialogAction,
  AlertDialogFooter,
} = ui

export const Route = createFileRoute('/evaluations/$evaluationId')({
  validateSearch: z.object({ edit: optionalFlag }),
  component: () => (
    <EvaluationsGate>
      <DefinitionPage />
    </EvaluationsGate>
  ),
})

function DefinitionPage() {
  const { evaluationId } = Route.useParams()
  const { edit } = Route.useSearch()
  const query = useEvaluation(evaluationId)
  if (!query.data)
    return (
      <>
        <PageToolbar>
          <DetailHeading
            backTo="/evaluations"
            backLabel="Evals"
            title="Evaluation"
          />
        </PageToolbar>
        {query.isPending ? (
          <SkelRows label="Loading evaluation" count={6} />
        ) : (
          <FeatureGatedError
            featureKey={FeatureKey.EVALUATIONS}
            featureName="Evaluations"
            error={query.error}
            onRetry={query.refetch}
          />
        )}
      </>
    )
  if (edit) return <CreateEvalRunPage evaluation={query.data} />
  return <EvaluationPage key={evaluationId} e={query.data} />
}

const link =
  'font-medium text-brand-main-100 underline decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50'
const header = 'text-[13px] font-medium text-brand-main-50'
const muted = 'text-xs leading-5 text-brand-main-300'
const line =
  'flex min-h-11 min-w-0 items-center gap-3 border-b border-[var(--es-edge)] px-4 py-2'
const failure = (err: unknown) =>
  toast.error(err instanceof Error ? err.message : 'Request failed. Try again.')

function EvaluationPage({ e }: { e: Evaluation }) {
  const { can } = usePermissions()
  const navigate = useNavigate()
  const [confirm, setConfirm] = useState(false)
  const launch = useLaunchEvaluation()
  const save = useSaveEvaluation()
  const remove = useDeleteEvaluation()
  const { data: dataset } = useDataset(e.datasetId)
  const { data: versions } = useDatasetVersions(
    e.datasetVersionId ? e.datasetId : '',
  )
  const { data: configs } = useScoreConfigs()
  const live = useSamplingEvalRules(false, e.id)
  const version = versions?.find((v) => v.id === e.datasetVersionId)
  const run = e.latestRun
  const baseline = run?.baselineRunId || e.baselineRunId
  const running = run?.status === 'running' || run?.status === 'pending'
  const outcome = evaluationOutcome(e)
  const edit = () =>
    void navigate({
      to: '/evaluations/$evaluationId',
      params: { evaluationId: e.id },
      search: { edit: true },
    })
  const ci = `everstack-eval run --evaluation ${e.id}`
  const schedule = e.cronExpression !== ''
  const promptId = e.evalConfig?.prompt_id
  const canEdit = can('resource:edit')
  const launchNow = async () => {
    try {
      const next = await launch.mutateAsync(e)
      void navigate({
        to: '/evaluations/runs/$runId',
        params: { runId: next.id },
      })
    } catch (err) {
      if (!isPlanLimitError(err)) failure(err)
    }
  }
  return (
    <div className="@container flex h-full min-w-0 flex-col text-[13px] text-brand-main-100">
      <PageToolbar>
        <div className="min-w-0 flex-1">
          <DetailHeading
            backTo="/evaluations"
            backLabel="Evals"
            title={e.name}
            meta={
              <span className="hidden md:inline-flex">
                <OutcomeLabel result={outcome} />
              </span>
            }
          />
        </div>
        {canEdit && (
          <button type="button" className={QUIET_BUTTON} onClick={edit}>
            <Pencil />
            Edit
          </button>
        )}
        {can('resource:create') && (
          <PrimaryAction
            label="Run now"
            icon={<Play />}
            disabled={launch.isPending || running}
            onClick={() => void launchNow()}
            className="h-7"
          >
            <Play className="size-3.5" />
            {launch.isPending ? 'Starting…' : 'Run now'}
          </PrimaryAction>
        )}
        {can('resource:delete') && (
          <OverflowMenu
            actions={[
              {
                key: 'delete',
                label: 'Delete eval',
                icon: <Trash2 />,
                onSelect: () => setConfirm(true),
              },
            ]}
          />
        )}
      </PageToolbar>
      <div className="min-h-0 flex-1 overflow-y-auto scrollbar-macos">
        {isPlanLimitError(launch.error) && (
          <PlanLimitNotice error={launch.error} />
        )}
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-[var(--es-edge)] px-4 py-5">
          <div className="min-w-0 flex-1 basis-80 space-y-1">
            <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm">
              <OutcomeLabel result={outcome} />
              <span className="break-words text-brand-main-100">
                {e.scheduleError ||
                  (run
                    ? runSummary(run)
                    : 'Start a run to see how this evaluation performs.')}
              </span>
            </div>
            {run && (
              <p className={muted}>
                {triggerText(run)} · <RelativeTime value={run.createdAt} /> ·{' '}
                {countLabel(run.totalItems, 'example')}
                {run.evaluationRevision !== e.revision && (
                  <> · Settings changed since this run</>
                )}
              </p>
            )}
            {run && typeof run.regressionResult?.rationale === 'string' && (
              <p className={muted}>{run.regressionResult.rationale}</p>
            )}
          </div>
          {run && (
            <div className="flex flex-wrap items-center gap-1.5">
              {run.status === 'completed' &&
                baseline &&
                run.id !== baseline && (
                  <Button size="sm" variant="outline" asChild>
                    <Link
                      to="/evaluations/runs/compare"
                      search={{ runs: `${baseline},${run.id}` }}
                    >
                      <GitCompare className="size-3.5" />
                      Compare to baseline
                    </Link>
                  </Button>
                )}
              <Button size="sm" variant="outline" asChild>
                <Link to="/evaluations/runs/$runId" params={{ runId: run.id }}>
                  View latest run
                </Link>
              </Button>
            </div>
          )}
        </div>
        <div className="space-y-1.5 border-b border-[var(--es-edge)] px-4 py-4 text-brand-main-200">
          {e.description && (
            <p className="whitespace-pre-wrap break-words">{e.description}</p>
          )}
          <p className="break-words leading-6">
            Test{' '}
            {typeof promptId === 'string' && promptId ? (
              <Link
                to="/evaluations/prompts-library/$promptId"
                params={{ promptId }}
                search={{
                  v:
                    typeof e.evalConfig?.prompt_version === 'number'
                      ? e.evalConfig.prompt_version
                      : undefined,
                }}
                className={link}
              >
                {targetName(e)}
              </Link>
            ) : (
              <strong className={header}>{targetName(e)}</strong>
            )}{' '}
            against{' '}
            {dataset ? (
              <Link
                to="/evaluations/datasets/$datasetId"
                params={{ datasetId: e.datasetId }}
                className={link}
              >
                {dataset.name}
              </Link>
            ) : (
              'an unavailable dataset'
            )}
            {e.datasetVersionId
              ? version
                ? ` v${version.versionNumber} (${countLabel(version.itemCount, 'example')})`
                : ' (pinned version)'
              : dataset
                ? ` (${countLabel(dataset.itemCount, 'active example')})`
                : ''}
            .
          </p>
        </div>
        <div className="grid border-b border-[var(--es-edge)] @[800px]:grid-cols-2 @[800px]:divide-x @[800px]:divide-[var(--es-edge)]">
          <section className="min-w-0">
            <h2 className={cn(line, header)}>
              Pass criteria{' '}
              <span className={muted}>
                {e.gates.length ? 'Every minimum must hold' : 'Report only'}
              </span>
            </h2>
            {e.scorerConfigIds.map((id) => {
              const config = configs?.find((c) => c.id === id)
              const gate = e.gates.find((g) => g.scorerConfigId === id)
              const result = run?.gateResults.find(
                (g) => g.gate?.scorerConfigId === id,
              )
              const current =
                run?.evaluationRevision === e.revision &&
                run.status === 'completed'
              return (
                <div
                  key={id}
                  className={cn(
                    line,
                    'flex-wrap gap-y-1 last:border-b-0',
                    current && result && !result.passed && 'bg-danger-surface',
                  )}
                >
                  {config ? (
                    <Link
                      className={cn(link, 'min-w-0 truncate')}
                      to="/evaluations/score-configs/$configId"
                      params={{ configId: id }}
                    >
                      {config.name}
                    </Link>
                  ) : (
                    <span>
                      {configs ? 'Unavailable scorer' : 'Loading scorer…'}
                    </span>
                  )}
                  <span className={muted}>
                    {gate
                      ? `${config?.outputType === 'boolean' ? 'Share true' : 'Mean'} ≥ ${scoreText(gate.minimum)}`
                      : 'Report only'}
                  </span>
                  {current && result && (
                    <span
                      className={cn(
                        'ml-auto tabular-nums',
                        !result.passed && 'text-danger',
                      )}
                    >
                      {scoreText(result.actual)} ·{' '}
                      {result.passed ? 'Passed' : 'Failed'}
                    </span>
                  )}
                </div>
              )
            })}
          </section>
          <section className="min-w-0">
            <h2 className={cn(line, header)}>When it runs</h2>
            <div className={line}>
              <Clock3 className="size-4 shrink-0 text-brand-main-400" />
              <div className="min-w-0 flex-1">
                <p className="truncate">
                  {schedule
                    ? scheduleText({ ...e, enabled: true })
                    : 'On demand'}
                </p>
                <p className={muted}>
                  {schedule && e.enabled && e.nextRunAt ? (
                    <>
                      Next run <RelativeTime value={e.nextRunAt} />
                    </>
                  ) : schedule ? (
                    'Schedule paused'
                  ) : (
                    'No schedule'
                  )}
                </p>
              </div>
              {canEdit &&
                (schedule ? (
                  <button
                    className={QUIET_BUTTON}
                    disabled={save.isPending}
                    onClick={() =>
                      save.mutate(
                        { ...savedDraft(e), enabled: !e.enabled },
                        { onError: failure },
                      )
                    }
                  >
                    {e.enabled ? 'Pause' : 'Resume'}
                  </button>
                ) : (
                  <button className={QUIET_BUTTON} onClick={edit}>
                    Set schedule
                  </button>
                ))}
            </div>
            <div className={line}>
              <Radio className="size-4 shrink-0 text-brand-main-400" />
              <div className="min-w-0 flex-1">
                <p>Live traffic</p>
                {live.isError ? (
                  <button className={muted} onClick={() => void live.refetch()}>
                    Retry loading rules
                  </button>
                ) : live.data?.length ? (
                  live.data.map((rule) => (
                    <div
                      key={rule.id}
                      className={cn(muted, 'flex items-center gap-2')}
                    >
                      <Link
                        className={cn(link, 'truncate')}
                        to="/evaluations/online-evals"
                        search={{ rule: rule.id }}
                      >
                        {rule.name}
                      </Link>
                      <span className="shrink-0">
                        {!rule.enabled
                          ? 'Paused'
                          : rule.lastRunError
                            ? 'Failed'
                            : rule.intervalSeconds
                              ? 'Active'
                              : 'On demand'}
                      </span>
                    </div>
                  ))
                ) : (
                  <p className={muted}>
                    {live.isPending
                      ? 'Loading rules…'
                      : 'Score incoming responses with this model.'}
                  </p>
                )}
              </div>
              {can('resource:create') && (
                <Link
                  className={QUIET_BUTTON}
                  to="/evaluations/online-evals"
                  search={{ new: true, from: e.id }}
                >
                  Add rule
                </Link>
              )}
            </div>
            <div className={cn(line, 'border-b-0')}>
              <Terminal className="size-4 shrink-0 text-brand-main-400" />
              <div className="min-w-0 flex-1">
                <p>Run in CI</p>
                <code className="block break-all text-xs text-brand-main-200">
                  {ci}
                </code>
                <p className={muted}>
                  Use a restricted API key with Evaluation checks enabled. Set
                  EVERSTACK_API_KEY and EVERSTACK_BASE_URL in CI. Each run
                  checks the saved minimums and pinned baseline.
                </p>
              </div>
              <QuietIconButton
                label="Copy CI command"
                icon={<Copy />}
                onClick={() =>
                  void navigator.clipboard.writeText(ci).then(
                    () => toast.success('Command copied'),
                    () => toast.error('Could not copy command.'),
                  )
                }
              />
            </div>
          </section>
        </div>
        <History e={e} />
      </div>
      <AlertDialog open={confirm} onOpenChange={setConfirm}>
        <AlertDialogContent>
          <AlertDialogTitle>Delete this evaluation?</AlertDialogTitle>
          <AlertDialogDescription>
            This removes {e.name} and stops its schedule. Previous results
            remain in All runs.
          </AlertDialogDescription>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction
              onClick={() =>
                remove.mutate(e.id, {
                  onSuccess: () =>
                    void navigate({ to: '/evaluations', replace: true }),
                  onError: failure,
                })
              }
            >
              Delete eval
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}

const historyGrid =
  'grid grid-cols-[minmax(0,1fr)_auto] gap-x-3 gap-y-1 px-4 py-2 items-center @[760px]:grid-cols-[minmax(6rem,1fr)_minmax(0,1.3fr)_minmax(0,1.8fr)_8rem_4.5rem]'

function History({ e }: { e: Evaluation }) {
  const [offset, setOffset] = useState(0)
  const history = useEvaluationHistory(e.id, offset)
  const baseline = useSetBaseline()
  const { can } = usePermissions()
  const rows = history.data?.evalRuns ?? []
  const total = history.data?.total ?? e.runCount
  return (
    <section>
      <header className="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-4">
        <h2 className={header}>
          Run history <span className={muted}> · {total}</span>
        </h2>
        {e.baselineRunId ? (
          <Link
            className={cn(link, 'ml-auto text-xs')}
            to="/evaluations/runs/$runId"
            params={{ runId: e.baselineRunId }}
          >
            View baseline
          </Link>
        ) : (
          <span className={muted}>
            Pin a completed run to compare future results against it.
          </span>
        )}
      </header>
      {history.isPending ? (
        <SkelRows bare label="Loading run history" count={3} />
      ) : history.isError ? (
        <FeatureGatedError
          featureKey={FeatureKey.EVALUATIONS}
          featureName="Run history"
          error={history.error}
          onRetry={history.refetch}
        />
      ) : (
        rows.length > 0 && (
          <>
            <div
              className={cn(
                historyGrid,
                muted,
                'hidden border-b border-[var(--es-edge)] @[760px]:grid',
              )}
            >
              <span>Started</span>
              <span>Target</span>
              <span>Scores</span>
              <span>Result</span>
            </div>
            <ul className="divide-y divide-[var(--es-edge)]">
              {rows.map((run: EvalRun) => (
                <li
                  key={run.id}
                  className={cn(
                    historyGrid,
                    'relative hover:bg-[var(--es-hover)] focus-within:bg-[var(--es-hover)]',
                  )}
                >
                  <div className="min-w-0">
                    <Link
                      className="block truncate font-medium text-brand-main-50 after:absolute after:inset-0"
                      to="/evaluations/runs/$runId"
                      params={{ runId: run.id }}
                    >
                      {run.runNumber > 0 && `Run ${run.runNumber} · `}
                      {triggerText(run)}
                      {run.name !== e.name ? ` · ${run.name}` : ''}
                    </Link>
                    <span className={muted}>
                      <RelativeTime value={run.createdAt} />
                    </span>
                  </div>
                  <span className="hidden truncate @[760px]:block">
                    {targetName(run)}
                  </span>
                  <span className="truncate tabular-nums @max-[760px]:col-span-2 @max-[760px]:row-start-2">
                    {runSummary(run)}
                  </span>
                  <OutcomeLabel result={runOutcome(run)} />
                  <div className="relative z-[1] flex w-fit items-center gap-1">
                    {run.isBaseline ? (
                      <span className="inline-flex items-center gap-1 text-xs">
                        <Flag className="size-3" />
                        Pinned
                      </span>
                    ) : (
                      run.status === 'completed' && (
                        <>
                          {e.baselineRunId && (
                            <Link
                              className={QUIET_BUTTON}
                              to="/evaluations/runs/compare"
                              search={{ runs: `${e.baselineRunId},${run.id}` }}
                            >
                              <GitCompare />
                              <span className="sr-only">
                                Compare with pinned run
                              </span>
                            </Link>
                          )}
                          {can('resource:edit') && (
                            <QuietIconButton
                              label="Set as baseline"
                              icon={<Flag />}
                              disabled={baseline.isPending}
                              onClick={() =>
                                baseline.mutate(run.id, { onError: failure })
                              }
                            />
                          )}
                        </>
                      )
                    )}
                  </div>
                </li>
              ))}
            </ul>
          </>
        )
      )}
      {(offset > 0 || offset + rows.length < total) && (
        <div className={line}>
          <button
            className={QUIET_BUTTON}
            disabled={!offset}
            onClick={() => setOffset(offset - 25)}
          >
            Newer
          </button>
          <span className={muted}>
            {offset + 1} to {offset + rows.length} of {total}
          </span>
          <button
            className={QUIET_BUTTON}
            disabled={offset + rows.length >= total}
            onClick={() => setOffset(offset + 25)}
          >
            Older
          </button>
        </div>
      )}
    </section>
  )
}
