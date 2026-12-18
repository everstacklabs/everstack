import { ui } from '@everstack/ui'
import { FeatureGatedError } from '@/components/ee/feature-gated-error'
import { replayMask } from '@/lib/replay-privacy'
import { useMemo, useState } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { z } from 'zod'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import { useEvalRuns, useDeleteEvalRun } from '@/hooks/evaluations/use-evals'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { Button, toast } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import { formatTimestamp } from '@everstack/utils/functions/index'
import {
  FlaskConical,
  Search as SearchIcon,
  Flag,
  Trash2,
  Copy,
} from 'lucide-react'
import {
  EvaluationViews,
  OutcomeLabel,
} from '@/components/evaluations/overview-controls'
import {
  runOutcome,
  runSummary,
  targetName,
  triggerText,
} from '@/components/evaluations/outcomes'
import { useDatasets } from '@/hooks/evaluations/use-datasets'
import type { EvalRun } from '@/server/evals'
import { usePermissions } from '@/hooks/auth'
import { CompareRunsButton } from '@/components/evaluations/eval-run-select-sheet'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PageViews, type PageView } from '@/components/layout/shell/page-views'
import {
  FilterMenu,
  PrimaryAction,
  ToolbarSearch,
  type FilterDimension,
} from '@/components/layout/shell/toolbar-controls'
import { restorePageMemory, useRememberPage } from '@/lib/page-memory'
import { ListEmpty } from '@/components/layout/shell/list-empty'

const {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} = ui

const RUN_STATUSES = [
  'pending',
  'running',
  'completed',
  'failed',
  'cancelled',
] as const
type RunStatusView = 'all' | (typeof RUN_STATUSES)[number]

const runsSearchSchema = z.object({
  status: z.enum(RUN_STATUSES).optional().catch(undefined),
  search: z.string().optional().catch(undefined),
  target: z.string().optional().catch(undefined),
  dataset: z.string().optional().catch(undefined),
})

/** Only the status view is remembered; a search or a filter is a one-off. */
const MEMORY_KEYS = ['status'] as const

export const Route = createFileRoute('/evaluations/runs')({
  component: EvalRunsPage,
  validateSearch: runsSearchSchema,
  beforeLoad: restorePageMemory(
    'eval-runs',
    MEMORY_KEYS,
    (s) => runsSearchSchema.safeParse(s).success,
  ),
})

const EVAL_RUNS_DOCS_URL =
  'https://docs.everstack.ai/getting-started/evaluations/runs'

const STATUS_LABELS: Record<(typeof RUN_STATUSES)[number], string> = {
  pending: 'Queued',
  running: 'Running',
  completed: 'Completed',
  failed: 'Failed',
  cancelled: 'Cancelled',
}

function EvalRunsPage() {
  const gate = useFeatureGate(FeatureKey.EVALUATIONS)

  if (gate.isBlocked) {
    return (
      <FeatureGateBanner
        featureName="Evaluation Runs"
        description="Run evaluations with scheduled runs, regression detection, and scoring."
        requiredTier="Pro"
        upgradeUrl={gate.upgradeUrl}
        isCE={gate.isCE}
      />
    )
  }

  return <EvalRunsPageContent />
}

function EvalRunsPageContent() {
  const navigate = useNavigate()
  const search = Route.useSearch()
  const navigateRuns = Route.useNavigate()
  useRememberPage('eval-runs', { status: search.status }, MEMORY_KEYS)
  const { can } = usePermissions()
  const canCreate = can('resource:create')
  const { data: runs, isLoading, error, refetch } = useEvalRuns()
  const deleteMutation = useDeleteEvalRun()

  const [deleteTarget, setDeleteTarget] = useState<{
    id: string
    name: string
  } | null>(null)
  const statusView: RunStatusView = search.status ?? 'all'
  const update = (patch: Partial<z.infer<typeof runsSearchSchema>>) =>
    navigateRuns({ search: (prev) => ({ ...prev, ...patch }), replace: true })

  const handleDelete = async () => {
    if (!deleteTarget) return
    try {
      await deleteMutation.mutateAsync(deleteTarget.id)
      toast.success('Evaluation run deleted')
    } catch {
      toast.error('Failed to delete evaluation run')
    } finally {
      setDeleteTarget(null)
    }
  }

  const { data: datasets } = useDatasets()
  const names = useMemo(
    () => new Map(datasets?.map((d) => [d.id, d.name])),
    [datasets],
  )
  const allRuns = runs ?? []
  const query = (search.search ?? '').trim().toLowerCase()
  // Narrowed by search and the filters, before the status view: the view
  // counts say how many of what is in reach sit in each status.
  const narrowed = useMemo(
    () =>
      allRuns.filter((run: EvalRun) => {
        if (search.target && run.evalTargetType !== search.target) return false
        if (search.dataset && run.datasetId !== search.dataset) return false
        if (!query) return true
        return [
          run.name,
          names.get(run.datasetId),
          run.datasetId,
          run.evalTargetType,
          targetName(run),
          triggerText(run),
          run.status,
          runOutcome(run).label,
          run.id,
        ]
          .filter(Boolean)
          .join(' ')
          .toLowerCase()
          .includes(query)
      }),
    [allRuns, search.target, search.dataset, query, names],
  )
  const filteredRuns = useMemo(
    () =>
      statusView === 'all'
        ? narrowed
        : narrowed.filter(
            (run: EvalRun) => run.status?.toLowerCase() === statusView,
          ),
    [narrowed, statusView],
  )

  const statusCount = (status: string) =>
    narrowed.filter((run: EvalRun) => run.status?.toLowerCase() === status)
      .length
  // A status with no runs is no view worth a tab, unless it is the open one.
  const statusTabs: PageView<RunStatusView>[] = [
    { key: 'all', label: 'All', count: narrowed.length },
    ...RUN_STATUSES.filter(
      (st) => statusCount(st) > 0 || st === statusView,
    ).map((st) => ({
      key: st,
      label: STATUS_LABELS[st],
      count: statusCount(st),
      countTone: st === 'failed' ? ('alert' as const) : undefined,
    })),
  ]

  // Filter by what the runs actually hold.
  const tally = (
    key: (run: EvalRun) => string | undefined,
    label: (v: string, run: EvalRun) => string,
  ) => {
    const seen = new Map<string, { label: string; count: number }>()
    for (const run of allRuns) {
      const v = key(run)
      if (!v) continue
      const cur = seen.get(v)
      seen.set(v, {
        label: cur?.label ?? label(v, run),
        count: (cur?.count ?? 0) + 1,
      })
    }
    return [...seen]
      .map(([value, o]) => ({ value, ...o }))
      .sort((a, b) => a.label.localeCompare(b.label))
  }
  const targetOptions = tally(
    (r) => r.evalTargetType,
    (v) => v.charAt(0).toUpperCase() + v.slice(1),
  )
  const datasetOptions = tally(
    (r) => r.datasetId,
    (v, r) => names.get(r.datasetId) || v,
  )
  const filters: FilterDimension[] = [
    ...(targetOptions.length > 1 || search.target
      ? [
          {
            key: 'target',
            label: 'Target',
            value: search.target,
            options: targetOptions,
            onChange: (v: string | undefined) => update({ target: v }),
          },
        ]
      : []),
    ...(datasetOptions.length > 1 || search.dataset
      ? [
          {
            key: 'dataset',
            label: 'Dataset',
            value: search.dataset,
            options: datasetOptions,
            onChange: (v: string | undefined) => update({ dataset: v }),
          },
        ]
      : []),
  ]
  const newRun = canCreate
    ? () => void navigate({ to: '/evaluations/runs/new' })
    : undefined

  const columns: ColumnConfig<EvalRun>[] = [
    {
      id: 'name',
      header: 'Name',
      width: 220,
      minWidth: 140,
      render: (run: EvalRun) => (
        <span className="flex items-center gap-1.5 truncate text-xs font-medium text-brand-main-50">
          {run.name}
          {run.runNumber > 0 && (
            <span className="font-normal text-brand-main-300">
              {' '}
              · Run {run.runNumber}
            </span>
          )}
          {run.isBaseline && (
            <span className="inline-flex shrink-0 items-center gap-0.5 rounded border border-warning-border bg-warning-surface-strong px-1 py-0.5 text-[10px] font-medium text-warning">
              <Flag className="h-2.5 w-2.5" /> Baseline
            </span>
          )}
        </span>
      ),
    },
    {
      id: 'status',
      header: 'Result',
      width: 146,
      minWidth: 120,
      render: (run) => <OutcomeLabel result={runOutcome(run)} />,
    },
    {
      id: 'target',
      header: 'Target',
      width: 172,
      minWidth: 100,
      render: (run) => (
        <span className="truncate text-xs text-brand-main-100">
          {targetName(run)}
        </span>
      ),
    },
    {
      id: 'dataset',
      header: 'Dataset',
      width: 148,
      minWidth: 90,
      render: (run) => (
        <span className="truncate text-xs text-brand-main-100">
          {names.get(run.datasetId) ?? 'Unavailable'}
        </span>
      ),
    },
    {
      id: 'scores',
      header: 'Scores or progress',
      width: 225,
      minWidth: 125,
      render: (run) => (
        <span className="truncate text-xs tabular-nums text-brand-main-100">
          {runSummary(run)}
        </span>
      ),
    },
    {
      id: 'trigger',
      header: 'Source',
      width: 90,
      minWidth: 70,
      render: (run) => (
        <span className="text-xs text-brand-main-200">{triggerText(run)}</span>
      ),
    },
    {
      id: 'createdAt',
      header: 'Created',
      width: 160,
      minWidth: 140,
      render: (run: EvalRun) => (
        <span className="truncate text-xs text-brand-main-100">
          {run.createdAt ? formatTimestamp(run.createdAt) : '-'}
        </span>
      ),
    },
  ]

  return (
    <div className="flex flex-col h-full w-full overflow-hidden">
      <PageToolbar>
        <EvaluationViews view="runs" />
      </PageToolbar>
      {allRuns.length > 0 && (
        <div className="border-b border-[var(--es-edge)] px-3 py-2">
          <PageViews<RunStatusView>
            label="Run status"
            value={statusView}
            onChange={(value) =>
              update({ status: value === 'all' ? undefined : value })
            }
            tabs={statusTabs}
          />
        </div>
      )}
      <PageTabsTrailing>
        <div
          className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5"
          {...replayMask}
        >
          {(allRuns.length > 0 || !!search.search) && (
            <ToolbarSearch
              compact
              label="Search runs"
              placeholder="Search runs"
              value={search.search ?? ''}
              onChange={(q) => update({ search: q || undefined })}
            />
          )}
          <FilterMenu
            compact
            dimensions={filters}
            onClearAll={() => update({ target: undefined, dataset: undefined })}
          />
          {allRuns.length > 1 && <CompareRunsButton appearance="quiet" />}
          {newRun && (
            <PrimaryAction
              compact
              label="New run"
              className="h-7"
              onClick={newRun}
            />
          )}
        </div>
      </PageTabsTrailing>

      {isLoading ? (
        <SkelRows
          count={6}
          label="Loading runs"
          lead="dot"
          lines={1}
          meta
          trail="icon"
          flush
          className="es-rule-b"
        />
      ) : error ? (
        <FeatureGatedError
          featureKey={FeatureKey.EVALUATIONS}
          featureName="Runs"
          error={error}
          onRetry={refetch}
        />
      ) : allRuns.length === 0 ? (
        <ListEmpty icon={FlaskConical} title="No eval runs yet">
          Test a model or prompt against a dataset, then compare responses. To
          run from code,{' '}
          <a
            href={EVAL_RUNS_DOCS_URL}
            target="_blank"
            rel="noopener noreferrer"
            className="text-brand-main-100 underline decoration-dashed decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50"
          >
            see the SDK guide
          </a>
          .
        </ListEmpty>
      ) : filteredRuns.length === 0 ? (
        <ListEmpty
          icon={SearchIcon}
          title="No runs match"
          action={
            <Button
              variant="outline"
              onClick={() =>
                update({
                  search: undefined,
                  target: undefined,
                  dataset: undefined,
                  status: undefined,
                })
              }
            >
              Clear search and filters
            </Button>
          }
        />
      ) : (
        <ResponsiveTable
          columns={columns}
          data={filteredRuns}
          enableResizing={true}
          minTableWidth="100%"
          emptyMessage="No evaluation runs match this view."
          onRowClick={(run: EvalRun) =>
            navigate({
              to: '/evaluations/runs/$runId',
              params: { runId: run.id },
            })
          }
          rowKey={(run: EvalRun) => run.id}
          rowActions={[
            ...(canCreate
              ? [
                  {
                    label: 'Use as new eval',
                    icon: <Copy className="size-4" />,
                    onClick: (run: EvalRun) =>
                      void navigate({
                        to: '/evaluations/new',
                        search: { fromRun: run.id },
                      }),
                  },
                ]
              : []),
            ...(can('resource:delete')
              ? [
                  {
                    label: 'Delete',
                    icon: <Trash2 className="w-4 h-4" />,
                    variant: 'destructive' as const,
                    onClick: (run: EvalRun) => {
                      setDeleteTarget({ id: run.id, name: run.name })
                    },
                  },
                ]
              : []),
          ]}
        />
      )}

      {/* Delete Confirmation */}
      <AlertDialog
        open={!!deleteTarget}
        onOpenChange={(open) => !open && setDeleteTarget(null)}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Delete evaluation run</AlertDialogTitle>
            <AlertDialogDescription>
              Are you sure you want to delete "{deleteTarget?.name}"? This will
              permanently remove the run and all its items. This action cannot
              be undone.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction onClick={handleDelete} variant="destructive">
              {deleteMutation.isPending ? 'Deleting...' : 'Delete'}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}
