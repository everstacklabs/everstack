import { useEffect, useState } from 'react'
import { createFileRoute, Link, useNavigate } from '@tanstack/react-router'
import { z } from 'zod'
import { Keyboard } from 'lucide-react'
import { ui } from '@everstack/ui'
import { Button, toast } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import { FeatureKey } from '@/config/features'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { usePermissions, useSession } from '@/hooks/auth'
import {
  useAnnotationQueue,
  useNextReviewItem,
  useQueueItems,
  useSkipReviewItem,
  useSubmitAnnotation,
} from '@/hooks/evaluations/use-annotations'
import { useScoreConfigs } from '@/hooks/evaluations/use-score-configs'
import {
  QueueStatus,
  QueueItemStatus,
  type AnnotationQueue,
  type AnnotationQueueItem,
} from '@/server/annotations'
import type { ScoreConfig } from '@/server/datasets'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import {
  DetailHeading,
  QUIET_BUTTON,
} from '@/components/layout/shell/toolbar-controls'
import { ReviewSource } from '@/components/evaluations/review-source'
import { GradeField } from '@/components/evaluations/review-grades'
import {
  gradeEntry,
  gradeLabel,
  previousGrades,
  shortcuts,
  type GradeBook,
  type GradeDraft,
} from '@/components/evaluations/review'
import { fieldHint } from '@/components/evaluations/definition-fields'
import { replayMask } from '@/lib/replay-privacy'

export const Route = createFileRoute(
  '/evaluations/annotation-queues_/$queueId_/annotate',
)({
  validateSearch: z.object({ item: z.string().optional() }),
  component: ReviewRoute,
})

function ReviewRoute() {
  const gate = useFeatureGate(FeatureKey.EVALUATIONS)
  if (gate.isBlocked)
    return (
      <FeatureGateBanner
        featureName="Review"
        description="Grade examples and traces with your team."
        requiredTier="Pro"
        upgradeUrl={gate.upgradeUrl}
        isCE={gate.isCE}
      />
    )
  return <ReviewPage />
}

function ReviewPage() {
  const { queueId } = Route.useParams()
  const { item: id } = Route.useSearch()
  const queue = useAnnotationQueue(queueId)
  const configs = useScoreConfigs()
  const { can } = usePermissions()
  const editable =
    can('resource:edit') && queue.data?.status === QueueStatus.ACTIVE
  const next = useNextReviewItem(queueId, !id && editable)
  const existing = useQueueItems(id ? queueId : '', { itemId: id, limit: 1 })
  const item = id ? existing.data?.items.find((i) => i.id === id) : next.data
  const query = id ? existing : next
  const loading =
    queue.isPending ||
    configs.isPending ||
    ((!!id || editable) && query.isPending)
  const error = queue.error || configs.error || query.error
  const fields = (queue.data?.scoreConfigIds ?? []).flatMap((scoreId) => {
    const config = configs.data?.find((c) => c.id === scoreId && !c.isArchived)
    return config ? [config] : []
  })
  if (!error && !loading && item && queue.data)
    return (
      <GradeExample
        key={item.id + '-' + item.reviewRevision}
        queue={queue.data}
        item={item}
        configs={fields}
        editable={editable}
        single={!!id}
      />
    )
  const back = (
    <Link
      className={QUIET_BUTTON}
      to="/evaluations/annotation-queues/$queueId"
      params={{ queueId }}
    >
      Back to queue
    </Link>
  )
  return (
    <>
      <PageToolbar>
        <DetailHeading
          backTo={`/evaluations/annotation-queues/${queueId}`}
          backLabel="Queue"
          title={queue.data?.name || 'Review'}
        />
      </PageToolbar>
      {error ? (
        <ListEmpty
          icon="lucide:circle-alert"
          title="Could not load this review"
          action={
            <Button
              variant="outline"
              onClick={() => {
                if (queue.error) void queue.refetch()
                if (configs.error) void configs.refetch()
                if (query.error) void query.refetch()
              }}
            >
              Retry
            </Button>
          }
        >
          {error.message}
        </ListEmpty>
      ) : loading ? (
        <SkelRows count={5} label="Loading example" />
      ) : (
        <ListEmpty
          icon="lucide:list-checks"
          title={
            id
              ? 'Example unavailable'
              : !editable
                ? 'Queue unavailable for grading'
                : 'No more examples assigned to you'
          }
          action={back}
        >
          {id
            ? 'This item may have been removed.'
            : !editable
              ? 'Check your permissions and whether the queue is active.'
              : 'You can revisit completed reviews or add more examples in the queue.'}
        </ListEmpty>
      )}
    </>
  )
}

function GradeExample({
  queue,
  item,
  configs,
  editable,
  single,
}: {
  queue: AnnotationQueue
  item: AnnotationQueueItem
  configs: ScoreConfig[]
  editable: boolean
  single: boolean
}) {
  const { data: session } = useSession()
  const navigate = useNavigate()
  const queueId = queue.id
  const submit = useSubmitAnnotation()
  const skip = useSkipReviewItem()
  const [draft, setDraft] = useState<GradeBook>(() => previousGrades(item))
  const entries = configs.flatMap((c) => gradeEntry(c, draft[c.id]) ?? [])
  const correction = item.status === QueueItemStatus.COMPLETED
  const canGrade =
    editable &&
    (!item.assignedTo || item.assignedTo === session?.user?.user?.id)
  const busy = submit.isPending || skip.isPending
  const complete =
    canGrade && !busy && entries.length === configs.length && configs.length > 0
  const done = queue.itemsCompleted + queue.itemsSkipped
  const total = done + queue.itemsPending + queue.itemsInProgress
  const previous = item.scores.filter(
    (g) => !configs.some((c) => c.id === g.scoreConfigId) || !g.value,
  )
  const update = (id: string, change: GradeDraft) =>
    setDraft((d) => ({ ...d, [id]: { ...d[id], ...change } }))
  const back = () =>
    void navigate({
      to: '/evaluations/annotation-queues/$queueId',
      params: { queueId },
    })
  function save() {
    if (!complete) return
    submit.mutate(
      {
        itemId: item.id,
        scores: entries,
        expectedRevision: item.reviewRevision,
      },
      {
        onSuccess: () => {
          toast.success(correction ? 'Review updated' : 'Review saved')
          if (single) back()
        },
        onError: (err) => toast.error(err.message),
      },
    )
  }
  function skipItem() {
    if (!canGrade || busy || correction) return
    skip.mutate(item.id, {
      onSuccess: () => {
        if (single) back()
      },
      onError: (err) => toast.error(err.message),
    })
  }

  useEffect(() => {
    function handleKey(e: KeyboardEvent) {
      if (
        e.defaultPrevented ||
        e.repeat ||
        busy ||
        !canGrade ||
        e.altKey ||
        document.querySelector('[role="dialog"][data-state="open"]')
      )
        return
      const key = e.key.toLowerCase()
      if ((e.metaKey || e.ctrlKey) && key === 'enter') {
        e.preventDefault()
        save()
        return
      }
      if (
        e.metaKey ||
        e.ctrlKey ||
        (e.target as HTMLElement).closest(
          'textarea,input,select,[contenteditable="true"],[role="menu"]',
        )
      )
        return
      if (
        key === 'enter' &&
        !(e.target as HTMLElement).closest('button,a,summary')
      ) {
        e.preventDefault()
        save()
        return
      }
      if (key === 's' && !correction) {
        e.preventDefault()
        skipItem()
        return
      }
      if (key === 't' && item.traceId) {
        e.preventDefault()
        window.open(
          `/observability/traces?trace=${encodeURIComponent(item.traceId)}`,
          '_blank',
          'noopener,noreferrer',
        )
        return
      }
      const first = configs[0]
      if (!first) return
      const choice = shortcuts(first).find((c) => c.key === key)
      if (choice) {
        e.preventDefault()
        update(first.id, { value: choice.value })
      }
    }
    window.addEventListener('keydown', handleKey)
    return () => window.removeEventListener('keydown', handleKey)
  })
  return (
    <>
      <PageToolbar>
        <div className="min-w-0 flex-1 basis-0">
          <DetailHeading
            backTo={`/evaluations/annotation-queues/${queueId}`}
            backLabel="Queue"
            title={queue.name}
            meta={
              correction
                ? `Review ${item.reviewRevision || 1}`
                : `${done} of ${total} done`
            }
          />
        </div>
        <div className="hidden h-1 w-24 overflow-hidden rounded-full bg-[var(--es-hover)] md:block">
          <div
            className="h-full bg-brand-main-100"
            style={{ width: `${(100 * done) / Math.max(total, 1)}%` }}
          />
        </div>
        {canGrade && (
          <>
            <ui.Popover>
              <ui.PopoverTrigger asChild>
                <button
                  type="button"
                  className={QUIET_BUTTON + ' max-sm:hidden'}
                  aria-label="Keyboard shortcuts"
                >
                  <Keyboard />
                </button>
              </ui.PopoverTrigger>
              <ui.PopoverContent className="es-floating w-72 space-y-2 p-3 text-[13px]">
                <b>Keyboard shortcuts</b>
                <p>Use the keys next to the first grade to select it.</p>
                <p>⌘ / Ctrl + Enter to save</p>
                {!correction && <p>S to skip</p>}
                {item.traceId && <p>T to open the trace</p>}
              </ui.PopoverContent>
            </ui.Popover>
            {!correction && (
              <button
                type="button"
                disabled={busy}
                className={QUIET_BUTTON}
                onClick={skipItem}
              >
                Skip
              </button>
            )}
            <Button size="sm" disabled={!complete} onClick={save}>
              {submit.isPending
                ? 'Saving…'
                : correction
                  ? 'Save correction'
                  : single
                    ? 'Save review'
                    : 'Submit and next'}
            </Button>
          </>
        )}
      </PageToolbar>
      <div
        className="grid min-h-0 min-w-0 flex-1 grid-cols-1 content-start overflow-y-auto scrollbar-macos lg:grid-cols-[minmax(0,1fr)_minmax(20rem,35%)] lg:grid-rows-[minmax(0,1fr)] lg:overflow-hidden"
        {...replayMask}
      >
        <div className="min-h-0 min-w-0 lg:flex lg:flex-col">
          {queue.description && (
            <p className="whitespace-pre-wrap break-words border-b border-[var(--es-edge)] px-4 py-3 text-[13px] text-brand-main-200">
              {queue.description}
            </p>
          )}
          <ReviewSource item={item} />
        </div>
        <aside
          aria-label="Your grades"
          className="min-h-0 min-w-0 border-[var(--es-edge)] scrollbar-macos max-lg:border-t lg:overflow-y-auto lg:border-l"
        >
          {!canGrade && (
            <p
              className={
                fieldHint + ' border-b border-[var(--es-edge)] px-4 py-3'
              }
            >
              Read-only review
            </p>
          )}
          {configs.length !== queue.scoreConfigIds.length && (
            <p className="px-4 pt-4 text-xs text-warning">
              A scorer is unavailable. Update the queue to replace it.
            </p>
          )}
          {configs.length === 0 && (
            <div className="p-4 text-[13px] text-brand-main-200">
              Add a human scorer in queue settings before grading.
            </div>
          )}
          {configs.map((config, i) => (
            <GradeField
              key={config.id}
              first={i === 0}
              config={config}
              draft={draft[config.id]}
              disabled={!canGrade || busy}
              update={(change) => update(config.id, change)}
            />
          ))}
          {previous.length > 0 && (
            <div className="space-y-2 p-4 text-[13px]">
              <h3 className="font-medium text-brand-main-100">Prior grades</h3>
              {previous.map((g) => (
                <p key={g.id}>
                  {g.scorerName || 'Recorded grade'} ·{' '}
                  {gradeLabel(previousGrades(item)[g.scoreConfigId]?.value) ||
                    g.scoreId}
                  {g.reason && ` · ${g.reason}`}
                </p>
              ))}
              {canGrade && (
                <p className={fieldHint}>
                  Saving replaces the previous grades with the current criteria.
                </p>
              )}
            </div>
          )}
          {canGrade && configs.length > 0 && (
            <div
              className={
                fieldHint + ' flex items-center justify-between gap-2 px-4 py-3'
              }
            >
              <span role="status">
                {entries.length} of {configs.length} graded
              </span>
              <Button
                size="sm"
                className="lg:hidden"
                disabled={!complete}
                onClick={save}
              >
                {correction
                  ? 'Save correction'
                  : single
                    ? 'Save review'
                    : 'Submit and next'}
              </Button>
            </div>
          )}
          {(submit.error || skip.error) && (
            <p role="alert" className="px-4 py-2 text-[13px] text-danger">
              {submit.error?.message || skip.error?.message}
            </p>
          )}
        </aside>
      </div>
    </>
  )
}
