import { RelativeTime } from '@everstack/admin-core'
import { RowMenu, RowMenuItem } from '@/components/layout/shell/row-menu'
import { FeatureGatedError } from '@/components/ee/feature-gated-error'
import { replayMask } from '@/lib/replay-privacy'
import { usePermissions } from '@/hooks/auth'
import { PromptSheet } from '@/components/evaluations/prompt-new-version-sheet'
import { useMemo, useState } from 'react'
import { createFileRoute, Link, useNavigate } from '@tanstack/react-router'
import { z } from 'zod'
import { cn } from '@everstack/utils/functions/cn'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import { useDeletePrompt, usePrompts } from '@/hooks/evaluations/use-prompts'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { Button, toast } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import { NotebookPen, Search as SearchIcon, GitCompare } from 'lucide-react'
import { ui } from '@everstack/ui'
import { useOutcomeDashboard } from '@/hooks/observability/use-outcomes'
import type { Prompt } from '@/server/prompts'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PageViews } from '@/components/layout/shell/page-views'
import { TimeScopePill } from '@/components/layout/shell/time-scope-pill'
import {
  FilterMenu,
  PrimaryAction,
  QUIET_BUTTON,
  ToolbarSearch,
  type FilterDimension,
} from '@/components/layout/shell/toolbar-controls'
import { restorePageMemory, useRememberPage } from '@/lib/page-memory'

const {
  Badge,
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
  SheetBody,
} = ui

const HOUR = 60 * 60 * 1000
const VERDICT_RANGES = [
  { key: '24h', label: 'Last 24 hours', ms: 24 * HOUR },
  { key: '7d', label: 'Last 7 days', ms: 7 * 24 * HOUR },
  { key: '30d', label: 'Last 30 days', ms: 30 * 24 * HOUR },
] as const

type PromptsView = 'prompts' | 'verdicts'

const promptsSearchSchema = z.object({
  view: z.enum(['verdicts']).optional().catch(undefined),
  search: z.string().optional().catch(undefined),
  tag: z.string().optional().catch(undefined),
  range: z.enum(['24h', '7d', '30d', 'custom']).optional().catch(undefined),
  from: z.string().optional().catch(undefined),
  to: z.string().optional().catch(undefined),
})

/** The view and the verdict window are remembered; a search or a tag is a one-off. */
const MEMORY_KEYS = ['view', 'range'] as const

export const Route = createFileRoute('/evaluations/prompts-library')({
  component: EvaluationsPromptsLibraryPage,
  validateSearch: promptsSearchSchema,
  beforeLoad: restorePageMemory(
    'prompts-library',
    MEMORY_KEYS,
    (s) => promptsSearchSchema.safeParse(s).success,
  ),
})

/** The verdict window: a preset, or a custom range when both ends parse. */
function verdictWindow(search: z.infer<typeof promptsSearchSchema>): {
  start: Date
  end: Date
  custom: boolean
} {
  if (search.range === 'custom' && search.from && search.to) {
    const start = new Date(search.from)
    const end = new Date(search.to)
    if (!Number.isNaN(start.getTime()) && !Number.isNaN(end.getTime()))
      return { start, end, custom: true }
  }
  const preset =
    VERDICT_RANGES.find((r) => r.key === search.range) ?? VERDICT_RANGES[2]
  const end = new Date()
  return { start: new Date(end.getTime() - preset.ms), end, custom: false }
}

function EvaluationsPromptsLibraryPage() {
  const gate = useFeatureGate(FeatureKey.PROMPT_MANAGEMENT)

  if (gate.isBlocked) {
    return (
      <FeatureGateBanner
        featureName="Prompt Management"
        description="Version and manage prompt templates for consistent evaluation workflows."
        requiredTier="Pro"
        upgradeUrl={gate.upgradeUrl}
        isCE={gate.isCE}
      />
    )
  }

  return <PromptsLibraryContent />
}

function PromptsLibraryContent() {
  const navigate = useNavigate()
  const search = Route.useSearch()
  const navigatePrompts = Route.useNavigate()
  useRememberPage(
    'prompts-library',
    { view: search.view, range: search.range },
    MEMORY_KEYS,
  )
  const update = (patch: Partial<z.infer<typeof promptsSearchSchema>>) =>
    navigatePrompts({
      search: (prev) => ({ ...prev, ...patch }),
      replace: true,
    })
  const view: PromptsView = search.view ?? 'prompts'
  const { data: prompts, isLoading, error, refetch } = usePrompts()
  const { can } = usePermissions()
  const deleteMutation = useDeletePrompt()

  const [dialogOpen, setDialogOpen] = useState(false)
  const [deleteConfirm, setDeleteConfirm] = useState<{
    id: string
    name: string
  } | null>(null)

  const handleDelete = async (id: string) => {
    try {
      await deleteMutation.mutateAsync(id)
      setDeleteConfirm(null)
      toast.success('Prompt archived')
    } catch {
      toast.error('Could not archive prompt')
    }
  }

  const allPrompts = prompts ?? []
  const query = (search.search ?? '').trim().toLowerCase()
  const shown = useMemo(
    () =>
      allPrompts.filter((p) => {
        if (search.tag && !(p.tags ?? []).includes(search.tag)) return false
        if (!query) return true
        return [p.name, p.description, ...(p.tags ?? [])]
          .filter(Boolean)
          .join(' ')
          .toLowerCase()
          .includes(query)
      }),
    [allPrompts, search.tag, query],
  )

  // Tags are the one dimension prompts carry; offered once any has one.
  const tagCounts = new Map<string, number>()
  for (const p of allPrompts)
    for (const t of p.tags ?? []) tagCounts.set(t, (tagCounts.get(t) ?? 0) + 1)
  const filters: FilterDimension[] =
    view === 'prompts' && (tagCounts.size > 0 || search.tag)
      ? [
          {
            key: 'tag',
            label: 'Tag',
            value: search.tag,
            options: [...tagCounts]
              .sort(([a], [b]) => a.localeCompare(b))
              .map(([value, count]) => ({ value, label: value, count })),
            onChange: (v) => update({ tag: v }),
          },
        ]
      : []

  // A preset window is fixed when picked, not on every render, so the
  // verdict query keeps one key until the scope changes.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const verdictRange = useMemo(
    () => verdictWindow(search),
    [search.range, search.from, search.to],
  )
  const rangeLabel = verdictRange.custom
    ? `${verdictRange.start.toLocaleDateString()} to ${verdictRange.end.toLocaleDateString()}`
    : (VERDICT_RANGES.find((r) => r.key === search.range) ?? VERDICT_RANGES[2])
        .label

  const columns: ColumnConfig<Prompt>[] = [
    {
      id: 'name',
      header: 'Name',
      width: 220,
      minWidth: 140,
      render: (prompt) => (
        <span className="truncate text-sm font-medium text-brand-main-50">
          {prompt.name}
        </span>
      ),
    },
    {
      id: 'description',
      header: 'Description',
      width: 260,
      minWidth: 120,
      render: (prompt) => (
        <span className="truncate text-xs text-brand-main-400">
          {prompt.description || '-'}
        </span>
      ),
    },
    {
      id: 'versions',
      header: 'Versions',
      width: 90,
      minWidth: 70,
      render: (prompt) => (
        <span className="px-1.5 py-0.5 rounded text-[11px] font-medium bg-[var(--es-hover)] text-brand-main-300">
          {prompt.versionCount > 0 ? `v${prompt.latestVersion}` : 'empty'}
        </span>
      ),
    },
    {
      id: 'labels',
      header: 'Labels',
      width: 180,
      minWidth: 100,
      render: (prompt) => {
        const entries = Object.entries(prompt.labels ?? {})
        if (entries.length === 0) {
          return <span className="text-xs text-brand-main-450">-</span>
        }
        return (
          <div className="flex items-center gap-1 overflow-hidden">
            {entries.map(([label, version]) => (
              <Badge
                key={label}
                variant="outline"
                className="text-[10px] border-success-border text-success shrink-0"
              >
                {label} → v{version}
              </Badge>
            ))}
          </div>
        )
      },
    },
    {
      id: 'tags',
      header: 'Tags',
      width: 160,
      minWidth: 90,
      render: (prompt) =>
        prompt.tags?.length ? (
          <div className="flex items-center gap-1 overflow-hidden">
            {prompt.tags.map((tag) => (
              <Badge
                key={tag}
                variant="outline"
                className="text-[10px] border-brand-main-500 text-brand-main-300 shrink-0"
              >
                {tag}
              </Badge>
            ))}
          </div>
        ) : (
          <span className="text-xs text-brand-main-450">-</span>
        ),
    },
    {
      id: 'updatedAt',
      header: 'Updated',
      width: 160,
      minWidth: 140,
      render: (prompt) => (
        <span className="truncate text-xs text-brand-main-100">
          <RelativeTime value={prompt.updatedAt} />
        </span>
      ),
    },
    {
      id: 'actions',
      header: '',
      width: 56,
      minWidth: 56,
      maxWidth: 56,
      resizable: false,
      render: (prompt) => (
        <div className="flex items-center justify-end" data-row-actions>
          {(can('resource:delete') ||
            (can('resource:create') && prompt.latestVersion > 0)) && (
            <RowMenu label="Prompt actions">
              {can('resource:create') && prompt.latestVersion > 0 && (
                <RowMenuItem
                  icon="lucide:flask-conical"
                  label="Evaluate latest version"
                  onSelect={() =>
                    void navigate({
                      to: '/evaluations/new',
                      search: {
                        prompt: prompt.id,
                        promptVersion: prompt.latestVersion,
                      },
                    })
                  }
                />
              )}
              {can('resource:delete') && (
                <RowMenuItem
                  icon="lucide:archive"
                  label="Archive"
                  danger
                  onSelect={() =>
                    setDeleteConfirm({ id: prompt.id, name: prompt.name })
                  }
                />
              )}
            </RowMenu>
          )}
        </div>
      ),
    },
  ]

  return (
    <div className="flex flex-col h-full w-full overflow-hidden">
      <PageToolbar>
        <PageViews<PromptsView>
          label="Prompt views"
          value={view}
          // A search or a tag belongs to the list it narrowed.
          onChange={(value) =>
            update({
              view: value === 'prompts' ? undefined : value,
              search: undefined,
              tag: undefined,
            })
          }
          tabs={[
            { key: 'prompts', label: 'Prompts', count: prompts?.length },
            { key: 'verdicts', label: 'Verdicts' },
          ]}
        />
      </PageToolbar>
      <PageTabsTrailing>
        <div
          className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5"
          {...replayMask}
        >
          {view === 'prompts' ? (
            <>
              {(allPrompts.length > 0 || !!search.search) && (
                <ToolbarSearch
                  compact
                  label="Search prompts"
                  placeholder="Search prompts"
                  value={search.search ?? ''}
                  onChange={(q) => update({ search: q || undefined })}
                />
              )}
              <FilterMenu compact dimensions={filters} />
              {(allPrompts.length > 1 ||
                allPrompts.some((p) => p.versionCount > 1)) && (
                // A side-by-side diff has no room on a phone; the row keeps one line there.
                <Link
                  to="/evaluations/prompts-library/compare"
                  className={cn(QUIET_BUTTON, 'max-md:hidden')}
                >
                  <GitCompare aria-hidden />
                  Compare
                </Link>
              )}
              {can('resource:create') && (
                <PrimaryAction
                  compact
                  label="New prompt"
                  className="h-7"
                  onClick={() => setDialogOpen(true)}
                />
              )}
            </>
          ) : (
            <TimeScopePill
              label={rangeLabel}
              presets={VERDICT_RANGES.map((r) => ({
                key: r.key,
                label: r.label,
              }))}
              active={verdictRange.custom ? 'custom' : (search.range ?? '30d')}
              custom={
                verdictRange.custom
                  ? { start: verdictRange.start, end: verdictRange.end }
                  : null
              }
              onPreset={(key) =>
                update({
                  range: key as (typeof VERDICT_RANGES)[number]['key'],
                  from: undefined,
                  to: undefined,
                })
              }
              onCustom={({ start, end }) =>
                update({
                  range: 'custom',
                  from: start.toISOString(),
                  to: end.toISOString(),
                })
              }
            />
          )}
        </div>
      </PageTabsTrailing>

      {view === 'verdicts' ? (
        <PromptVerdictPanel start={verdictRange.start} end={verdictRange.end} />
      ) : isLoading ? (
        <SkelRows
          count={6}
          label="Loading prompts"
          lead="none"
          lines={1}
          meta
          trail="icon"
          flush
          className="es-rule-b"
        />
      ) : error ? (
        <FeatureGatedError
          featureKey={FeatureKey.PROMPT_MANAGEMENT}
          featureName="Prompts"
          error={error}
          onRetry={refetch}
        />
      ) : allPrompts.length === 0 ? (
        <ListEmpty icon={NotebookPen} title="No prompts yet">
          Create versioned prompt templates here, or save a conversation
          directly from the playground.
        </ListEmpty>
      ) : shown.length === 0 ? (
        <ListEmpty
          icon={SearchIcon}
          title="No prompts match"
          action={
            <Button
              variant="outline"
              onClick={() => update({ search: undefined, tag: undefined })}
            >
              Clear search and filters
            </Button>
          }
        />
      ) : (
        <ResponsiveTable
          columns={columns}
          data={shown}
          enableResizing={true}
          minTableWidth="100%"
          emptyMessage="No prompts found."
          onRowClick={(prompt) =>
            navigate({
              to: '/evaluations/prompts-library/$promptId',
              params: { promptId: prompt.id },
            })
          }
          rowKey={(prompt) => prompt.id}
        />
      )}

      {dialogOpen && can('resource:create') && (
        <PromptSheet
          editor={{ kind: 'create' }}
          onClose={() => setDialogOpen(false)}
          onSaved={(promptId, v) => {
            setDialogOpen(false)
            void navigate({
              to: '/evaluations/prompts-library/$promptId',
              params: { promptId },
              search: { v },
            })
          }}
        />
      )}
      <Sheet
        open={deleteConfirm !== null}
        onOpenChange={(open) => !open && setDeleteConfirm(null)}
      >
        <SheetContent side="right" className="w-full sm:max-w-[440px]">
          <SheetHeader>
            <SheetTitle>Archive prompt</SheetTitle>
          </SheetHeader>
          <SheetBody>
            <SheetDescription className="mt-1 text-[13px] leading-5 text-brand-main-200">
              Archive{' '}
              <strong className="text-brand-main-100">
                {deleteConfirm?.name}
              </strong>
              ? It will leave the library. Existing evaluations keep their saved
              messages and past versions remain available by ID.
            </SheetDescription>
            <div className="flex justify-end gap-3 mt-6 border-t border-brand-main-700/60 pt-4">
              <Button
                variant="outline"
                onClick={() => setDeleteConfirm(null)}
                disabled={deleteMutation.isPending}
              >
                Cancel
              </Button>
              <Button
                variant="destructive"
                className="bg-destructive/60 text-brand-main-100 hover:bg-destructive/90"
                onClick={() => deleteConfirm && handleDelete(deleteConfirm.id)}
                disabled={deleteMutation.isPending}
              >
                {deleteMutation.isPending ? 'Archiving…' : 'Archive'}
              </Button>
            </div>
          </SheetBody>
        </SheetContent>
      </Sheet>
    </div>
  )
}

type PromptVerdictBreakdown = {
  dimension: string
  entries: Array<{
    groupKey: string
    rates?: {
      winRate: number
      failRate: number
      drawRate: number
      noChangeRate: number
      sampleSize: bigint
    }
  }>
}

/** Verdict rates by prompt version and template, over the row's time scope. */
function PromptVerdictPanel({ start, end }: { start: Date; end: Date }) {
  const startIso = start.toISOString()
  const endIso = end.toISOString()
  const filters = useMemo(
    () => ({
      startTime: startIso,
      endTime: endIso,
      groupBy: ['prompt_template_id', 'prompt_version'],
    }),
    [startIso, endIso],
  )
  const { data, isLoading } = useOutcomeDashboard(filters)
  const breakdowns = data?.verdictBreakdowns ?? []

  return (
    <div className="min-h-0 flex-1 overflow-y-auto">
      <p className="px-4 pt-3 pb-1 text-xs text-brand-main-300">
        Win, fail, draw and no-change rates by prompt template and version.
      </p>
      <div className="grid gap-x-8 gap-y-6 px-4 py-3 lg:grid-cols-2">
        <VerdictBreakdownTable
          title="By prompt version"
          breakdown={breakdowns.find(
            (item) => item.dimension === 'prompt_version',
          )}
          isLoading={isLoading}
        />
        <VerdictBreakdownTable
          title="By prompt template"
          breakdown={breakdowns.find(
            (item) => item.dimension === 'prompt_template_id',
          )}
          isLoading={isLoading}
        />
      </div>
    </div>
  )
}

function VerdictBreakdownTable({
  title,
  breakdown,
  isLoading,
}: {
  title: string
  breakdown?: PromptVerdictBreakdown
  isLoading: boolean
}) {
  if (isLoading) {
    return (
      <div className="text-xs text-brand-main-400">Loading verdicts...</div>
    )
  }
  const entries = breakdown?.entries ?? []
  if (entries.length === 0) {
    return (
      <div className="text-xs text-brand-main-400">
        <span className="font-medium text-brand-main-200">{title}:</span> no
        labeled verdicts in this window.
      </div>
    )
  }
  return (
    <div className="overflow-x-auto">
      <div className="mb-2 text-xs font-medium text-brand-main-200">
        {title}
      </div>
      <table className="w-full text-xs">
        <thead>
          <tr className="text-left text-brand-main-400">
            <th className="py-1 pr-3 font-medium">Key</th>
            <th className="py-1 pr-3 text-right font-medium">Win</th>
            <th className="py-1 pr-3 text-right font-medium">Fail</th>
            <th className="py-1 pr-3 text-right font-medium">Draw</th>
            <th className="py-1 pr-3 text-right font-medium">No change</th>
            <th className="py-1 pl-3 text-right font-medium">Sample</th>
          </tr>
        </thead>
        <tbody>
          {entries.map((entry) => (
            <tr
              key={entry.groupKey}
              className="border-t border-brand-main-700/40"
            >
              <td className="py-1.5 pr-3">
                <Badge variant="secondary">{entry.groupKey}</Badge>
              </td>
              <td className="py-1.5 pr-3 text-right text-brand-main-50">
                {formatVerdictRate(entry.rates?.winRate)}
              </td>
              <td className="py-1.5 pr-3 text-right text-brand-main-100">
                {formatVerdictRate(entry.rates?.failRate)}
              </td>
              <td className="py-1.5 pr-3 text-right text-brand-main-100">
                {formatVerdictRate(entry.rates?.drawRate)}
              </td>
              <td className="py-1.5 pr-3 text-right text-brand-main-100">
                {formatVerdictRate(entry.rates?.noChangeRate)}
              </td>
              <td className="py-1.5 pl-3 text-right text-brand-main-400">
                {Number(entry.rates?.sampleSize ?? 0).toLocaleString()}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function formatVerdictRate(value?: number): string {
  return typeof value === 'number' && Number.isFinite(value)
    ? `${(value * 100).toFixed(1)}%`
    : '-'
}
