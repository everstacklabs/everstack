import { QueueStatus, type AnnotationQueue } from '@/server/annotations'
import { RelativeTime } from '@everstack/admin-core'
import { FeatureGatedError } from '@/components/ee/feature-gated-error'
import { replayMask } from '@/lib/replay-privacy'
import { useMemo, useState } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { z } from 'zod'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import {
  useAnnotationQueues,
  useDeleteQueue,
} from '@/hooks/evaluations/use-annotations'
import { Button, toast } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { SkelRows } from '@everstack/ui/rows'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { ListChecks, Search as SearchIcon, Trash2 } from 'lucide-react'
import { usePermissions } from '@/hooks/auth'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PageViews } from '@/components/layout/shell/page-views'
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

const QUEUE_VIEWS = ['all', 'pending', 'done', 'paused', 'archived'] as const
type QueueView = (typeof QUEUE_VIEWS)[number]

const queuesSearchSchema = z.object({
  view: z
    .enum(['pending', 'done', 'paused', 'archived'])
    .optional()
    .catch(undefined),
  search: z.string().optional().catch(undefined),
})

/** Only the view is remembered; a search is a one-off. */
const MEMORY_KEYS = ['view'] as const

export const Route = createFileRoute('/evaluations/annotation-queues')({
  component: AnnotationQueuesPage,
  validateSearch: queuesSearchSchema,
  beforeLoad: restorePageMemory(
    'annotation-queues',
    MEMORY_KEYS,
    (s) => queuesSearchSchema.safeParse(s).success,
  ),
})

/**
 * A queue with items still to annotate needs review; one whose items are all
 * annotated is done. A queue with no items yet is neither, so only All lists it.
 */
function queueState(
  queue: AnnotationQueue,
): Exclude<QueueView, 'all'> | 'empty' {
  if (queue.status === QueueStatus.PAUSED) return 'paused'
  if (queue.status === QueueStatus.ARCHIVED) return 'archived'
  if (queue.itemsPending + queue.itemsInProgress > 0) return 'pending'
  return queue.itemsCompleted + queue.itemsSkipped > 0 ? 'done' : 'empty'
}

function AnnotationQueuesPage() {
  const gate = useFeatureGate(FeatureKey.EVALUATIONS)

  if (gate.isBlocked) {
    return (
      <FeatureGateBanner
        featureName="Annotation Queues"
        description="Human review queues for data labeling and quality assurance."
        requiredTier="Pro"
        upgradeUrl={gate.upgradeUrl}
        isCE={gate.isCE}
      />
    )
  }

  return <AnnotationQueuesPageContent />
}

function countLabel(value: number | undefined, label: string) {
  return `${Number(value ?? 0).toLocaleString()} ${label}`
}

function AnnotationQueuesPageContent() {
  const navigate = useNavigate()
  const search = Route.useSearch()
  const navigateQueues = Route.useNavigate()
  useRememberPage('annotation-queues', { view: search.view }, MEMORY_KEYS)
  const update = (patch: Partial<z.infer<typeof queuesSearchSchema>>) =>
    navigateQueues({ search: (prev) => ({ ...prev, ...patch }), replace: true })
  const { can } = usePermissions()
  const canCreate = can('resource:create')
  const { data: queues, isLoading, error, refetch } = useAnnotationQueues()
  const deleteMutation = useDeleteQueue()
  const [deleteTarget, setDeleteTarget] = useState<{
    id: string
    name: string
  } | null>(null)

  const allQueues = queues ?? []
  const view: QueueView = search.view ?? 'all'
  const query = (search.search ?? '').trim().toLowerCase()
  const searched = useMemo(() => {
    if (!query) return allQueues
    return allQueues.filter((queue: AnnotationQueue) =>
      [
        queue.name,
        queue.description,
        queue.id,
        String(queue.itemsPending ?? ''),
        String(queue.itemsCompleted ?? ''),
      ]
        .filter(Boolean)
        .join(' ')
        .toLowerCase()
        .includes(query),
    )
  }, [allQueues, query])
  const filteredQueues =
    view === 'all'
      ? searched
      : searched.filter((q: AnnotationQueue) => queueState(q) === view)
  const viewCount = (v: Exclude<QueueView, 'all'>) =>
    searched.filter((q: AnnotationQueue) => queueState(q) === v).length
  const newQueue = canCreate
    ? () => void navigate({ to: '/evaluations/annotation-queues/new' })
    : undefined

  const handleDelete = async () => {
    if (!deleteTarget) return
    try {
      await deleteMutation.mutateAsync(deleteTarget.id)
      toast.success('Queue deleted')
      setDeleteTarget(null)
    } catch {
      toast.error('Could not delete queue')
    }
  }

  const columns: ColumnConfig<AnnotationQueue>[] = useMemo(
    () => [
      {
        id: 'name',
        header: 'Name',
        width: 240,
        minWidth: 180,
        render: (row: AnnotationQueue) => (
          <span className="truncate text-sm font-medium text-brand-main-50">
            {row.name}
          </span>
        ),
      },
      {
        id: 'description',
        header: 'Description',
        width: 320,
        minWidth: 170,
        render: (row: AnnotationQueue) => (
          <span className="truncate text-xs text-brand-main-400">
            {row.description || '-'}
          </span>
        ),
      },
      {
        id: 'scoreConfigs',
        header: 'Scorers',
        width: 110,
        minWidth: 90,
        render: (row: AnnotationQueue) => (
          <span className="text-xs tabular-nums text-brand-main-200">
            {(row.scoreConfigIds?.length ?? 0).toLocaleString()}
          </span>
        ),
      },
      {
        id: 'items',
        header: 'Items',
        width: 220,
        minWidth: 170,
        render: (row: AnnotationQueue) => (
          <div className="flex gap-1.5">
            <span
              className={`shrink-0 rounded px-1.5 py-0.5 text-[11px] font-medium ${row.itemsPending + row.itemsInProgress > 0 ? 'bg-warning-surface-strong text-warning' : 'bg-[var(--es-hover)] text-brand-main-300'}`}
            >
              {row.status === QueueStatus.ACTIVE
                ? countLabel(
                    row.itemsPending + row.itemsInProgress,
                    'to review',
                  )
                : row.status === QueueStatus.PAUSED
                  ? 'Paused'
                  : 'Archived'}
            </span>
            <span className="shrink-0 rounded px-1.5 py-0.5 text-[11px] font-medium bg-[var(--es-hover)] text-brand-main-300">
              {countLabel(row.itemsCompleted + row.itemsSkipped, 'done')}
            </span>
          </div>
        ),
      },
      {
        id: 'created',
        header: 'Created',
        width: 170,
        minWidth: 140,
        render: (row: AnnotationQueue) => (
          <span className="truncate text-xs text-brand-main-100">
            <RelativeTime value={row.createdAt} />
          </span>
        ),
      },
    ],
    [],
  )

  return (
    <div className="flex h-full w-full flex-col overflow-hidden">
      {allQueues.length > 0 && (
        <PageToolbar>
          <PageViews<QueueView>
            label="Queue views"
            value={view}
            onChange={(value) =>
              update({ view: value === 'all' ? undefined : value })
            }
            tabs={[
              { key: 'all', label: 'All', count: searched.length },
              {
                key: 'pending',
                label: 'To review',
                count: viewCount('pending'),
              },
              { key: 'done', label: 'Done', count: viewCount('done') },
              { key: 'paused', label: 'Paused', count: viewCount('paused') },
              {
                key: 'archived',
                label: 'Archived',
                count: viewCount('archived'),
              },
            ]}
          />
        </PageToolbar>
      )}
      <PageTabsTrailing>
        <div
          className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5"
          {...replayMask}
        >
          {(allQueues.length > 0 || !!search.search) && (
            <ToolbarSearch
              compact
              label="Search annotation queues"
              placeholder="Search queues"
              value={search.search ?? ''}
              onChange={(q) => update({ search: q || undefined })}
            />
          )}
          {newQueue && (
            <PrimaryAction
              compact
              label="New queue"
              className="h-7"
              onClick={newQueue}
            />
          )}
        </div>
      </PageTabsTrailing>

      {isLoading ? (
        <SkelRows
          count={6}
          label="Loading annotation queues"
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
          featureName="Annotation queues"
          error={error}
          onRetry={refetch}
        />
      ) : allQueues.length === 0 ? (
        <ListEmpty icon={ListChecks} title="No review queues yet">
          Create a queue with grading criteria, then add results from an eval or
          a trace.
        </ListEmpty>
      ) : filteredQueues.length === 0 ? (
        <ListEmpty
          icon={SearchIcon}
          title="No queues match"
          action={
            <Button
              variant="outline"
              onClick={() => update({ search: undefined, view: undefined })}
            >
              Clear search and view
            </Button>
          }
        />
      ) : (
        <ResponsiveTable
          tableId="evaluations-annotation-queues"
          columns={columns}
          data={filteredQueues}
          enableResizing={true}
          rowKey={(row: AnnotationQueue) => row.id}
          minTableWidth="100%"
          emptyMessage="No annotation queues match this search."
          onRowClick={(row: AnnotationQueue) =>
            navigate({
              to: '/evaluations/annotation-queues/$queueId',
              params: { queueId: row.id },
            })
          }
          rowActions={[
            {
              label: 'Delete',
              icon: <Trash2 className="w-4 h-4" />,
              variant: 'destructive',
              onClick: (row: AnnotationQueue) => {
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
            <AlertDialogTitle>Delete Annotation Queue</AlertDialogTitle>
            <AlertDialogDescription>
              Delete "{deleteTarget?.name}"? All items in the queue will be
              removed.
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
