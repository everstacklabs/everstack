import { useMemo } from 'react'
import { createFileRoute, Link, useNavigate } from '@tanstack/react-router'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import { useEvalRuns } from '@/hooks/evaluations/use-evals'
import { useDatasets } from '@/hooks/evaluations/use-datasets'
import { useScoreConfigs } from '@/hooks/evaluations/use-score-configs'
import { Button } from '@everstack/ui/components'
import { RuleIcon, SkelLine, SkelRows } from '@everstack/ui/rows'
import { formatTimestamp } from '@everstack/utils/functions/index'
import {
  Activity,
  ArrowRight,
  Blocks,
  Check,
  Clock,
  Database,
  Flag,
  Hash,
  ListTodo,
  Play,
  X,
} from 'lucide-react'
import { usePermissions } from '@/hooks/auth'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PrimaryAction } from '@/components/layout/shell/toolbar-controls'

export const Route = createFileRoute('/evaluations/')({
  component: EvaluationsHomePage,
})

/**
 * First-paint entrance per the evaluations motion standard (design doc §6.1):
 * fade always; the small translate rides behind `motion-safe:` so reduced
 * motion keeps the opacity change and drops the transform. Decorative only:
 * it never blocks interaction. Delays stagger 40ms per section, capped.
 */
const enterClass =
  'animate-in fade-in-0 motion-safe:slide-in-from-bottom-2 fill-mode-both duration-300 ease-out-strong'

function enterDelay(index: number) {
  return { animationDelay: `${Math.min(index, 8) * 40}ms` }
}

/** The raised card the console's overview pages use. */
const cardClass = 'es-raised rounded-[10px]'

/** A card that is a link: the whole card lifts on hover. */
const linkCardClass = `group ${cardClass} p-4 transition-colors hover:bg-[var(--es-hover)]`

function EvaluationsHomePage() {
  const gate = useFeatureGate(FeatureKey.EVALUATIONS)

  if (gate.isBlocked) {
    return (
      <FeatureGateBanner
        featureName="Evaluations"
        description="Grade model and agent behavior with datasets, scorers, and repeatable eval runs."
        requiredTier="Pro"
        upgradeUrl={gate.upgradeUrl}
        isCE={gate.isCE}
      />
    )
  }

  return <EvaluationsHomeContent />
}

function RunStatusIcon({ status }: { status?: string }) {
  const s = status?.toLowerCase()
  if (s === 'completed')
    return (
      <Check className="h-3.5 w-3.5 text-success" />
    )
  if (s === 'running')
    return (
      <Activity className="h-3.5 w-3.5 text-info" />
    )
  if (s === 'failed')
    return <X className="h-3.5 w-3.5 text-danger" />
  if (s === 'cancelled')
    return <X className="h-3.5 w-3.5 text-brand-main-400" />
  return <Clock className="h-3.5 w-3.5 text-warning" />
}

function EvaluationsHomeContent() {
  const navigate = useNavigate()
  const { can } = usePermissions()
  const { data: runs, isLoading: runsLoading } = useEvalRuns()
  const { data: datasets, isLoading: datasetsLoading } = useDatasets()
  const { data: scoreConfigs, isLoading: scorersLoading } = useScoreConfigs()

  const allRuns = runs ?? []
  const allDatasets = datasets ?? []
  const allScorers = scoreConfigs ?? []

  // A dashboard has no list to search or narrow: its one action, starting a
  // run, sits at the end of the product tabs.
  const actions = can('resource:create') && (
    <PageTabsTrailing>
      <PrimaryAction label="New run" className="h-7" onClick={() => void navigate({ to: '/evaluations/runs/new' })} />
    </PageTabsTrailing>
  )

  if (runsLoading || datasetsLoading || scorersLoading) {
    return (
      <div className="h-full w-full overflow-y-auto scrollbar-macos">
        {actions}
        <OverviewSkeleton />
      </div>
    )
  }

  return (
    <div className="h-full w-full overflow-y-auto scrollbar-macos">
      {actions}
      {allRuns.length === 0 ? (
        <GuidedStart
          datasetCount={allDatasets.length}
          scorerCount={allScorers.length}
        />
      ) : (
        <Overview
          runs={allRuns}
          datasets={allDatasets}
          scorers={allScorers}
        />
      )}
    </div>
  )
}

/* ------------------------------------------------------------------------ */
/* First-run guided empty state: teach the dataset → scorer → run loop.     */
/* ------------------------------------------------------------------------ */

function GuidedStart({
  datasetCount,
  scorerCount,
}: {
  datasetCount: number
  scorerCount: number
}) {
  const navigate = useNavigate()

  const steps = [
    {
      key: 'dataset',
      title: 'Create a dataset',
      description:
        'Collect the inputs and expected outputs you want to grade against.',
      done: datasetCount > 0,
      doneNote: `${datasetCount} dataset${datasetCount === 1 ? '' : 's'} ready`,
      cta: 'Create dataset',
      onClick: () => void navigate({ to: '/evaluations/datasets' }),
    },
    {
      key: 'scorer',
      title: 'Add a scorer',
      description:
        'Define how outputs are graded: numeric, boolean, LLM judge, or code.',
      done: scorerCount > 0,
      doneNote: `${scorerCount} scorer${scorerCount === 1 ? '' : 's'} ready`,
      cta: 'Add scorer',
      onClick: () => void navigate({ to: '/evaluations/score-configs/new' }),
    },
    {
      key: 'run',
      title: 'Run your first eval',
      description:
        'Pick the dataset and scorers, choose a model or agent target, and start the run.',
      done: false,
      doneNote: '',
      cta: 'New eval run',
      onClick: () => void navigate({ to: '/evaluations/runs/new' }),
    },
  ]

  const currentIndex = steps.findIndex((step) => !step.done)

  return (
    <div className="flex flex-col gap-4 p-4 pb-10 md:p-6">
      <div className={`flex items-start gap-3 ${enterClass}`} style={enterDelay(0)}>
        <RuleIcon icon="lucide:flask-conical" className="size-9 shrink-0 rounded-lg" />
        <div className="min-w-0">
          <h2 className="text-[15px] font-medium text-brand-main-50">Run your first eval</h2>
          <p className="mt-0.5 max-w-2xl text-xs leading-relaxed text-brand-main-300">
            Evaluations grade your models and agents against a fixed dataset so you can see quality change over time.
            Three steps to your first result.
          </p>
        </div>
      </div>

      <div className={`${cardClass} ${enterClass}`} style={enterDelay(1)}>
        {steps.map((step, index) => {
          const isCurrent = index === currentIndex
          return (
            <div
              key={step.key}
              className={`flex items-start gap-4 p-4 ${index > 0 ? 'border-t border-[var(--es-edge)]' : ''}`}
            >
              <div
                className={`mt-0.5 flex h-6 w-6 shrink-0 items-center justify-center rounded-full border text-xs font-medium ${
                  step.done
                    ? 'border-success-border bg-success-surface-strong text-success'
                    : isCurrent
                      ? 'border-[var(--es-edge-strong)] bg-[var(--es-control-bg)] text-brand-main-50'
                      : 'border-[var(--es-edge)] text-brand-main-400'
                }`}
              >
                {step.done ? <Check className="h-3.5 w-3.5" /> : index + 1}
              </div>
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-2">
                  <h3 className="text-[13px] font-medium text-brand-main-50">{step.title}</h3>
                  {step.done && <span className="text-xs text-success">{step.doneNote}</span>}
                </div>
                <p className="mt-1 text-xs leading-relaxed text-brand-main-300">{step.description}</p>
              </div>
              <div className="shrink-0 pt-0.5">
                {step.done ? (
                  <Button variant="outline" size="sm" className="h-7" onClick={step.onClick}>
                    View
                  </Button>
                ) : (
                  <Button variant="outline" size="sm" className="h-7" onClick={step.onClick}>
                    {step.cta}
                  </Button>
                )}
              </div>
            </div>
          )
        })}
      </div>

      <Link
        to="/evaluations/playgrounds"
        className={`${linkCardClass} flex items-center gap-3 ${enterClass}`}
        style={enterDelay(2)}
      >
        <Blocks className="h-4 w-4 shrink-0 text-brand-main-300" />
        <div className="min-w-0 flex-1">
          <span className="text-[13px] font-medium text-brand-main-50">Prefer to explore first?</span>
          <p className="mt-0.5 text-xs leading-relaxed text-brand-main-300">
            Playgrounds let you iterate on prompts, models, and scorers side by side before formalizing an eval.
          </p>
        </div>
        <ArrowRight className="h-4 w-4 shrink-0 text-brand-main-400 transition-colors group-hover:text-brand-main-100" />
      </Link>
    </div>
  )
}

/** The overview's shape while runs, datasets and scorers load: real titles, placeholder figures. */
function OverviewSkeleton() {
  return (
    <div className="flex flex-col gap-4 p-4 pb-10 md:p-6">
      <div className="grid gap-4 sm:grid-cols-3">
        {['Eval runs', 'Datasets', 'Scorers'].map((label) => (
          <div key={label} className={`${cardClass} p-4`}>
            <span className="text-xs font-medium text-brand-main-200">{label}</span>
            <SkelLine className="mt-4 h-5 w-10" />
            <SkelLine className="mt-3 h-2 w-28 opacity-70" />
          </div>
        ))}
      </div>
      <section className={cardClass}>
        <div className="border-b border-[var(--es-edge)] px-4 py-3">
          <h2 className="text-[13px] font-medium text-brand-main-50">Recent runs</h2>
        </div>
        <SkelRows count={5} label="Loading evaluations" lead="dot" lines={1} meta trail="text" flush />
      </section>
    </div>
  )
}

/* ------------------------------------------------------------------------ */
/* Power-user overview: summaries, recent runs, and jump-off points.        */
/* ------------------------------------------------------------------------ */

const RECENT_RUN_LIMIT = 8

function Overview({
  runs,
  datasets,
  scorers,
}: {
  runs: any[]
  datasets: any[]
  scorers: any[]
}) {
  const runningCount = useMemo(
    () =>
      runs.filter((run: any) => run.status?.toLowerCase() === 'running').length,
    [runs],
  )
  const datasetItemTotal = useMemo(
    () =>
      datasets.reduce(
        (sum: number, dataset: any) => sum + Number(dataset.itemCount ?? 0),
        0,
      ),
    [datasets],
  )
  const scorerBreakdown = useMemo(() => {
    const judges = scorers.filter(
      (config: any) => config.dataType?.toLowerCase() === 'llm_judge',
    ).length
    const code = scorers.filter(
      (config: any) => config.dataType?.toLowerCase() === 'code_scorer',
    ).length
    const parts = [
      judges > 0 ? `${judges} LLM judge` : null,
      code > 0 ? `${code} code` : null,
    ].filter(Boolean)
    return parts.length > 0 ? parts.join(' · ') : 'Custom metrics library'
  }, [scorers])

  const recentRuns = useMemo(
    () => runs.slice(0, RECENT_RUN_LIMIT),
    [runs],
  )

  const summaries = [
    {
      key: 'runs',
      label: 'Eval runs',
      count: runs.length,
      sub:
        runningCount > 0
          ? `${runningCount} running now`
          : 'All runs settled',
      to: '/evaluations/runs' as const,
      icon: Play,
      live: runningCount > 0,
    },
    {
      key: 'datasets',
      label: 'Datasets',
      count: datasets.length,
      sub: `${datasetItemTotal} item${datasetItemTotal === 1 ? '' : 's'} total`,
      to: '/evaluations/datasets' as const,
      icon: Database,
      live: false,
    },
    {
      key: 'scorers',
      label: 'Scorers',
      count: scorers.length,
      sub: scorerBreakdown,
      to: '/evaluations/score-configs' as const,
      icon: Hash,
      live: false,
    },
  ]

  const exploreLinks = [
    {
      key: 'playgrounds',
      name: 'Playgrounds',
      description: 'Iterate on prompts, models, and scorers side by side.',
      to: '/evaluations/playgrounds' as const,
      icon: Blocks,
    },
    {
      key: 'online-evals',
      name: 'Online evals',
      description: 'Sample live traces and score production continuously.',
      to: '/evaluations/online-evals' as const,
      icon: Activity,
    },
    {
      key: 'annotation-queues',
      name: 'Annotation queues',
      description: 'Route outputs to humans for review and labeling.',
      to: '/evaluations/annotation-queues' as const,
      icon: ListTodo,
    },
  ]

  return (
    <div className="flex flex-col gap-4 p-4 pb-10 md:p-6">
      <div className="grid gap-4 sm:grid-cols-3">
        {summaries.map((summary, index) => (
          <Link
            key={summary.key}
            to={summary.to}
            className={`${linkCardClass} ${enterClass}`}
            style={enterDelay(index)}
          >
            <div className="flex items-center justify-between gap-2">
              <span className="flex items-center gap-2 text-xs font-medium text-brand-main-200">
                <summary.icon className="h-3.5 w-3.5 text-brand-main-300" />
                {summary.label}
              </span>
              <ArrowRight className="h-3.5 w-3.5 text-brand-main-400 transition-colors group-hover:text-brand-main-100" />
            </div>
            <div className="mt-3 text-2xl font-semibold tabular-nums text-brand-main-50">{summary.count}</div>
            <div className="mt-1 flex items-center gap-1.5 text-xs text-brand-main-300">
              {summary.live && <span className="h-1.5 w-1.5 rounded-full bg-info-solid" />}
              {summary.sub}
            </div>
          </Link>
        ))}
      </div>

      <section className={`${cardClass} ${enterClass}`} style={enterDelay(3)}>
        <div className="flex items-center justify-between gap-3 border-b border-[var(--es-edge)] px-4 py-3">
          <h2 className="text-[13px] font-medium text-brand-main-50">Recent runs</h2>
          <Link to="/evaluations/runs" className="text-xs text-brand-main-400 transition-colors hover:text-brand-main-50">
            View all
          </Link>
        </div>
        <div>
          {recentRuns.map((run: any, index: number) => (
            <Link
              key={run.id}
              to="/evaluations/runs/$runId"
              params={{ runId: run.id }}
              className={`flex items-center gap-3 px-4 py-2.5 transition-colors hover:bg-[var(--es-hover)] ${
                index > 0 ? 'border-t border-[var(--es-edge)]' : ''
              }`}
            >
              <RunStatusIcon status={run.status} />
              <span className="flex min-w-0 flex-1 items-center gap-1.5">
                <span className="truncate text-xs font-medium text-brand-main-50">{run.name}</span>
                {run.isBaseline && (
                  <span className="inline-flex shrink-0 items-center gap-0.5 rounded border border-warning-border bg-warning-surface-strong px-1 py-0.5 text-[10px] font-medium text-warning">
                    <Flag className="h-2.5 w-2.5" /> Baseline
                  </span>
                )}
              </span>
              <span className="hidden max-w-[180px] truncate text-xs text-brand-main-300 sm:block">
                {run.datasetName ?? run.datasetId}
              </span>
              <span className="hidden font-mono text-xs tabular-nums text-brand-main-300 sm:block">
                {run.completedItems ?? 0}/{run.totalItems ?? 0}
              </span>
              <span className="hidden shrink-0 text-xs text-brand-main-400 md:block">
                {run.createdAt ? formatTimestamp(run.createdAt) : '-'}
              </span>
            </Link>
          ))}
        </div>
      </section>

      <div className="grid gap-4 sm:grid-cols-3">
        {exploreLinks.map((link, index) => (
          <Link
            key={link.key}
            to={link.to}
            className={`${linkCardClass} ${enterClass}`}
            style={enterDelay(4 + index)}
          >
            <div className="mb-2 flex items-center gap-2">
              <link.icon className="h-3.5 w-3.5 text-brand-main-300" />
              <span className="text-[13px] font-medium text-brand-main-50">{link.name}</span>
            </div>
            <p className="text-xs leading-relaxed text-brand-main-300">{link.description}</p>
          </Link>
        ))}
      </div>
    </div>
  )
}
