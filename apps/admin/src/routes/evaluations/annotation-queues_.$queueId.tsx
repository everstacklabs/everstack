import { evaluationSheetContentClass } from '@/components/evaluations/evaluation-form'
import { useState } from 'react'
import { createFileRoute, Link } from '@tanstack/react-router'
import {
  ListChecks,
  CircleAlert,
  ArrowRight,
  ChevronLeft,
  ChevronRight,
  ListPlus,
  Settings2,
} from 'lucide-react'
import { RelativeTime } from '@everstack/admin-core'
import { ui } from '@everstack/ui'
import { Button } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import {
  useAnnotationQueue,
  useQueueItems,
} from '@/hooks/evaluations/use-annotations'
import { usePermissions, useSession } from '@/hooks/auth'
import { PopulateQueueSheet } from '@/components/evaluations/populate-queue-sheet'
import { CreateAnnotationQueuePage } from '@/components/evaluations/create-annotation-queue-page'
import { EvaluationsGate } from '@/components/evaluations/overview-controls'
import { gradeLabel, previousGrades } from '@/components/evaluations/review'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageViews } from '@/components/layout/shell/page-views'
import {
  DetailHeading,
  QUIET_BUTTON,
} from '@/components/layout/shell/toolbar-controls'
import {
  QueueStatus,
  QueueItemStatus,
  type AnnotationQueue,
  type AnnotationQueueItem,
} from '@/server/annotations'
import { replayMask } from '@/lib/replay-privacy'

export const Route = createFileRoute(
  '/evaluations/annotation-queues_/$queueId',
)({
  component: () => (
    <EvaluationsGate>
      <QueuePage />
    </EvaluationsGate>
  ),
})
const labels: Record<QueueItemStatus, string> = {
  [QueueItemStatus.UNSPECIFIED]: 'Unknown',
  [QueueItemStatus.PENDING]: 'Pending',
  [QueueItemStatus.IN_PROGRESS]: 'In progress',
  [QueueItemStatus.COMPLETED]: 'Reviewed',
  [QueueItemStatus.SKIPPED]: 'Skipped',
}
const row =
  'grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 gap-y-1 px-4 py-3 @[680px]:grid-cols-[minmax(0,1fr)_7rem_minmax(0,1.3fr)_6rem_1rem] @[960px]:grid-cols-[minmax(0,1fr)_7rem_minmax(0,1.3fr)_9rem_7rem_1rem]'
const text = 'text-xs leading-5 text-brand-main-300'

function QueuePage() {
  const { queueId } = Route.useParams()
  const query = useAnnotationQueue(queueId)
  if (query.data) return <QueueDetail key={queueId} queue={query.data} />
  return (
    <>
      <PageToolbar>
        <DetailHeading
          backTo="/evaluations/annotation-queues"
          backLabel="Review"
          title="Queue"
        />
      </PageToolbar>
      {query.isPending ? (
        <SkelRows count={5} label="Loading queue" />
      ) : (
        <ListEmpty
          icon={ListChecks}
          title="Could not open this queue"
          action={
            <Button variant="outline" onClick={() => void query.refetch()}>
              Try again
            </Button>
          }
        >
          {query.error?.message || 'This queue may have been removed.'}
        </ListEmpty>
      )}
    </>
  )
}

function QueueDetail({ queue }: { queue: AnnotationQueue }) {
  const queueId = queue.id
  const [populate, setPopulate] = useState(false)
  const [edit, setEdit] = useState(false)
  const [page, setPage] = useState(0)
  const [view, setView] = useState('0')
  const { can } = usePermissions()
  const { data: session } = useSession()
  const canEdit = can('resource:edit')
  const active = queue.status === QueueStatus.ACTIVE
  const done = queue.itemsCompleted + queue.itemsSkipped
  const count = done + queue.itemsPending + queue.itemsInProgress
  const limit = 50
  const items = useQueueItems(queueId, {
    limit,
    offset: page * limit,
    status: Number(view) || undefined,
  })
  const rows = items.data?.items ?? []
  const total = items.data?.total ?? 0
  const progress = active
    ? `${done} of ${count} done`
    : queue.status === QueueStatus.ARCHIVED
      ? 'Archived'
      : 'Paused'
  function grades(item: AnnotationQueueItem) {
    if (!item.scores.length)
      return item.status === QueueItemStatus.SKIPPED ? 'Skipped' : ''
    const book = previousGrades(item)
    return item.scores
      .map((s) =>
        [s.scorerName, gradeLabel(book[s.scoreConfigId]?.value) || s.scoreId]
          .filter(Boolean)
          .join(' '),
      )
      .join(' · ')
  }
  return (
    <>
      <PageToolbar>
        <div className="min-w-0 flex-1 basis-0">
          <DetailHeading
            backTo="/evaluations/annotation-queues"
            backLabel="Review"
            title={queue.name}
            meta={progress}
          />
        </div>
        {canEdit && (
          <>
            <button
              className={QUIET_BUTTON}
              aria-label="Queue settings"
              onClick={() => setEdit(true)}
            >
              <Settings2 />
              <span className="max-lg:hidden">Settings</span>
            </button>
            {queue.status !== QueueStatus.ARCHIVED && (
              <button
                className={QUIET_BUTTON}
                aria-label="Add examples"
                onClick={() => setPopulate(true)}
              >
                <ListPlus />
                <span className="max-md:hidden">Add examples</span>
              </button>
            )}
            {active && done < count && (
              <Button size="sm" asChild>
                <Link
                  to="/evaluations/annotation-queues/$queueId/annotate"
                  params={{ queueId }}
                >
                  {queue.itemsInProgress ? 'Continue review' : 'Start review'}
                  <ArrowRight />
                </Link>
              </Button>
            )}
          </>
        )}
      </PageToolbar>
      {queue.description && (
        <div
          className={
            text +
            ' max-h-28 overflow-y-auto whitespace-pre-wrap break-words border-b border-[var(--es-edge)] px-4 py-3'
          }
        >
          {queue.description}
        </div>
      )}
      {count > 0 && (
        <div className="overflow-x-auto border-b border-[var(--es-edge)] px-3 py-1.5 scrollbar-hide">
          <PageViews
            label="Review status"
            value={view}
            onChange={(v) => {
              setView(v)
              setPage(0)
            }}
            tabs={[
              { key: '0', label: 'All', count },
              { key: '1', label: 'Pending', count: queue.itemsPending },
              { key: '2', label: 'In progress', count: queue.itemsInProgress },
              { key: '3', label: 'Reviewed', count: queue.itemsCompleted },
              { key: '4', label: 'Skipped', count: queue.itemsSkipped },
            ]}
          />
        </div>
      )}
      {items.isPending ? (
        <SkelRows count={5} label="Loading examples" />
      ) : items.isError ? (
        <ListEmpty
          icon={CircleAlert}
          title="Could not load examples"
          action={
            <Button variant="outline" onClick={() => void items.refetch()}>
              Retry
            </Button>
          }
        >
          {items.error.message}
        </ListEmpty>
      ) : !rows.length ? (
        <ListEmpty
          icon={ListChecks}
          title={
            count ? 'No examples in this view' : 'No examples to review yet'
          }
          action={
            count ? (
              <button
                className={QUIET_BUTTON}
                onClick={() => {
                  setView('0')
                  setPage(0)
                }}
              >
                Show all
              </button>
            ) : canEdit && active ? (
              <Button variant="outline" onClick={() => setPopulate(true)}>
                Add examples
              </Button>
            ) : undefined
          }
        >
          {!count && 'Send a response from a run, or select traces to grade.'}
        </ListEmpty>
      ) : (
        <div
          className="@container min-h-0 flex-1 overflow-auto scrollbar-macos"
          {...replayMask}
        >
          <div
            className={
              row +
              ' sticky top-0 hidden border-b border-[var(--es-edge)] bg-[var(--es-surface)] text-xs text-brand-main-300 @[680px]:grid'
            }
          >
            <span>Source</span>
            <span>Status</span>
            <span>Grades</span>
            <span className="hidden @[960px]:block">Reviewer</span>
            <span>Updated</span>
            <span />
          </div>
          {rows.map((item) => {
            const actor = item.completedBy || item.assignedTo
            const reference = item.evalRunItemId || item.traceId
            return (
              <Link
                key={item.id}
                to="/evaluations/annotation-queues/$queueId/annotate"
                params={{ queueId }}
                search={{ item: item.id }}
                className={
                  row +
                  ' border-b border-[var(--es-edge)] text-[13px] text-brand-main-100 hover:bg-[var(--es-hover)]'
                }
              >
                <span className="min-w-0 truncate font-medium text-brand-main-50">
                  {item.evalRunItemId ? 'Run example' : 'Trace'}{' '}
                  <span className="ml-1 font-mono text-xs font-normal text-brand-main-300">
                    {reference.slice(0, 12)}
                  </span>
                </span>
                <span
                  className={
                    item.status === QueueItemStatus.IN_PROGRESS
                      ? 'text-xs text-warning'
                      : text
                  }
                >
                  {labels[item.status]}
                </span>
                <span className="min-w-0 truncate text-xs">
                  {grades(item) || <span className={text}>No grades yet</span>}
                </span>
                <span className={text + ' hidden truncate @[960px]:block'}>
                  {actor === session?.user?.user?.id
                    ? 'You'
                    : actor || 'Unassigned'}
                </span>
                <span className={text + ' truncate'}>
                  <RelativeTime value={item.updatedAt} />
                </span>
                <ChevronRight
                  className="hidden text-brand-main-300 @[680px]:block"
                  size={15}
                />
              </Link>
            )
          })}
        </div>
      )}
      {(total > limit || page > 0) && (
        <div
          className={
            text +
            ' flex items-center justify-end gap-2 border-t border-[var(--es-edge)] px-4 py-2'
          }
        >
          {page * limit + 1}–{page * limit + rows.length} of {total}
          <button
            className={QUIET_BUTTON}
            aria-label="Previous page"
            disabled={!page}
            onClick={() => setPage(page - 1)}
          >
            <ChevronLeft />
          </button>
          <button
            className={QUIET_BUTTON}
            aria-label="Next page"
            disabled={(page + 1) * limit >= total}
            onClick={() => setPage(page + 1)}
          >
            <ChevronRight />
          </button>
        </div>
      )}
      {populate && (
        <PopulateQueueSheet
          queueId={queue.id}
          open
          onOpenChange={setPopulate}
        />
      )}
      <ui.Sheet open={edit} onOpenChange={setEdit}>
        <ui.SheetContent
          side="right"
          className={`${evaluationSheetContentClass} sm:max-w-[580px]`}
        >
          <ui.SheetHeader>
            <ui.SheetTitle>Queue settings</ui.SheetTitle>
            <ui.SheetDescription className="sr-only">
              Change the queue's name, scorers and reviewers.
            </ui.SheetDescription>
          </ui.SheetHeader>
          <CreateAnnotationQueuePage
            queue={queue}
            onClose={() => setEdit(false)}
          />
        </ui.SheetContent>
      </ui.Sheet>
    </>
  )
}
