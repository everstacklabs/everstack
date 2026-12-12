import { ListError } from '@/components/layout/shell/list-error'
import { useMemo, useState } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { z } from 'zod'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import { useDatasets, useCreateDataset } from '@/hooks/evaluations/use-datasets'
import { usePermissions } from '@/hooks/auth'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { Button, toast } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import { formatTimestamp } from '@everstack/utils/functions/index'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import {
  FilterChips,
  FilterMenu,
  PrimaryAction,
  ToolbarSearch,
  type FilterDimension,
} from '@/components/layout/shell/toolbar-controls'
import { ui } from '@everstack/ui'
import {
  EvaluationField,
  evaluationErrorClass,
  evaluationInputClass,
  evaluationSheetBodyClass,
  evaluationSheetContentClass,
  evaluationSheetFooterClass,
  evaluationTextareaClass,
} from '@/components/evaluations/evaluation-form'

const {
  Input,
  Sheet,
  SheetContent,
  SheetFooter,
  SheetHeader,
  SheetTitle,
  SheetBody,
  Textarea,
} = ui

const datasetsSearchSchema = z.object({
  search: z.string().optional().catch(undefined),
  tag: z.string().optional().catch(undefined),
})

export const Route = createFileRoute('/evaluations/datasets')({
  component: DatasetsPage,
  validateSearch: datasetsSearchSchema,
})

function tagsOf(dataset: any): string[] {
  const tags = dataset.metadata?.tags
  return Array.isArray(tags) ? tags.filter((t: unknown): t is string => typeof t === 'string' && t !== '') : []
}

function getItemCount(dataset: any): number {
  return Number(dataset.itemCount ?? 0)
}

function metadataCount(dataset: any): number {
  const metadata = dataset.metadata
  return metadata && typeof metadata === 'object'
    ? Object.keys(metadata).length
    : 0
}

function slugFor(dataset: any): string {
  const metadataSlug = dataset.metadata?.url_slug ?? dataset.metadata?.slug
  if (typeof metadataSlug === 'string' && metadataSlug.trim())
    return metadataSlug
  return String(dataset.name ?? '')
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/(^-|-$)/g, '')
}

function DatasetsPage() {
  const gate = useFeatureGate(FeatureKey.EVALUATIONS)

  if (gate.isBlocked) {
    return (
      <FeatureGateBanner
        featureName="Datasets"
        description="Create and manage evaluation datasets with input/expected output pairs."
        requiredTier="Pro"
        upgradeUrl={gate.upgradeUrl}
        isCE={gate.isCE}
      />
    )
  }

  return <DatasetsPageContent />
}

function DatasetsPageContent() {
  const navigate = useNavigate()
  const search = Route.useSearch()
  const navigateDatasets = Route.useNavigate()
  const update = (patch: Partial<z.infer<typeof datasetsSearchSchema>>) =>
    navigateDatasets({ search: (prev) => ({ ...prev, ...patch }), replace: true })
  const { data: datasets, isLoading, error, refetch } = useDatasets()
  const createMutation = useCreateDataset()
  const { can } = usePermissions()
  const canCreate = can('resource:create')

  const [dialogOpen, setDialogOpen] = useState(false)
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')

  const allDatasets = datasets ?? []
  const query = (search.search ?? '').trim().toLowerCase()
  const filteredDatasets = useMemo(() => {
    return allDatasets.filter((dataset: any) => {
      if (search.tag && !tagsOf(dataset).includes(search.tag)) return false
      if (!query) return true
      const haystack = [
        dataset.name,
        dataset.description,
        dataset.id,
        JSON.stringify(dataset.metadata ?? {}),
      ]
        .filter(Boolean)
        .join(' ')
        .toLowerCase()
      return haystack.includes(query)
    })
  }, [allDatasets, query, search.tag])

  // Tags are the one dimension datasets carry; offered once any has one.
  const tagCounts = new Map<string, number>()
  for (const d of allDatasets) for (const t of tagsOf(d)) tagCounts.set(t, (tagCounts.get(t) ?? 0) + 1)
  const filters: FilterDimension[] =
    tagCounts.size > 0 || search.tag
      ? [
          {
            key: 'tag',
            label: 'Tag',
            value: search.tag,
            options: [...tagCounts].sort(([a], [b]) => a.localeCompare(b)).map(([value, count]) => ({ value, label: value, count })),
            onChange: (v) => update({ tag: v }),
          },
        ]
      : []

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault()
    try {
      const response = (await createMutation.mutateAsync({
        name,
        description: description || undefined,
      })) as { dataset?: { id?: string } }
      setDialogOpen(false)
      setName('')
      setDescription('')
      toast.success('Dataset created successfully')
      if (response.dataset?.id) {
        void navigate({
          to: '/evaluations/datasets/$datasetId',
          params: { datasetId: response.dataset.id },
        })
      }
    } catch {
      toast.error('Failed to create dataset')
    }
  }

  const columns: ColumnConfig<any>[] = [
    {
      id: 'name',
      header: 'Name',
      width: 260,
      minWidth: 220,
      render: (dataset: any) => (
        <span className="truncate text-sm font-medium text-brand-main-50">
          {dataset.name}
        </span>
      ),
    },
    {
      id: 'description',
      header: 'Description',
      width: 300,
      minWidth: 180,
      render: (dataset: any) => (
        <span className="truncate text-xs text-brand-main-400">
          {dataset.description || '-'}
        </span>
      ),
    },
    {
      id: 'updatedAt',
      header: 'Updated',
      width: 180,
      minWidth: 150,
      render: (dataset: any) => (
        <span className="truncate text-xs text-brand-main-100">
          {dataset.updatedAt
            ? formatTimestamp(dataset.updatedAt)
            : dataset.createdAt
              ? formatTimestamp(dataset.createdAt)
              : '-'}
        </span>
      ),
    },
    {
      id: 'itemCount',
      header: 'Examples',
      width: 100,
      minWidth: 80,
      render: (dataset: any) => (
        <span className="font-mono text-xs tabular-nums text-brand-main-100">
          {getItemCount(dataset).toLocaleString()}
        </span>
      ),
    },
    {
      id: 'metadata',
      header: 'Metadata',
      width: 120,
      minWidth: 100,
      render: (dataset: any) => (
        <span className="truncate text-xs text-brand-main-400">
          {metadataCount(dataset) > 0 ? metadataCount(dataset) : '-'}
        </span>
      ),
    },
    {
      id: 'urlSlug',
      header: 'Slug',
      width: 170,
      minWidth: 130,
      render: (dataset: any) => (
        <span className="truncate text-xs text-brand-main-200">
          {slugFor(dataset) || '-'}
        </span>
      ),
    },
    {
      id: 'tags',
      header: 'Tags',
      width: 140,
      minWidth: 100,
      render: (dataset: any) => (
        <span className="truncate text-xs text-brand-main-400">
          {Array.isArray(dataset.metadata?.tags) &&
          dataset.metadata.tags.length > 0
            ? dataset.metadata.tags.join(', ')
            : '-'}
        </span>
      ),
    },
  ]

  return (
    <div className="flex h-full w-full flex-col overflow-hidden">
      {/* One list and no views: its controls sit at the end of the product tabs. */}
      <PageTabsTrailing>
        <div className="flex items-center gap-1 max-md:w-full">
          {(allDatasets.length > 0 || !!search.search) && (
            <ToolbarSearch
              label="Search datasets"
              placeholder="Search datasets"
              value={search.search ?? ''}
              onChange={(q) => update({ search: q || undefined })}
              className="max-md:w-auto max-md:min-w-28 max-md:flex-1"
            />
          )}
          <FilterMenu dimensions={filters} />
          {canCreate && <PrimaryAction label="New dataset" className="h-7" onClick={() => setDialogOpen(true)} />}
        </div>
      </PageTabsTrailing>
      <FilterChips dimensions={filters} className="shrink-0 px-4 py-1.5 es-rule-b" />

      {isLoading ? (
        <SkelRows count={6} label="Loading datasets" lead="none" lines={1} meta flush className="es-rule-b" />
      ) : error ? (
        <ListError title="Couldn't load datasets" error={error} onRetry={refetch} />
      ) : allDatasets.length === 0 ? (
        <ListEmpty
          icon="lucide:database"
          title="No datasets yet"
          action={canCreate ? <Button onClick={() => setDialogOpen(true)}>New dataset</Button> : undefined}
        >
          Collect evaluation inputs, expected outputs and trace examples to run evals against.
        </ListEmpty>
      ) : filteredDatasets.length === 0 ? (
        <ListEmpty
          icon="lucide:search"
          title="No datasets match"
          action={
            <Button variant="outline" onClick={() => update({ search: undefined, tag: undefined })}>
              Clear search and filters
            </Button>
          }
        />
      ) : (
        <ResponsiveTable
          tableId="evaluations-datasets"
          columns={columns}
          data={filteredDatasets}
          enableResizing={true}
          minTableWidth="100%"
          emptyMessage="No datasets match this search."
          onRowClick={(dataset: any) =>
            navigate({
              to: '/evaluations/datasets/$datasetId',
              params: { datasetId: dataset.id },
            })
          }
          rowKey={(dataset: any) => dataset.id}
        />
      )}

      {canCreate && <Sheet open={dialogOpen} onOpenChange={setDialogOpen}>
        <SheetContent
          side="right"
          className={`${evaluationSheetContentClass} sm:max-w-[480px]`}
        >
          <SheetHeader>
            <SheetTitle>Create Dataset</SheetTitle>
          </SheetHeader>

          <form
            onSubmit={handleCreate}
            className="flex min-h-0 flex-1 flex-col"
          >
            <SheetBody className={evaluationSheetBodyClass}>
              {createMutation.error && (
                <div className={evaluationErrorClass}>
                  {(createMutation.error as Error).message}
                </div>
              )}

              <EvaluationField label="Name" htmlFor="dataset-name">
                <Input
                  id="dataset-name"
                  placeholder="Support regression set"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  required
                  className={evaluationInputClass}
                />
              </EvaluationField>
              <EvaluationField
                label="Description"
                htmlFor="dataset-description"
              >
                <Textarea
                  id="dataset-description"
                  placeholder="What behavior should this dataset protect?"
                  value={description}
                  onChange={(e: React.ChangeEvent<HTMLTextAreaElement>) =>
                    setDescription(e.target.value)
                  }
                  rows={3}
                  className={evaluationTextareaClass}
                />
              </EvaluationField>
            </SheetBody>

            <SheetFooter className={evaluationSheetFooterClass}>
              <Button
                type="button"
                variant="outline"
                onClick={() => setDialogOpen(false)}
                disabled={createMutation.isPending}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={createMutation.isPending}>
                {createMutation.isPending ? 'Creating...' : 'Create Dataset'}
              </Button>
            </SheetFooter>
          </form>
        </SheetContent>
      </Sheet>}
    </div>
  )
}
