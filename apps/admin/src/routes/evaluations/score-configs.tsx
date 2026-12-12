import { FeatureGatedError } from '@/components/ee/feature-gated-error'
import { replayMask } from '@/lib/replay-privacy'
import { useMemo, useState } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { z } from 'zod'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import {
  useDeleteScoreConfig,
  useScoreConfigs,
} from '@/hooks/evaluations/use-score-configs'
import { Button, toast } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { SkelRows } from '@everstack/ui/rows'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { Pencil, Trash2 } from 'lucide-react'
import { usePermissions } from '@/hooks/auth'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PageViews, type PageView } from '@/components/layout/shell/page-views'
import { PrimaryAction, ToolbarSearch } from '@/components/layout/shell/toolbar-controls'
import { restorePageMemory, useRememberPage } from '@/lib/page-memory'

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

const scoreConfigsSearchSchema = z.object({
  type: z.string().optional().catch(undefined),
  search: z.string().optional().catch(undefined),
})

/** Only the type view is remembered; a search is a one-off. */
const MEMORY_KEYS = ['type'] as const

export const Route = createFileRoute('/evaluations/score-configs')({
  component: ScoreConfigsPage,
  validateSearch: scoreConfigsSearchSchema,
  beforeLoad: restorePageMemory('score-configs', MEMORY_KEYS, (s) => scoreConfigsSearchSchema.safeParse(s).success),
})

/** The score types, in the order their views are listed. */
const TYPE_LABELS: Record<string, string> = {
  numeric: 'Numeric',
  boolean: 'Boolean',
  categorical: 'Categorical',
  llm_judge: 'LLM judge',
  code_scorer: 'Code',
}
const TYPE_ORDER = Object.keys(TYPE_LABELS)

function ScoreConfigsPage() {
  const gate = useFeatureGate(FeatureKey.EVALUATIONS)

  if (gate.isBlocked) {
    return (
      <FeatureGateBanner
        featureName="Score Configurations"
        description="Configure scoring criteria for evaluations and annotations."
        requiredTier="Pro"
        upgradeUrl={gate.upgradeUrl}
        isCE={gate.isCE}
      />
    )
  }

  return <ScoreConfigsPageContent />
}

function dataTypeBadge(type: string) {
  const normalized = type?.toLowerCase()
  const map: Record<string, string> = {
    numeric: 'bg-blue-500/15 text-blue-300 light:text-blue-600',
    boolean: 'bg-emerald-500/15 text-emerald-300 light:text-emerald-600',
    categorical: 'bg-fuchsia-500/15 text-fuchsia-300 light:text-fuchsia-700',
    llm_judge: 'bg-warning-surface-strong text-warning',
    code_scorer: 'bg-cyan-500/15 text-cyan-300 light:text-cyan-700',
  }

  return (
    <span
      className={`shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium ${map[normalized] ?? 'bg-[var(--es-hover)] text-brand-main-300'}`}
    >
      {type}
    </span>
  )
}

function rangeLabel(row: any) {
  if (row.minValue !== undefined && row.maxValue !== undefined) {
    return `${row.minValue} - ${row.maxValue}`
  }
  if (row.minValue !== undefined) return `>= ${row.minValue}`
  if (row.maxValue !== undefined) return `<= ${row.maxValue}`
  return '-'
}

function ScoreConfigsPageContent() {
  const navigate = useNavigate()
  const search = Route.useSearch()
  const navigateConfigs = Route.useNavigate()
  useRememberPage('score-configs', { type: search.type }, MEMORY_KEYS)
  const update = (patch: Partial<z.infer<typeof scoreConfigsSearchSchema>>) =>
    navigateConfigs({ search: (prev) => ({ ...prev, ...patch }), replace: true })
  const { can } = usePermissions()
  const canCreate = can('resource:create')
  const { data: configs, isLoading, error, refetch } = useScoreConfigs()
  const deleteMutation = useDeleteScoreConfig()
  const [deleteTarget, setDeleteTarget] = useState<{
    id: string
    name: string
  } | null>(null)

  const allConfigs = configs ?? []
  const typeView = search.type ?? 'all'
  const query = (search.search ?? '').trim().toLowerCase()
  const searched = useMemo(
    () =>
      allConfigs.filter((config: any) => {
        if (!query) return true
      return [config.name, config.description, config.dataType, config.id]
        .filter(Boolean)
        .join(' ')
        .toLowerCase()
        .includes(query)
      }),
    [allConfigs, query],
  )
  const filteredConfigs = useMemo(
    () => (typeView === 'all' ? searched : searched.filter((c: any) => c.dataType?.toLowerCase() === typeView)),
    [searched, typeView],
  )

  // One view per type the library actually holds, plus the open one.
  const typeCount = (t: string) => searched.filter((c: any) => c.dataType?.toLowerCase() === t).length
  const presentTypes = [...new Set(allConfigs.map((c: any) => String(c.dataType ?? '').toLowerCase()).filter(Boolean))]
  if (typeView !== 'all' && !presentTypes.includes(typeView)) presentTypes.push(typeView)
  // Known types in their order, then any the API adds later, by name.
  const rank = (t: string) => (TYPE_ORDER.includes(t) ? TYPE_ORDER.indexOf(t) : TYPE_ORDER.length)
  presentTypes.sort((a, b) => rank(a) - rank(b) || a.localeCompare(b))
  const typeTabs: PageView<string>[] = [
    { key: 'all', label: 'All', count: searched.length },
    ...presentTypes.map((t) => ({ key: t, label: TYPE_LABELS[t] ?? t, count: typeCount(t) })),
  ]
  const newConfig = canCreate ? () => void navigate({ to: '/evaluations/score-configs/new' }) : undefined

  const handleDelete = async () => {
    if (!deleteTarget) return
    try {
      await deleteMutation.mutateAsync(deleteTarget.id)
      toast.success('Score config deleted')
      setDeleteTarget(null)
    } catch {
      toast.error('Failed to delete score config')
    }
  }

  const columns: ColumnConfig<any>[] = useMemo(
    () => [
      {
        id: 'name',
        header: 'Name',
        width: 240,
        minWidth: 180,
        render: (row: any) => (
          <span className="truncate text-sm font-medium text-brand-main-50">
            {row.name}
          </span>
        ),
      },
      {
        id: 'type',
        header: 'Type',
        width: 140,
        minWidth: 110,
        render: (row: any) => dataTypeBadge(row.dataType),
      },
      {
        id: 'description',
        header: 'Description',
        width: 340,
        minWidth: 180,
        render: (row: any) => (
          <span className="truncate text-xs text-brand-main-400">
            {row.description || '-'}
          </span>
        ),
      },
      {
        id: 'range',
        header: 'Range',
        width: 120,
        minWidth: 90,
        render: (row: any) => (
          <span className="font-mono text-xs tabular-nums text-brand-main-200">
            {rangeLabel(row)}
          </span>
        ),
      },
      {
        id: 'runtime',
        header: 'Runtime',
        width: 130,
        minWidth: 110,
        render: (row: any) => (
          <span className="truncate text-xs text-brand-main-400">
            {row.useSandbox ? 'Sandbox' : row.evalModel || '-'}
          </span>
        ),
      },
    ],
    [],
  )

  return (
    <div className="flex h-full w-full flex-col overflow-hidden">
      {allConfigs.length > 0 && (
        <PageToolbar>
          <PageViews<string>
            label="Score types"
            value={typeView}
            onChange={(value) => update({ type: value === 'all' ? undefined : value })}
            tabs={typeTabs}
          />
        </PageToolbar>
      )}
      <PageTabsTrailing>
        <div className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5" {...replayMask}>
          {(allConfigs.length > 0 || !!search.search) && (
            <ToolbarSearch
              compact
              label="Search score configs"
              placeholder="Search configs"
              value={search.search ?? ''}
              onChange={(q) => update({ search: q || undefined })}
            />
          )}
          {newConfig && <PrimaryAction compact label="New score config" className="h-7" onClick={newConfig} />}
        </div>
      </PageTabsTrailing>

      {isLoading ? (
        <SkelRows count={6} label="Loading score configs" lead="none" lines={1} meta trail="icon" flush className="es-rule-b" />
      ) : error ? (
        <FeatureGatedError featureKey={FeatureKey.EVALUATIONS} featureName="Score configs" error={error} onRetry={refetch} />
      ) : allConfigs.length === 0 ? (
        <ListEmpty
          icon="mynaui:hash-hexagon"
          title="No score configs yet"
          action={newConfig ? <Button onClick={newConfig}>New score config</Button> : undefined}
        >
          Start from a built-in metric for quality, safety or RAG checks, or define a numeric, boolean, LLM judge or code
          score of your own.
        </ListEmpty>
      ) : filteredConfigs.length === 0 ? (
        <ListEmpty
          icon="lucide:search"
          title="No score configs match"
          action={
            <Button variant="outline" onClick={() => update({ search: undefined, type: undefined })}>
              Clear search and filters
            </Button>
          }
        />
      ) : (
        <ResponsiveTable
          tableId="evaluations-score-configs"
          columns={columns}
          data={filteredConfigs}
          rowKey={(row: any) => row.id}
          minTableWidth="100%"
          emptyMessage="No score configs match this view."
          rowActions={[
            {
              label: 'Edit',
              icon: <Pencil className="w-4 h-4" />,
              onClick: (row: any) => {
                void navigate({
                  to: '/evaluations/score-configs/$configId',
                  params: { configId: row.id },
                })
              },
            },
            {
              label: 'Delete',
              icon: <Trash2 className="w-4 h-4" />,
              variant: 'destructive',
              onClick: (row: any) => {
                setDeleteTarget({ id: row.id, name: row.name })
              },
            },
          ]}
        />
      )}

      <AlertDialog
        open={!!deleteTarget}
        onOpenChange={(open) => !open && setDeleteTarget(null)}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Delete Score Config</AlertDialogTitle>
            <AlertDialogDescription>
              Delete "{deleteTarget?.name}"? This action cannot be undone.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleteMutation.isPending}>
              Cancel
            </AlertDialogCancel>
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
