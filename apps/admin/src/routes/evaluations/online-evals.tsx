import { optionalFlag } from '@/components/evaluations/route-values'
import { useState } from 'react'
import { createFileRoute, Link, useNavigate } from '@tanstack/react-router'
import { z } from 'zod'
import { cn } from '@everstack/utils/functions/cn'
import { Button, toast } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { RelativeTime } from '@everstack/admin-core'
import { SkelRows } from '@everstack/ui/rows'
import {
  Search as SearchIcon,
  ChevronRight,
  Pause,
  Pencil,
  Play,
  Radio,
  Trash2,
} from 'lucide-react'
import { FeatureKey } from '@/config/features'
import { FeatureGatedError } from '@/components/ee/feature-gated-error'
import { usePermissions } from '@/hooks/auth'
import { useScoreConfigs } from '@/hooks/evaluations/use-score-configs'
import {
  useDeleteSamplingEvalRule,
  useEvaluation,
  useRunSamplingEvalRuleNow,
  useSamplingEvalRules,
  useUpdateSamplingEvalRule,
} from '@/hooks/evaluations/use-evals'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PageViews } from '@/components/layout/shell/page-views'
import {
  DetailHeading,
  OverflowMenu,
  PrimaryAction,
  QUIET_BUTTON,
  ToolbarSearch,
} from '@/components/layout/shell/toolbar-controls'
import {
  EvaluationViews,
  EvaluationsGate,
  OutcomeLabel,
} from '@/components/evaluations/overview-controls'
import { countLabel } from '@/components/evaluations/outcomes'
import { LiveRuleEditor } from '@/components/evaluations/live-rule-editor'
import { TrafficHistory } from '@/components/evaluations/score-history'
import {
  liveOutcome,
  describeFilters,
  durationLabel,
  frequency,
} from '@/components/evaluations/traffic'
import { fieldHint, FormRow } from '@/components/evaluations/definition-fields'
import { replayMask } from '@/lib/replay-privacy'
import { restorePageMemory, useRememberPage } from '@/lib/page-memory'
import type { SamplingEvalRule } from '@/server/evals'

const schema = z.object({
  rule: z.string().optional(),
  new: optionalFlag,
  edit: optionalFlag,
  task: z.string().optional(),
  from: z.string().optional(),
  scorer: z.string().optional(),
  search: z.string().optional().catch(undefined),
  view: z.enum(['active', 'paused', 'failed']).optional().catch(undefined),
})
const memory = ['view'] as const
export const Route = createFileRoute('/evaluations/online-evals')({
  validateSearch: schema,
  beforeLoad: restorePageMemory(
    'online-evals',
    memory,
    (s) => schema.safeParse(s).success,
  ),
  component: () => (
    <EvaluationsGate>
      <LiveTraffic />
    </EvaluationsGate>
  ),
})

const layout =
  '@container flex h-full min-w-0 flex-col text-[13px] text-brand-main-100'
const columns =
  'grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 gap-y-1 px-4 @[740px]:grid-cols-[minmax(0,1.65fr)_minmax(0,1fr)_minmax(0,1fr)_8rem_1rem]'
const link =
  'font-medium text-brand-main-100 underline decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50'
const report = (error: Error) => toast.error(error.message)

function LiveTraffic() {
  const search = Route.useSearch()
  const { can } = usePermissions()
  const rules = useSamplingEvalRules()
  const edit = !!search.edit && can('resource:edit')
  const rule = rules.data?.find((r) => r.id === search.rule)
  const origin = search.new
    ? search.from
    : edit
      ? rule?.evaluationId
      : undefined
  const evaluation = useEvaluation(origin ?? '')
  if (
    (search.rule && (rules.isPending || (rules.isError && !rule))) ||
    (origin && !evaluation.data)
  ) {
    const q = search.rule && !rule ? rules : evaluation
    return (
      <div className={layout}>
        <PageToolbar>
          <EvaluationViews view="live" />
        </PageToolbar>
        {q.isError ? (
          <FeatureGatedError
            featureKey={FeatureKey.EVALUATIONS}
            featureName="Live traffic"
            error={q.error}
            onRetry={() => void q.refetch()}
          />
        ) : (
          <SkelRows label="Loading live rule" count={5} />
        )}
      </div>
    )
  }
  if (search.rule && !rule)
    return (
      <div className={layout}>
        <PageToolbar>
          <EvaluationViews view="live" />
        </PageToolbar>
        <ListEmpty
          icon={Radio}
          title="Live rule unavailable"
          action={
            <Link to="/evaluations/online-evals" search={{}} className={link}>
              Show all rules
            </Link>
          }
        >
          This rule was removed or belongs to another workspace.
        </ListEmpty>
      </div>
    )
  if ((rule && edit) || (!rule && search.new && can('resource:create')))
    return (
      <LiveRuleEditor
        key={rule?.id ?? origin ?? 'new'}
        rule={rule}
        from={evaluation.data}
        scorer={search.scorer}
        task={search.task}
      />
    )
  if (rule) return <RuleDetail key={rule.id} rule={rule} />
  return <RuleList query={rules} />
}

function RuleList({
  query,
}: {
  query: ReturnType<typeof useSamplingEvalRules>
}) {
  const { can } = usePermissions()
  const navigate = useNavigate()
  const search = Route.useSearch()
  const [term, setTerm] = useState(search.search ?? '')
  useRememberPage('online-evals', { view: search.view }, memory)
  const q = term.trim().toLowerCase()
  const all = query.data ?? []
  const matching = all.filter((rule) =>
    [rule.name, rule.description, describeFilters(rule.filterPredicate)]
      .join(' ')
      .toLowerCase()
      .includes(q),
  )
  const active = matching.filter((r) => r.enabled)
  const paused = matching.filter((r) => !r.enabled)
  const failed = active.filter((r) => !!r.lastRunError)
  const view = search.view ?? 'all'
  const rows = { all: matching, active, paused, failed }[view]
  const create = can('resource:create')
    ? () =>
        void navigate({
          to: '/evaluations/online-evals',
          search: { new: true },
        })
    : undefined
  return (
    <div className={layout}>
      <PageToolbar>
        <EvaluationViews view="live" />
      </PageToolbar>
      <PageTabsTrailing>
        <div className="flex items-center gap-1.5" {...replayMask}>
          {!!all.length && (
            <ToolbarSearch
              compact
              label="Search rules"
              placeholder="Search rules"
              value={term}
              onChange={setTerm}
            />
          )}
          {create && (
            <PrimaryAction
              compact
              label="New rule"
              className="h-7"
              onClick={create}
            />
          )}
        </div>
      </PageTabsTrailing>
      {query.isPending ? (
        <SkelRows count={5} label="Loading rules" />
      ) : query.isError && !all.length ? (
        <FeatureGatedError
          featureKey={FeatureKey.EVALUATIONS}
          featureName="Live traffic"
          error={query.error}
          onRetry={query.refetch}
        />
      ) : !all.length ? (
        <ListEmpty
          icon={Radio}
          title="Score live traffic"
          action={
            create && (
              <Button size="sm" onClick={create}>
                New rule
              </Button>
            )
          }
        >
          Choose which model responses to sample and how to grade them. Open the
          original trace or send it for review.
        </ListEmpty>
      ) : (
        <>
          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--es-edge)] px-3 py-2">
            <PageViews<typeof view>
              label="Live rules"
              value={view}
              onChange={(v) =>
                void navigate({
                  to: '/evaluations/online-evals',
                  search: { view: v === 'all' ? undefined : v },
                  replace: true,
                })
              }
              tabs={[
                { key: 'all', label: 'All rules', count: matching.length },
                { key: 'active', label: 'Enabled', count: active.length },
                { key: 'paused', label: 'Paused', count: paused.length },
                {
                  key: 'failed',
                  label: 'Failed',
                  count: failed.length,
                  countTone: failed.length ? 'alert' : 'muted',
                },
              ]}
            />
            <span className={fieldHint}>
              Scores are saved on the original trace.
            </span>
          </div>
          <div className="min-h-0 flex-1 overflow-y-auto scrollbar-macos">
            {rows.length ? (
              <>
                <div
                  aria-hidden
                  className={cn(
                    columns,
                    fieldHint,
                    'hidden border-b border-[var(--es-edge)] py-2 @[740px]:grid',
                  )}
                >
                  <span>Rule and filters</span>
                  <span>Sampling</span>
                  <span>Last check</span>
                  <span>Status</span>
                </div>
                <ul className="divide-y divide-[var(--es-edge)]">
                  {rows.map((r) => (
                    <li key={r.id}>
                      <Link
                        to="/evaluations/online-evals"
                        search={{ rule: r.id }}
                        className={cn(
                          columns,
                          'py-3 hover:bg-[var(--es-hover)] focus-visible:outline-offset-[-2px]',
                        )}
                      >
                        <div className="min-w-0">
                          <p className="truncate font-medium text-brand-main-50">
                            {r.name}
                          </p>
                          <p className={cn(fieldHint, 'truncate')}>
                            {describeFilters(r.filterPredicate)}
                          </p>
                        </div>
                        <div className="min-w-0 @max-[740px]:col-start-1">
                          <p className="truncate tabular-nums">
                            {frequency(r)}
                          </p>
                          <p className={fieldHint}>
                            {countLabel(r.scorerConfigIds.length, 'scorer')}
                          </p>
                        </div>
                        <div className="min-w-0 @max-[740px]:col-span-full">
                          {r.lastRunAt ? (
                            <>
                              <p
                                className={cn(
                                  'truncate',
                                  r.lastRunError && 'text-danger',
                                )}
                              >
                                {r.lastRunError ||
                                  `${countLabel(r.lastRunScores, 'score')} · ${countLabel(r.lastRunTraceCount, 'trace')}`}
                              </p>
                              <span className={fieldHint}>
                                <RelativeTime value={r.lastRunAt} />
                              </span>
                            </>
                          ) : (
                            'No checks yet'
                          )}
                        </div>
                        <div className="@max-[740px]:col-start-2 @max-[740px]:row-start-1">
                          <OutcomeLabel result={liveOutcome(r)} />
                        </div>
                        <ChevronRight className="hidden size-4 text-brand-main-400 @[740px]:block" />
                      </Link>
                    </li>
                  ))}
                </ul>
              </>
            ) : (
              <ListEmpty
                icon={SearchIcon}
                title="No matching rules"
                action={
                  <button
                    className={QUIET_BUTTON}
                    onClick={() => {
                      setTerm('')
                      void navigate({
                        to: '/evaluations/online-evals',
                        search: {},
                      })
                    }}
                  >
                    Clear filters
                  </button>
                }
              />
            )}
          </div>
        </>
      )}
    </div>
  )
}

function RuleDetail({ rule: r }: { rule: SamplingEvalRule }) {
  const navigate = useNavigate()
  const { can } = usePermissions()
  const canEdit = can('resource:edit')
  const [confirm, setConfirm] = useState(false)
  const linked = useEvaluation(r.evaluationId)
  const configs = useScoreConfigs()
  const update = useUpdateSamplingEvalRule()
  const remove = useDeleteSamplingEvalRule()
  const run = useRunSamplingEvalRuleNow()
  const busy = r.running || run.isPending
  const sample = () =>
    run.mutate(r.id, {
      onError: report,
      onSuccess: (res) => {
        if (res.error) toast.error(res.error)
        else if (!res.tracesMatched) toast.success('No new matching traces')
        else
          toast.success(
            `${countLabel(res.scoresRecorded, 'score')} recorded from ${countLabel(res.tracesSampled, 'trace')}`,
          )
      },
    })
  const toggle = () =>
    update.mutate(
      { id: r.id, expectedRevision: r.revision, enabled: !r.enabled },
      {
        onError: report,
        onSuccess: () =>
          toast.success(r.enabled ? 'Rule paused' : 'Rule resumed'),
      },
    )
  return (
    <div className={layout}>
      <PageToolbar>
        <div className="min-w-0 flex-1 basis-0">
          <DetailHeading
            backTo="/evaluations/online-evals"
            backLabel="Live traffic"
            title={r.name}
          />
        </div>
        {canEdit && (
          <>
            <button
              className={QUIET_BUTTON}
              disabled={busy}
              onClick={() =>
                void navigate({
                  to: '/evaluations/online-evals',
                  search: { rule: r.id, edit: true },
                })
              }
            >
              <Pencil />
              <span className="max-md:sr-only">Edit</span>
            </button>
            <button
              className={QUIET_BUTTON}
              disabled={update.isPending || (!r.enabled && busy)}
              onClick={toggle}
            >
              {r.enabled ? <Pause /> : <Play />}
              {r.enabled ? 'Pause' : 'Resume'}
            </button>
            {r.enabled && (
              <PrimaryAction
                label={busy ? 'Sampling…' : 'Run now'}
                icon={<Play />}
                disabled={busy || update.isPending}
                className="h-7"
                onClick={sample}
              />
            )}
          </>
        )}
        {can('resource:delete') && (
          <OverflowMenu
            actions={[
              {
                key: 'delete',
                label: 'Delete rule',
                icon: <Trash2 />,
                disabled: busy,
                onSelect: () => setConfirm(true),
              },
            ]}
          />
        )}
      </PageToolbar>
      <div className="min-h-0 flex-1 overflow-y-auto scrollbar-macos">
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-[var(--es-edge)] px-4 py-4">
          <OutcomeLabel result={liveOutcome(r)} />
          {r.lastRunAt ? (
            <>
              <span className="tabular-nums">
                {countLabel(r.lastRunMatched, 'trace')} matched ·{' '}
                {r.lastRunTraceCount} sampled ·{' '}
                {countLabel(r.lastRunScores, 'score')} saved
              </span>
              <span className={fieldHint}>
                Last check <RelativeTime value={r.lastRunAt} />
              </span>
            </>
          ) : (
            <p className={fieldHint}>
              {r.enabled && r.intervalSeconds
                ? 'Waiting for the first scheduled check.'
                : 'No checks yet.'}
            </p>
          )}
          {r.lastRunError && (
            <p role="alert" className="w-full break-words text-danger">
              {r.lastRunError}
            </p>
          )}
          {run.error && (
            <p role="alert" className="w-full text-danger">
              {run.error.message}
            </p>
          )}
        </div>
        <FormRow title="Traffic">
          {r.description && (
            <p className="whitespace-pre-wrap break-words">{r.description}</p>
          )}
          {!!r.evaluationId && (
            <Link
              className={link}
              to="/evaluations/$evaluationId"
              params={{ evaluationId: r.evaluationId }}
            >
              {linked.data?.name ?? 'Linked evaluation'}
            </Link>
          )}
          <p className="break-words">{describeFilters(r.filterPredicate)}</p>
          <p className={fieldHint}>
            {frequency(r)} · Look back {durationLabel(r.lookbackSeconds)} · Only
            new matching responses
          </p>
        </FormRow>
        <FormRow title="Scorers">
          <div className="flex flex-wrap gap-3 py-1">
            {r.scorerConfigIds.map((id) => (
              <Link
                className={link}
                key={id}
                to="/evaluations/score-configs/$configId"
                params={{ configId: id }}
              >
                {configs.data?.find((c) => c.id === id)?.name ??
                  (configs.isPending ? 'Loading…' : 'Unavailable scorer')}
              </Link>
            ))}
          </div>
        </FormRow>
        <h2 className="flex flex-wrap items-center gap-2 border-b border-[var(--es-edge)] px-4 py-3 font-medium text-brand-main-50">
          <Radio className="size-4" />
          Recent scores
        </h2>
        <TrafficHistory ruleId={r.id} />
      </div>
      <ui.AlertDialog open={confirm} onOpenChange={setConfirm}>
        <ui.AlertDialogContent>
          <ui.AlertDialogTitle>Delete live rule?</ui.AlertDialogTitle>
          <ui.AlertDialogDescription>
            This stops sampling for {r.name}. Existing scores remain on their
            traces.
          </ui.AlertDialogDescription>
          <ui.AlertDialogFooter>
            <ui.AlertDialogCancel>Cancel</ui.AlertDialogCancel>
            <ui.AlertDialogAction
              onClick={() =>
                remove.mutate(r.id, {
                  onError: report,
                  onSuccess: () =>
                    void navigate({
                      to: '/evaluations/online-evals',
                      search: {},
                      replace: true,
                    }),
                })
              }
            >
              Delete rule
            </ui.AlertDialogAction>
          </ui.AlertDialogFooter>
        </ui.AlertDialogContent>
      </ui.AlertDialog>
    </div>
  )
}
