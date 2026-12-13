import { FeatureGatedError } from '@/components/ee/feature-gated-error'
import { replayMask } from '@/lib/replay-privacy'
import { useMemo, useState } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import { useScoreConfigs } from '@/hooks/evaluations/use-score-configs'
import {
  useSamplingEvalRules,
  useCreateSamplingEvalRule,
  useUpdateSamplingEvalRule,
  useDeleteSamplingEvalRule,
  useRunSamplingEvalRuleNow,
} from '@/hooks/evaluations/use-evals'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { Button, Slider, toast } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { SkelRows } from '@everstack/ui/rows'
import { Pause, Play, Trash2, Zap, Activity, Search as SearchIcon, ClipboardCheck } from 'lucide-react'
import { usePermissions } from '@/hooks/auth'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PageViews } from '@/components/layout/shell/page-views'
import { PrimaryAction, ToolbarSearch } from '@/components/layout/shell/toolbar-controls'
import { restorePageMemory, useRememberPage } from '@/lib/page-memory'
import {
  EvaluationField,
  EvaluationDisclosure,
  EvaluationInlineAction,
  evaluationErrorClass,
  evaluationInputClass,
  evaluationPanelClass,
  evaluationSheetBodyClass,
  evaluationSheetContentClass,
  evaluationSheetFooterClass,
  evaluationTextareaClass,
} from '@/components/evaluations/evaluation-form'

const {
  Input,
  Textarea,
  Sheet,
  SheetContent,
  SheetFooter,
  SheetHeader,
  SheetTitle,
  SheetBody,
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} = ui

type RuleView = 'all' | 'active' | 'paused'

const onlineEvalsSearchSchema = z.object({
  view: z.enum(['active', 'paused']).optional().catch(undefined),
  search: z.string().optional().catch(undefined),
})

/** Only the view is remembered; a search is a one-off. */
const MEMORY_KEYS = ['view'] as const

export const Route = createFileRoute('/evaluations/online-evals')({
  component: OnlineEvalsPage,
  validateSearch: onlineEvalsSearchSchema,
  beforeLoad: restorePageMemory('online-evals', MEMORY_KEYS, (s) => onlineEvalsSearchSchema.safeParse(s).success),
})

function OnlineEvalsPage() {
  const gate = useFeatureGate(FeatureKey.EVALUATIONS)

  if (gate.isBlocked) {
    return (
      <FeatureGateBanner
        featureName="Online Evals"
        description="Continuously score a sample of your production traces so quality is measured where it actually happens."
        requiredTier="Pro"
        upgradeUrl={gate.upgradeUrl}
        isCE={gate.isCE}
      />
    )
  }

  return <OnlineEvalsPageContent />
}

function OnlineEvalsPageContent() {
  const search = Route.useSearch()
  const navigateRules = Route.useNavigate()
  useRememberPage('online-evals', { view: search.view }, MEMORY_KEYS)
  const update = (patch: Partial<z.infer<typeof onlineEvalsSearchSchema>>) =>
    navigateRules({ search: (prev) => ({ ...prev, ...patch }), replace: true })
  const { can } = usePermissions()
  const canCreate = can('resource:create')
  const { data: rules, isLoading, error, refetch } = useSamplingEvalRules()
  const { data: scoreConfigs, isLoading: loadingScorers, isError: scorersFailed } = useScoreConfigs()
  const createMutation = useCreateSamplingEvalRule()
  const updateMutation = useUpdateSamplingEvalRule()
  const deleteMutation = useDeleteSamplingEvalRule()
  const runNowMutation = useRunSamplingEvalRuleNow()

  const [sheetOpen, setSheetOpen] = useState(false)
  const [deleteTarget, setDeleteTarget] = useState<{ id: string; name: string } | null>(null)
  const [runningId, setRunningId] = useState<string | null>(null)

  // Create form state
  const [name, setName] = useState('')
  const [selectedScorers, setSelectedScorers] = useState<string[]>([])
  const [sampleRate, setSampleRate] = useState(0.1)
  const [intervalSeconds, setIntervalSeconds] = useState('300')
  const [lookbackSeconds, setLookbackSeconds] = useState('3600')
  const [description, setDescription] = useState('')
  const [filterJson, setFilterJson] = useState('')
  const [filterError, setFilterError] = useState<string | null>(null)
  const [advancedOpen, setAdvancedOpen] = useState(false)

  const allRules = (rules ?? []) as any[]
  const view: RuleView = search.view ?? 'all'
  const query = (search.search ?? '').trim().toLowerCase()
  const searched = useMemo(() => {
    if (!query) return allRules
    return allRules.filter((r) =>
      [r.name, r.description].filter(Boolean).join(' ').toLowerCase().includes(query),
    )
  }, [allRules, query])
  const filtered = view === 'all' ? searched : searched.filter((r) => !!r.enabled === (view === 'active'))
  const activeCount = searched.filter((r) => r.enabled).length
  const newRule = canCreate ? () => setSheetOpen(true) : undefined

  const toggleScorer = (id: string) =>
    setSelectedScorers((current) =>
      current.includes(id) ? current.filter((x) => x !== id) : [...current, id],
    )

  const resetForm = () => {
    setName('')
    setSelectedScorers([])
    setSampleRate(0.1)
    setIntervalSeconds('300')
    setLookbackSeconds('3600')
    setDescription('')
    setFilterJson('')
    setFilterError(null)
    setAdvancedOpen(false)
  }

  const handleCreate = async (event: React.FormEvent) => {
    event.preventDefault()
    let filterPredicate: Record<string, any> | undefined
    if (filterJson.trim()) {
      try {
        filterPredicate = JSON.parse(filterJson)
        setFilterError(null)
      } catch {
        setFilterError('Filter must be valid JSON')
        return
      }
    }
    try {
      await createMutation.mutateAsync({
        name,
        description: description || undefined,
        filterPredicate,
        sampleRate,
        scorerConfigIds: selectedScorers,
        lookbackSeconds: Number(lookbackSeconds) || undefined,
        intervalSeconds: Number(intervalSeconds) || 0,
        enabled: true,
      })
      toast.success('Online eval rule created')
      resetForm()
      setSheetOpen(false)
    } catch {
      toast.error('Failed to create rule')
    }
  }

  const handleToggle = async (row: any) => {
    try {
      await updateMutation.mutateAsync({
        id: row.id,
        enabled: !row.enabled,
        scorerConfigIds: row.scorerConfigIds ?? [],
      })
      toast.success(row.enabled ? 'Rule paused' : 'Rule resumed')
    } catch {
      toast.error('Failed to update rule')
    }
  }

  const handleRunNow = async (row: any) => {
    setRunningId(row.id)
    try {
      const res = await runNowMutation.mutateAsync(row.id)
      if (res.error) {
        toast.error(res.error)
      } else {
        toast.success(
          `Matched ${res.tracesMatched}, sampled ${res.tracesSampled}, scored ${res.scoresRecorded}`,
        )
      }
    } catch {
      toast.error('Failed to run rule')
    } finally {
      setRunningId(null)
    }
  }

  const handleDelete = async () => {
    if (!deleteTarget) return
    try {
      await deleteMutation.mutateAsync(deleteTarget.id)
      toast.success('Rule deleted')
      setDeleteTarget(null)
    } catch {
      toast.error('Failed to delete rule')
    }
  }

  const columns: ColumnConfig<any>[] = useMemo(
    () => [
      {
        id: 'name',
        header: 'Name',
        width: 220,
        minWidth: 160,
        render: (row) => (
          <span className="truncate text-xs font-medium text-brand-main-50">
            {row.name}
          </span>
        ),
      },
      {
        id: 'status',
        header: 'Status',
        width: 110,
        minWidth: 90,
        render: (row) => (
          <span
            className={`shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium ${
              row.enabled
                ? 'bg-success-surface-strong text-success'
                : 'bg-[var(--es-hover)] text-brand-main-300'
            }`}
          >
            {row.enabled ? 'Active' : 'Paused'}
          </span>
        ),
      },
      {
        id: 'sampleRate',
        header: 'Sample',
        width: 90,
        minWidth: 70,
        render: (row) => (
          <span className="font-mono text-xs tabular-nums text-brand-main-200">
            {Math.round((Number(row.sampleRate) || 0) * 100)}%
          </span>
        ),
      },
      {
        id: 'interval',
        header: 'Interval',
        width: 110,
        minWidth: 90,
        render: (row) => (
          <span className="text-xs text-brand-main-200">
            {Number(row.intervalSeconds) > 0 ? `${row.intervalSeconds}s` : 'Manual'}
          </span>
        ),
      },
      {
        id: 'scorers',
        header: 'Scorers',
        width: 90,
        minWidth: 70,
        render: (row) => (
          <span className="text-xs text-brand-main-300">
            {row.scorerConfigIds?.length ?? 0}
          </span>
        ),
      },
      {
        id: 'lastRun',
        header: 'Last run',
        width: 160,
        minWidth: 120,
        render: (row) => (
          <span className="text-xs text-brand-main-300">
            {Number(row.lastRunTraceCount) > 0
              ? `${row.lastRunTraceCount} traces`
              : row.lastRunError
                ? 'Error'
                : '-'}
          </span>
        ),
      },
    ],
    [],
  )

  return (
    <div className="flex h-full w-full flex-col overflow-hidden">
      {allRules.length > 0 && (
        <PageToolbar>
          <PageViews<RuleView>
            label="Rule views"
            value={view}
            onChange={(value) => update({ view: value === 'all' ? undefined : value })}
            tabs={[
              { key: 'all', label: 'All', count: searched.length },
              { key: 'active', label: 'Active', count: activeCount },
              { key: 'paused', label: 'Paused', count: searched.length - activeCount },
            ]}
          />
        </PageToolbar>
      )}
      <PageTabsTrailing>
        <div className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5" {...replayMask}>
          {(allRules.length > 0 || !!search.search) && (
            <ToolbarSearch
              compact
              label="Search rules"
              placeholder="Search rules"
              value={search.search ?? ''}
              onChange={(q) => update({ search: q || undefined })}
            />
          )}
          {newRule && <PrimaryAction compact label="New rule" className="h-7" onClick={newRule} />}
        </div>
      </PageTabsTrailing>

      {isLoading ? (
        <SkelRows count={6} label="Loading rules" lead="none" lines={1} meta trail="icon" flush className="es-rule-b" />
      ) : error ? (
        <FeatureGatedError featureKey={FeatureKey.EVALUATIONS} featureName="Rules" error={error} onRetry={refetch} />
      ) : allRules.length === 0 ? (
        <ListEmpty
          icon={Activity}
          title="No online eval rules yet"
        >
          Sample a slice of live traces and run your scorers on them automatically, so quality trends show up where
          users actually are.
        </ListEmpty>
      ) : filtered.length === 0 ? (
        <ListEmpty
          icon={SearchIcon}
          title="No rules match"
          action={
            <Button variant="outline" onClick={() => update({ search: undefined, view: undefined })}>
              Clear search and view
            </Button>
          }
        />
      ) : (
        <ResponsiveTable
          tableId="evaluations-online-evals"
          columns={columns}
          data={filtered}
          rowKey={(row) => row.id}
          minTableWidth="100%"
          emptyMessage="No rules match this view."
          rowActions={[
            {
              label: 'Run now',
              icon: <Zap className="h-4 w-4" />,
              disabled: (row: any) => runningId === row.id,
              onClick: (row) => void handleRunNow(row),
            },
            {
              label: 'Toggle',
              icon: <Pause className="h-4 w-4" />,
              onClick: (row) => void handleToggle(row),
            },
            {
              label: 'Delete',
              icon: <Trash2 className="h-4 w-4" />,
              variant: 'destructive',
              onClick: (row) => setDeleteTarget({ id: row.id, name: row.name }),
            },
          ]}
        />
      )}

      <Sheet open={sheetOpen} onOpenChange={setSheetOpen}>
        <SheetContent side="right" className={evaluationSheetContentClass}>
          <SheetHeader>
            <SheetTitle>New Online Eval Rule</SheetTitle>
          </SheetHeader>
          <form onSubmit={handleCreate} className="flex min-h-0 flex-1 flex-col">
            <SheetBody className={evaluationSheetBodyClass}>
              {createMutation.error && (
                <div className={evaluationErrorClass}>
                  {(createMutation.error as Error).message}
                </div>
              )}

              <EvaluationField label="Name">
                <Input
                  placeholder="Production faithfulness sampling"
                  value={name}
                  onChange={(event) => setName(event.target.value)}
                  required
                  className={evaluationInputClass}
                />
              </EvaluationField>

              <EvaluationField
                label="Sample rate"
                action={
                  <span className="font-mono text-xs tabular-nums text-brand-main-200">
                    {Math.round(sampleRate * 100)}%
                  </span>
                }
              >
                <Slider
                  value={[sampleRate]}
                  onValueChange={([value]) => setSampleRate(value ?? 0)}
                  min={0}
                  max={1}
                  step={0.05}
                />
                <p className="text-[11px] text-brand-main-400">
                  1–10% for high volume, 50–100% for critical paths.
                </p>
              </EvaluationField>

              <EvaluationField
                label="Scorers"
                action={
                  <EvaluationInlineAction>{`${selectedScorers.length} selected`}</EvaluationInlineAction>
                }
              >
                <div className={`${evaluationPanelClass} max-h-56 space-y-1 overflow-y-auto p-3`}>
                  {loadingScorers ? (
                  <p role="status" className="p-3 text-sm text-brand-main-400">Loading scorers…</p>
                ) : scorersFailed ? (
                  <p role="alert" className="p-3 text-sm text-danger">Could not load scorers.</p>
                ) : !scoreConfigs?.length ? (
                    <ListEmpty compact icon={ClipboardCheck} title="No scorers">
                      Create a scorer to evaluate incoming traces.
                    </ListEmpty>
                  ) : (
                    scoreConfigs.map((scoreConfig: any) => (
                      <label
                        key={scoreConfig.id}
                        className="flex cursor-pointer items-center gap-2 py-1 text-sm text-brand-main-100 hover:text-brand-main-50"
                      >
                        <input
                          type="checkbox"
                          checked={selectedScorers.includes(scoreConfig.id)}
                          onChange={() => toggleScorer(scoreConfig.id)}
                          className="rounded border-brand-main-700"
                        />
                        <span className="min-w-0 flex-1 truncate">{scoreConfig.name}</span>
                        <span className="shrink-0 text-xs text-brand-main-400">
                          {scoreConfig.dataType}
                        </span>
                      </label>
                    ))
                  )}
                </div>
              </EvaluationField>

              <div className="grid grid-cols-2 gap-3">
                <EvaluationField label="Interval (seconds)">
                  <Input
                    type="number"
                    value={intervalSeconds}
                    onChange={(event) => setIntervalSeconds(event.target.value)}
                    placeholder="300"
                    className={evaluationInputClass}
                  />
                </EvaluationField>
                <EvaluationField label="Lookback (seconds)">
                  <Input
                    type="number"
                    value={lookbackSeconds}
                    onChange={(event) => setLookbackSeconds(event.target.value)}
                    placeholder="3600"
                    className={evaluationInputClass}
                  />
                </EvaluationField>
              </div>
              <p className="-mt-2 text-[11px] text-brand-main-400">
                Interval 0 = manual only (run with {'"Run now"'}). Lookback bounds how far back each poll scans.
              </p>

              <EvaluationDisclosure label="Advanced" open={advancedOpen} onOpenChange={setAdvancedOpen}>
                <EvaluationField label="Description">
                  <Textarea
                    placeholder="What does this rule monitor?"
                    value={description}
                    onChange={(event: React.ChangeEvent<HTMLTextAreaElement>) =>
                      setDescription(event.target.value)
                    }
                    rows={3}
                    className={evaluationTextareaClass}
                  />
                </EvaluationField>

                <EvaluationField label="Trace filter (JSON, optional)">
                  <Textarea
                    placeholder='{"environment": "production", "model": "gpt-4o"}'
                    value={filterJson}
                    onChange={(event: React.ChangeEvent<HTMLTextAreaElement>) => {
                      setFilterJson(event.target.value)
                      setFilterError(null)
                    }}
                    rows={4}
                    className={`${evaluationTextareaClass} font-mono`}
                  />
                  {filterError && (
                    <p className="text-[11px] text-danger">{filterError}</p>
                  )}
                  <p className="text-[11px] text-brand-main-400">
                    Restrict which traces are eligible. Leave blank to sample all.
                  </p>
                </EvaluationField>
              </EvaluationDisclosure>
            </SheetBody>
            <SheetFooter className={evaluationSheetFooterClass}>
              <Button
                type="button"
                variant="outline"
                onClick={() => setSheetOpen(false)}
                disabled={createMutation.isPending}
              >
                Cancel
              </Button>
              <Button
                type="submit"
                disabled={createMutation.isPending || !name || selectedScorers.length === 0}
              >
                <Play className="h-4 w-4" />
                {createMutation.isPending ? 'Creating...' : 'Create rule'}
              </Button>
            </SheetFooter>
          </form>
        </SheetContent>
      </Sheet>

      <AlertDialog open={!!deleteTarget} onOpenChange={(open) => !open && setDeleteTarget(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Delete Rule</AlertDialogTitle>
            <AlertDialogDescription>
              Delete "{deleteTarget?.name}"? This action cannot be undone.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleteMutation.isPending}>Cancel</AlertDialogCancel>
            <AlertDialogAction
              onClick={handleDelete}
              variant="destructive"
              disabled={deleteMutation.isPending}
            >
              {deleteMutation.isPending ? 'Deleting...' : 'Delete'}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}
