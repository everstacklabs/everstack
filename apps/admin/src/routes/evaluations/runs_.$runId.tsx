import { useCallback, useMemo, useState } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import {
  useEvalRun,
  useEvalRunItems,
  useEvalRunSummary,
  useSetBaseline,
  useCancelEvalRun,
  useRetryEvalRun,
} from '@/hooks/evaluations/use-evals'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { SkelLine, SkelRows } from '@everstack/ui/rows'
import {
  Activity,
  Clock,
  Check,
  X,
  Download,
  Flag,
  TrendingDown,
  ArrowDown,
  RotateCcw,
  Square,
} from 'lucide-react'
import { usePermissions } from '@/hooks/auth'
import { CompareRunsButton } from '@/components/evaluations/eval-run-select-sheet'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { DetailHeading, OverflowMenu, QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { EvalItemSheet } from '@/components/evaluations/eval-item-sheet'
import { useFileUpload } from '@/hooks/storage/use-file-upload'
import { ObjectPurpose } from '@/server/storage'

const { Progress } = ui

/** The raised card the console's detail pages use. */
const CARD = 'es-raised rounded-[10px]'

export const Route = createFileRoute('/evaluations/runs_/$runId')({
  component: EvalRunDetailPage,
})

function StatusIcon({ status }: { status?: string }) {
  const s = status?.toLowerCase()
  if (s === 'completed')
    return <Check className="h-4 w-4 text-success" />
  if (s === 'running')
    return <Activity className="h-4 w-4 text-info" />
  if (s === 'failed')
    return <X className="h-4 w-4 text-danger" />
  if (s === 'cancelled')
    return <X className="h-4 w-4 text-brand-main-400" />
  return <Clock className="h-4 w-4 text-warning" />
}

/** One figure in the run summary: a quiet label over its value. */
function Stat({ label, value }: { label: string; value: React.ReactNode }) {
  return (
    <div className="min-w-0 px-4 py-3">
      <div className="truncate text-xs text-brand-main-400">{label}</div>
      <div className="mt-1 flex h-5 items-center text-[15px] font-medium tabular-nums text-brand-main-50">{value}</div>
    </div>
  )
}

const STAT_LABELS = ['Status', 'Total items', 'Completed', 'Failed', 'Progress', 'Evaluated'] as const
const SUMMARY_GRID = 'grid grid-cols-2 md:grid-cols-3 lg:grid-cols-6'

/** While the run loads: the summary's labels for real, its figures and the items as placeholders. */
function RunDetailSkeleton() {
  return (
    <>
      <div className="shrink-0 p-4">
        <section aria-label="Run summary" className={`${CARD} ${SUMMARY_GRID}`}>
          {STAT_LABELS.map((label) => (
            <Stat key={label} label={label} value={<SkelLine className="w-10" />} />
          ))}
        </section>
      </div>
      <SkelRows count={6} label="Loading eval run" lead="none" lines={1} meta trail="text" flush className="es-rule-b" />
    </>
  )
}

function EvalRunDetailPage() {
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

  return <EvalRunDetailPageContent />
}

function EvalRunDetailPageContent() {
  const { runId } = Route.useParams()
  const { data: run, isLoading: runLoading } = useEvalRun(runId)
  const runStatus = (run as any)?.status?.toLowerCase()
  const isActive = runStatus === 'pending' || runStatus === 'running'
  const { data: items, isLoading: itemsLoading } = useEvalRunItems(runId, isActive)
  const { data: summary } = useEvalRunSummary(runId, isActive)

  const { upload: uploadToStorage, isUploading: isExportingToStorage } =
    useFileUpload()
  const setBaselineMutation = useSetBaseline()
  const cancelMutation = useCancelEvalRun()
  const retryMutation = useRetryEvalRun()
  const { can } = usePermissions()
  const canEdit = can('resource:edit')

  const exportResults = useCallback(
    (mode: 'csv' | 'json' | 'storage') => {
      if (!items || items.length === 0) return

      const rows = items.map((item: any) => ({
        input: item.input,
        output: item.output,
        status: item.status,
        error: item.error,
        scores: item.scores,
        latencyMs: item.latencyMs,
      }))

      if (mode === 'storage') {
        const content = JSON.stringify(rows, null, 2)
        const blob = new Blob([content], { type: 'application/json' })
        const file = new File([blob], `eval-run-${runId}.json`, {
          type: 'application/json',
        })
        uploadToStorage(file, ObjectPurpose.EVAL_RESULT, 'eval_run', runId)
          .then(() => toast.success('Results exported to storage'))
          .catch(() => toast.error('Failed to export to storage'))
        return
      }

      let content: string
      let mime: string
      let ext: string

      if (mode === 'json') {
        content = JSON.stringify(rows, null, 2)
        mime = 'application/json'
        ext = 'json'
      } else {
        const header = 'input,output,status,error,scores,latencyMs'
        const csvRows = rows.map(
          (r: any) =>
            `${JSON.stringify(JSON.stringify(r.input))},${JSON.stringify(JSON.stringify(r.output))},${r.status ?? ''},${r.error ?? ''},${JSON.stringify(JSON.stringify(r.scores ?? {}))},${r.latencyMs ?? ''}`,
        )
        content = `${header}\n${csvRows.join('\n')}`
        mime = 'text/csv'
        ext = 'csv'
      }

      const blob = new Blob([content], { type: mime })
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = `eval-run-${runId}.${ext}`
      document.body.appendChild(a)
      a.click()
      document.body.removeChild(a)
      URL.revokeObjectURL(url)
    },
    [items, runId, uploadToStorage],
  )

  const [selectedItemId, setSelectedItemId] = useState<string | null>(null)
  const itemsList = items ?? []
  const selectedItem = useMemo(
    () =>
      itemsList.find(
        (i: any) => (i.id ?? i.datasetItemId) === selectedItemId,
      ) ?? null,
    [itemsList, selectedItemId],
  )
  const selectedIndex = useMemo(
    () =>
      itemsList.findIndex(
        (i: any) => (i.id ?? i.datasetItemId) === selectedItemId,
      ),
    [itemsList, selectedItemId],
  )

  const handleRowClick = useCallback((item: any) => {
    setSelectedItemId(item.id ?? item.datasetItemId)
  }, [])

  const handlePrevious = useCallback(() => {
    if (selectedIndex > 0) {
      const prev = itemsList[selectedIndex - 1]
      setSelectedItemId(prev.id ?? prev.datasetItemId)
    }
  }, [itemsList, selectedIndex])

  const handleNext = useCallback(() => {
    if (selectedIndex < itemsList.length - 1) {
      const next = itemsList[selectedIndex + 1]
      setSelectedItemId(next.id ?? next.datasetItemId)
    }
  }, [itemsList, selectedIndex])

  const columns: ColumnConfig<any>[] = useMemo(
    () => [
      {
        id: 'input',
        header: 'Input',
        width: 280,
        minWidth: 150,
        render: (item: any) => {
          const val =
            item.input && Object.keys(item.input).length > 0
              ? JSON.stringify(item.input)
              : null
          return (
            <span className="truncate font-mono text-xs text-brand-main-50">
              {val ?? '-'}
            </span>
          )
        },
      },
      {
        id: 'output',
        header: 'Output',
        width: 280,
        minWidth: 150,
        render: (item: any) => {
          const val =
            item.output && Object.keys(item.output).length > 0
              ? JSON.stringify(item.output)
              : null
          return (
            <span className="truncate font-mono text-xs text-brand-main-200">
              {val ?? '-'}
            </span>
          )
        },
      },
      {
        id: 'status',
        header: 'Status',
        width: 60,
        minWidth: 50,
        render: (item: any) => <StatusIcon status={item.status} />,
      },
      {
        id: 'error',
        header: 'Error',
        width: 200,
        minWidth: 120,
        render: (item: any) => (
          <span className="truncate text-xs text-danger">
            {item.error || '-'}
          </span>
        ),
      },
      {
        id: 'scores',
        header: 'Scores',
        width: 240,
        minWidth: 140,
        render: (item: any) => {
          if (!item.scores || Object.keys(item.scores).length === 0) {
            return (
              <span className="text-xs text-brand-main-400">-</span>
            )
          }
          const entries = Object.entries(item.scores).filter(
            ([k]) => !k.endsWith('_reason') && !k.endsWith('_error'),
          )
          if (entries.length === 0) {
            return (
              <span className="text-xs text-brand-main-400">-</span>
            )
          }
          return (
            <span className="text-xs text-brand-main-200">
              {entries
                .map(([k, v]) => {
                  const display =
                    v === true
                      ? 'Pass'
                      : v === false
                        ? 'Fail'
                        : typeof v === 'number'
                          ? (v as number).toFixed(2)
                          : String(v)
                  return `${k}: ${display}`
                })
                .join(', ')}
            </span>
          )
        },
      },
      {
        id: 'latency',
        header: 'Latency',
        width: 100,
        minWidth: 80,
        render: (item: any) => (
          <span className="p-0.5 text-xs tabular-nums text-brand-main-300">
            {item.latencyMs ? `${item.latencyMs}ms` : '-'}
          </span>
        ),
      },
      {
        id: 'trace',
        header: 'Trace',
        width: 110,
        minWidth: 80,
        render: (item: any) => {
          const tid: string | undefined = item.traceId || item.trace_id
          if (!tid)
            return (
              <span className="text-xs text-brand-main-400">-</span>
            )
          return (
            <a
              href={`/observability/traces?trace=${encodeURIComponent(tid)}`}
              onClick={(e) => e.stopPropagation()}
              className="font-mono text-[11px] text-brand-main-100 hover:text-brand-main-50 hover:underline"
              title={`Open trace ${tid}`}
            >
              {tid.slice(0, 8)}…
            </a>
          )
        },
      },
    ],
    [],
  )

  if (runLoading) {
    return (
      <div className="flex h-full w-full flex-col overflow-hidden">
        <PageToolbar>
          <DetailHeading backTo="/evaluations/runs" backLabel="Runs" title={runId} mono />
        </PageToolbar>
        <RunDetailSkeleton />
      </div>
    )
  }

  if (!run) {
    return (
      <div className="flex h-full w-full flex-col overflow-hidden">
        <PageToolbar>
          <DetailHeading backTo="/evaluations/runs" backLabel="Runs" title={runId} mono />
        </PageToolbar>
        <ListEmpty icon="heroicons:beaker" title="Eval run not found">
          This run does not exist or has been deleted.
        </ListEmpty>
      </div>
    )
  }

  const totalItems = (run as any).totalItems ?? 0
  const completedItems = (run as any).completedItems ?? 0
  const failedItems = (run as any).failedItems ?? 0
  const processedItems = completedItems + failedItems
  const progressPercent =
    totalItems > 0 ? (processedItems / totalItems) * 100 : 0
  const isRunning = (run as any).status?.toLowerCase() === 'running'
  const isPending = (run as any).status?.toLowerCase() === 'pending'
  const isCompleted = (run as any).status?.toLowerCase() === 'completed'
  const isBaseline = (run as any)?.isBaseline === true
  const regressionResult = (run as any)?.regressionResult
  const hasRegression = regressionResult?.hasRegression === true
  const regressedScores =
    (regressionResult?.scores as any[])?.filter((s: any) => s.regressed) ?? []

  return (
    <div className="flex flex-col h-full w-full overflow-hidden">
      <PageToolbar>
        {/* The heading gives way first, so the actions keep one line on a phone. */}
        <div className="min-w-0 flex-1 basis-0">
          <DetailHeading
            backTo="/evaluations/runs"
            backLabel="Runs"
            title={(run as any).name || runId}
            meta={(run as any).datasetName ?? undefined}
          />
        </div>
        {isBaseline ? (
          <span
            title="Baseline run"
            className="inline-flex h-6 shrink-0 items-center gap-1 rounded-[5px] bg-warning-surface-strong px-2 text-xs font-medium text-warning"
          >
            <Flag className="h-3 w-3" aria-hidden />
            <span className="max-md:sr-only">Baseline</span>
          </span>
        ) : (
          isCompleted &&
          canEdit && (
            <button
              type="button"
              className={QUIET_BUTTON}
              disabled={setBaselineMutation.isPending}
              onClick={() => {
                setBaselineMutation.mutate(runId, {
                  onSuccess: () => toast.success('Run set as baseline'),
                  onError: () => toast.error('Failed to set baseline'),
                })
              }}
            >
              <Flag aria-hidden />
              <span className="max-md:hidden">{setBaselineMutation.isPending ? 'Setting...' : 'Set as baseline'}</span>
            </button>
          )
        )}
        {(isRunning || isPending) && canEdit && (
          <button
            type="button"
            className={QUIET_BUTTON}
            disabled={cancelMutation.isPending}
            onClick={() => {
              if (!confirm('Stop this evaluation run?')) return
              cancelMutation.mutate(runId, {
                onError: () => toast.error('Failed to stop the run'),
              })
            }}
          >
            <Square aria-hidden />
            {cancelMutation.isPending ? 'Stopping...' : 'Stop'}
          </button>
        )}
        <CompareRunsButton appearance="quiet" initialRunIds={[runId]} />
        <OverflowMenu
          actions={[
            ...(canEdit && !isRunning && !isPending
              ? [
                  {
                    key: 'retry-failed',
                    label: 'Retry failed items',
                    icon: <RotateCcw />,
                    disabled: retryMutation.isPending || failedItems === 0,
                    onSelect: () =>
                      retryMutation.mutate(
                        { id: runId, retryAll: false },
                        { onError: () => toast.error('Failed to retry the run') },
                      ),
                  },
                  {
                    key: 'retry-all',
                    label: 'Retry all items',
                    icon: <RotateCcw />,
                    disabled: retryMutation.isPending,
                    onSelect: () =>
                      retryMutation.mutate(
                        { id: runId, retryAll: true },
                        { onError: () => toast.error('Failed to retry the run') },
                      ),
                  },
                  'separator' as const,
                ]
              : []),
            {
              key: 'export-csv',
              label: 'Download as CSV',
              icon: <Download />,
              disabled: !items?.length,
              onSelect: () => exportResults('csv'),
            },
            {
              key: 'export-json',
              label: 'Download as JSON',
              icon: <Download />,
              disabled: !items?.length,
              onSelect: () => exportResults('json'),
            },
            {
              key: 'export-storage',
              label: isExportingToStorage ? 'Exporting...' : 'Export to storage',
              icon: <Download />,
              disabled: !items?.length || isExportingToStorage,
              onSelect: () => exportResults('storage'),
            },
          ]}
        />
      </PageToolbar>

      {/* The summary stays put; the items scroll under it. */}
      <div className="shrink-0 space-y-4 p-4">
        <section aria-label="Run summary" className={CARD}>
          <div className={SUMMARY_GRID}>
            <Stat label="Status" value={<StatusIcon status={(run as any).status} />} />
            <Stat label="Total items" value={totalItems} />
            <Stat label="Completed" value={completedItems} />
            <Stat label="Failed" value={failedItems} />
            <Stat label="Progress" value={`${Math.round(progressPercent)}%`} />
            <Stat label="Evaluated" value={items?.length ?? 0} />
          </div>
          {(isRunning || isPending) && (
            <div className="space-y-2 border-t border-[var(--es-edge)] px-4 py-3">
              <div className="flex justify-between gap-3 text-xs text-brand-main-300">
                <span>
                  {processedItems} of {totalItems} items processed ({completedItems} passed, {failedItems} failed)
                </span>
                <span className="tabular-nums">{Math.round(progressPercent)}%</span>
              </div>
              <Progress value={progressPercent} className="h-1.5" />
            </div>
          )}
        </section>

        {summary && (summary as any).scores?.length > 0 && (
          <section aria-labelledby="run-scores-title">
            <h2 id="run-scores-title" className="mb-2.5 text-[13px] font-medium text-brand-main-200">
              Score summary
            </h2>
            <div className={`${CARD} grid grid-cols-2 md:grid-cols-4`}>
              {(summary as any).scores.map((score: any) => (
                <div key={score.name} className="min-w-0 px-4 py-3">
                  <div className="truncate text-xs text-brand-main-400">{score.name}</div>
                  <div className="mt-1 text-[15px] font-medium tabular-nums text-brand-main-50">
                    {typeof score.avgScore === 'number' ? score.avgScore.toFixed(2) : (score.avgScore ?? '-')}
                  </div>
                  {score.minScore !== undefined && (
                    <div className="mt-0.5 text-xs tabular-nums text-brand-main-400">
                      min {score.minScore?.toFixed?.(2) ?? score.minScore}, max{' '}
                      {score.maxScore?.toFixed?.(2) ?? score.maxScore}
                    </div>
                  )}
                </div>
              ))}
            </div>
          </section>
        )}

        {hasRegression && regressedScores.length > 0 && (
          <section role="alert" className="rounded-[10px] border border-danger-border bg-danger-surface p-4">
            <h2 className="flex items-center gap-2 text-[13px] font-medium text-danger">
              <TrendingDown className="h-4 w-4" aria-hidden /> Regression detected
            </h2>
            <p className="mt-0.5 text-xs text-brand-main-300">
              {regressedScores.length} score{regressedScores.length > 1 ? 's' : ''} regressed compared to the baseline
              run
            </p>
            <div className="mt-3 grid grid-cols-2 gap-2 md:grid-cols-4">
              {regressedScores.map((score: any) => (
                <div key={score.scoreName} className="min-w-0 rounded-md border border-danger-border px-3 py-2.5">
                  <div className="truncate text-xs text-brand-main-400">{score.scoreName}</div>
                  <div className="mt-1 flex items-center gap-2 tabular-nums">
                    <span className="text-[13px] text-brand-main-300">{score.baselineAvg?.toFixed(2)}</span>
                    <ArrowDown className="h-3 w-3 text-danger" aria-hidden />
                    <span className="text-[13px] font-medium text-danger">{score.currentAvg?.toFixed(2)}</span>
                  </div>
                  <div className="mt-0.5 text-xs text-danger">{(score.deltaPercent * -100)?.toFixed(1)}% drop</div>
                </div>
              ))}
            </div>
          </section>
        )}
      </div>

      {itemsLoading ? (
        <SkelRows count={6} label="Loading run items" lead="none" lines={1} meta trail="text" flush className="es-rule-b" />
      ) : itemsList.length === 0 ? (
        <ListEmpty
          icon="heroicons:beaker"
          title={isRunning || isPending ? 'Evaluation in progress' : 'No items evaluated'}
        >
          {isRunning || isPending ? 'Items appear here as they are graded.' : undefined}
        </ListEmpty>
      ) : (
        <ResponsiveTable
          columns={columns}
          data={itemsList}
          enableResizing={true}
          minTableWidth="100%"
          rowKey={(item: any) => item.id ?? item.datasetItemId}
          onRowClick={handleRowClick}
          rowClassName={(item: any) =>
            (item.id ?? item.datasetItemId) === selectedItemId
              ? 'bg-[var(--es-press)]'
              : 'transition-colors hover:bg-[var(--es-hover)]'
          }
          emptyMessage="No items evaluated."
        />
      )}

      <EvalItemSheet
        item={selectedItem}
        open={!!selectedItem}
        onClose={() => setSelectedItemId(null)}
        onPrevious={handlePrevious}
        onNext={handleNext}
        canGoPrevious={selectedIndex > 0}
        canGoNext={selectedIndex < itemsList.length - 1}
      />
    </div>
  )
}
