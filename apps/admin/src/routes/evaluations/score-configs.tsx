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
import type { ScoreConfig } from '@/server/datasets'
import {
  scorerKind,
  automatic,
  scoreText,
} from '@/components/evaluations/outcomes'
import { Hash, Search as SearchIcon, Pencil, Trash2, Play } from 'lucide-react'
import { usePermissions } from '@/hooks/auth'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PageViews, type PageView } from '@/components/layout/shell/page-views'
import {
  PrimaryAction,
  ToolbarSearch,
} from '@/components/layout/shell/toolbar-controls'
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
  beforeLoad: restorePageMemory(
    'score-configs',
    MEMORY_KEYS,
    (s) => scoreConfigsSearchSchema.safeParse(s).success,
  ),
})

/** The score types, in the order their views are listed. */
const TYPE_LABELS: Record<string, string> = {
  builtin: 'Built-in',
  llm_judge: 'LLM judge',
  code_scorer: 'Code',
  dag: 'Decision graph',
  manual: 'Human review',
}
const TYPE_ORDER = Object.keys(TYPE_LABELS)
function group(row: ScoreConfig) {
  const kind = scorerKind(row)
  return ['python', 'javascript', 'typescript', 'js', 'ts'].includes(kind)
    ? 'code_scorer'
    : kind
}

function ScoreConfigsPage() {
  const gate = useFeatureGate(FeatureKey.EVALUATIONS)

  if (gate.isBlocked) {
    return (
      <FeatureGateBanner
        featureName="Scorers"
        description="Configure scoring criteria for evaluations and annotations."
        requiredTier="Pro"
        upgradeUrl={gate.upgradeUrl}
        isCE={gate.isCE}
      />
    )
  }

  return <ScoreConfigsPageContent />
}

function scorerDefinition(row: ScoreConfig) {
  const kind = group(row)
  if (kind === 'builtin')
    return row.dataType
      .replace(/^builtin_/i, '')
      .replaceAll('_', ' ')
      .toLowerCase()
  if (kind === 'manual') return row.dataType.toLowerCase()
  if (kind === 'code_scorer') return scorerKind(row)
  return row.evalModel || 'Default model'
}

function resultLabel(row: ScoreConfig) {
  const output =
    row.outputType ||
    (group(row) === 'manual' ? row.dataType.toLowerCase() : 'numeric')
  if (output === 'boolean') return 'Pass / fail'
  if (output === 'categorical') {
    const n = Object.keys(row.categories ?? {}).length
    return n ? `${n} labels` : 'Label'
  }
  if (output === 'choice') return `${row.choiceScores.length} choices`
  if (row.minValue !== undefined || row.maxValue !== undefined)
    return `${row.minValue ?? '−∞'} to ${row.maxValue ?? '∞'}`
  return 'Number'
}

function ScoreConfigsPageContent() {
  const navigate = useNavigate()
  const search = Route.useSearch()
  const navigateConfigs = Route.useNavigate()
  useRememberPage('score-configs', { type: search.type }, MEMORY_KEYS)
  const update = (patch: Partial<z.infer<typeof scoreConfigsSearchSchema>>) =>
    navigateConfigs({
      search: (prev) => ({ ...prev, ...patch }),
      replace: true,
    })
  const { can } = usePermissions()
  const canCreate = can('resource:create')
  const { data: configs, isLoading, error, refetch } = useScoreConfigs()
  const deleteMutation = useDeleteScoreConfig()
  const [deleteTarget, setDeleteTarget] = useState<{
    id: string
    name: string
  } | null>(null)

  const allConfigs = configs ?? []
  const typeView = search.type?.startsWith('builtin_')
    ? 'builtin'
    : ['numeric', 'boolean', 'categorical'].includes(search.type ?? '')
      ? 'manual'
      : (search.type ?? 'all')
  const query = (search.search ?? '').trim().toLowerCase()
  const searched = useMemo(
    () =>
      allConfigs.filter((config: ScoreConfig) => {
        if (!query) return true
        return [
          config.name,
          config.description,
          config.dataType,
          config.id,
          scorerDefinition(config),
          ...config.uses.map((u) => u.name),
        ]
          .filter(Boolean)
          .join(' ')
          .toLowerCase()
          .includes(query)
      }),
    [allConfigs, query],
  )
  const filteredConfigs = useMemo(
    () =>
      typeView === 'all'
        ? searched
        : searched.filter((c) => group(c) === typeView),
    [searched, typeView],
  )

  // One view per type the library actually holds, plus the open one.
  const typeCount = (t: string) => searched.filter((c) => group(c) === t).length
  const presentTypes = [...new Set(allConfigs.map(group))]
  if (typeView !== 'all' && !presentTypes.includes(typeView))
    presentTypes.push(typeView)
  // Known types in their order, then any the API adds later, by name.
  const rank = (t: string) =>
    TYPE_ORDER.includes(t) ? TYPE_ORDER.indexOf(t) : TYPE_ORDER.length
  presentTypes.sort((a, b) => rank(a) - rank(b) || a.localeCompare(b))
  const typeTabs: PageView<string>[] = [
    { key: 'all', label: 'All', count: searched.length },
    ...presentTypes.map((t) => ({
      key: t,
      label: TYPE_LABELS[t] ?? t,
      count: typeCount(t),
    })),
  ]
  const newConfig = canCreate
    ? () => void navigate({ to: '/evaluations/score-configs/new' })
    : undefined

  const handleDelete = async () => {
    if (!deleteTarget) return
    try {
      await deleteMutation.mutateAsync(deleteTarget.id)
      toast.success('Scorer deleted')
      setDeleteTarget(null)
    } catch (error) {
      toast.error(
        error instanceof Error ? error.message : 'Could not delete scorer',
      )
    }
  }

  const edit = (row: ScoreConfig) =>
    void navigate({
      to: '/evaluations/score-configs/$configId',
      params: { configId: row.id },
    })
  const columns: ColumnConfig<ScoreConfig>[] = useMemo(
    () => [
      {
        id: 'name',
        header: 'Scorer',
        width: 280,
        minWidth: 180,
        render: (row) => (
          <div className="flex min-w-0 flex-col gap-0.5">
            <span className="truncate text-[13px] font-medium text-brand-main-50">
              {row.name}
            </span>
            {row.description && (
              <span className="truncate text-xs text-brand-main-400">
                {row.description}
              </span>
            )}
          </div>
        ),
      },
      {
        id: 'type',
        header: 'Method',
        width: 195,
        minWidth: 130,
        render: (row) => (
          <span className="truncate text-xs text-brand-main-200">
            {TYPE_LABELS[group(row)] ?? group(row)}{' '}
            <span className="text-brand-main-400">
              · {scorerDefinition(row)}
            </span>
          </span>
        ),
      },
      {
        id: 'output',
        header: 'Result',
        width: 144,
        minWidth: 100,
        render: (row) => (
          <span className="text-xs text-brand-main-200">
            {resultLabel(row)}
          </span>
        ),
      },
      {
        id: 'threshold',
        header: 'Pass at',
        width: 92,
        minWidth: 72,
        render: (row) => (
          <span className="text-xs tabular-nums text-brand-main-300">
            {row.passThreshold === undefined
              ? 'None'
              : `≥ ${scoreText(row.passThreshold)}`}
          </span>
        ),
      },
      {
        id: 'uses',
        header: 'Used by',
        width: 205,
        minWidth: 120,
        render: (row) => (
          <span className="truncate text-xs text-brand-main-300">
            {row.uses[0]?.name ??
              (automatic(row) ? 'No eval or rule' : 'Review')}
            {row.uses.length > 1 ? ` +${row.uses.length - 1}` : ''}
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
            onChange={(value) =>
              update({ type: value === 'all' ? undefined : value })
            }
            tabs={typeTabs}
          />
        </PageToolbar>
      )}
      <PageTabsTrailing>
        <div
          className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5"
          {...replayMask}
        >
          {(allConfigs.length > 0 || !!search.search) && (
            <ToolbarSearch
              compact
              label="Search scorers"
              placeholder="Search scorers"
              value={search.search ?? ''}
              onChange={(q) => update({ search: q || undefined })}
            />
          )}
          {newConfig && (
            <PrimaryAction
              compact
              label="New scorer"
              className="h-7"
              onClick={newConfig}
            />
          )}
        </div>
      </PageTabsTrailing>

      {isLoading ? (
        <SkelRows
          count={6}
          label="Loading scorers"
          lead="none"
          lines={1}
          meta
          trail="icon"
          flush
          className="es-rule-b"
        />
      ) : error ? (
        <FeatureGatedError
          featureKey={FeatureKey.EVALUATIONS}
          featureName="Scorers"
          error={error}
          onRetry={refetch}
        />
      ) : allConfigs.length === 0 ? (
        <ListEmpty icon={Hash} title="No scorers yet">
          Check an answer with a built-in rule, ask a model to judge it, or
          define how reviewers should grade it. You can test a draft before
          saving.
        </ListEmpty>
      ) : filteredConfigs.length === 0 ? (
        <ListEmpty
          icon={SearchIcon}
          title="No scorers match"
          action={
            <Button
              variant="outline"
              onClick={() => update({ search: undefined, type: undefined })}
            >
              Clear search and filters
            </Button>
          }
        />
      ) : (
        <ResponsiveTable
          tableId="evaluations-score-configs"
          columns={columns}
          data={filteredConfigs}
          rowKey={(row: ScoreConfig) => row.id}
          minTableWidth="100%"
          emptyMessage="No scorers match this view."
          onRowClick={edit}
          rowActions={[
            {
              label: 'Use in new eval',
              icon: <Play className="size-4" />,
              hidden: (row) => !canCreate || !automatic(row),
              onClick: (row) =>
                void navigate({
                  to: '/evaluations/new',
                  search: { scorer: row.id },
                }),
            },
            {
              label: can('resource:edit') ? 'Edit and test' : 'View',
              icon: <Pencil className="w-4 h-4" />,
              onClick: (row: ScoreConfig) => {
                void navigate({
                  to: '/evaluations/score-configs/$configId',
                  params: { configId: row.id },
                })
              },
            },
            {
              label: 'Delete',
              hidden: () => !can('resource:delete'),
              disabled: (row) => row.uses.length > 0,
              disabledReason: () =>
                'Remove this scorer from its evaluations and live rules first.',
              icon: <Trash2 className="w-4 h-4" />,
              variant: 'destructive',
              onClick: (row: ScoreConfig) => {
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
            <AlertDialogTitle>Delete scorer</AlertDialogTitle>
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
