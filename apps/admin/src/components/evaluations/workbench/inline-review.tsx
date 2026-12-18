import { useLayoutEffect, useRef, useState } from 'react'
import { Link } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { Button, toast } from '@everstack/ui/components'
import { PlanLimitNotice } from '@/components/billing/plan-limit-notice'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { usePermissions } from '@/hooks/auth'
import {
  useAddItemToQueue,
  useAnnotationQueues,
  useCreateQueue,
  useQueueItems,
} from '@/hooks/evaluations/use-annotations'
import { useReviewEditor } from '@/hooks/evaluations/use-review-editor'
import { useScoreConfigs } from '@/hooks/evaluations/use-score-configs'
import { isPlanLimitError } from '@/lib/plan-limit-error'
import { replayMask } from '@/lib/replay-privacy'
import {
  AssignmentMode,
  QueueStatus,
  type AnnotationQueueItem,
} from '@/server/annotations'
import type { ScoreConfig } from '@/server/datasets'
import { Picker, fieldClass } from '../definition-fields'
import { GradeField } from '../review-grades'

type ReviewTarget = { queueId: string; queueItemId: string }
const action = 'h-7 px-2.5 text-xs'
const newQueue = '__new__'

function InlineGrades({
  item,
  configs,
  editable,
  close,
}: {
  item: AnnotationQueueItem
  configs: ScoreConfig[]
  editable: boolean
  close: () => void
}) {
  const { draft, correction, canGrade, update, submit, complete, save } =
    useReviewEditor(item, configs, editable)
  return (
    <>
      {configs.map((config) => (
        <GradeField
          key={config.id}
          config={config}
          draft={draft[config.id]}
          first={false}
          disabled={!canGrade || submit.isPending}
          update={(change) => update(config.id, change)}
        />
      ))}
      <div className="flex flex-wrap items-center gap-2 px-4 py-2">
        {canGrade && configs.length > 0 ? (
          <Button
            size="sm"
            className={action}
            disabled={!complete}
            onClick={() => void save(close)}
          >
            {submit.isPending
              ? 'Saving…'
              : correction
                ? 'Update grade'
                : 'Save grade'}
          </Button>
        ) : (
          <span className="text-brand-main-300">
            {canGrade
              ? 'This queue needs a scorer.'
              : 'This review is read-only.'}
          </span>
        )}
        <Link
          className={QUIET_BUTTON}
          to="/evaluations/annotation-queues/$queueId/annotate"
          params={{ queueId: item.queueId }}
          search={{ item: item.id }}
        >
          Open review
        </Link>
        {submit.error && (
          <p role="alert" className="w-full text-danger">
            {submit.error.message}
          </p>
        )}
      </div>
    </>
  )
}

// Only a deliberate action adds an answer to a queue. Keep automatic team
// assignments in the full Review flow. Existing items retain their assignee.
export function InlineReview({
  answerId,
  scorerIds,
  linked,
  close,
}: {
  answerId: string
  scorerIds: string[]
  linked?: ReviewTarget
  close: () => void
}) {
  const { can } = usePermissions()
  const queues = useAnnotationQueues()
  const scores = useScoreConfigs()
  const add = useAddItemToQueue()
  const create = useCreateQueue()
  const [queueId, setQueueId] = useState('')
  const [selected, setSelected] = useState('')
  const [name, setName] = useState<string>()
  const [created, setCreated] = useState<ReviewTarget>()
  const [error, setError] = useState('')
  const target = created ?? linked
  const item = useQueueItems(target?.queueId ?? '', {
    itemId: target?.queueItemId,
    limit: 1,
  })
  const busy = add.isPending || create.isPending
  const available = (scores.data ?? []).filter((c) => !c.isArchived)
  const ordered = [...available].sort(
    (a, b) =>
      Number(scorerIds.includes(b.id)) - Number(scorerIds.includes(a.id)),
  )
  const byId = new Map(ordered.map((c) => [c.id, c]))
  const active = (queues.data ?? [])
    .filter(
      (q) =>
        q.status === QueueStatus.ACTIVE &&
        q.scoreConfigIds.length > 0 &&
        q.scoreConfigIds.every((id) => byId.has(id)) &&
        (!q.annotators.length || q.assignmentMode === AssignmentMode.MANUAL),
    )
    .sort(
      (a, b) =>
        Number(b.scoreConfigIds.some((id) => scorerIds.includes(id))) -
        Number(a.scoreConfigIds.some((id) => scorerIds.includes(id))),
    )
  const canCreate = can('resource:create')
  const destination =
    queueId ||
    active.find((q) => q.scoreConfigIds.some((id) => scorerIds.includes(id)))
      ?.id ||
    (!active.length && canCreate ? newQueue : '')
  const scorer = byId.get(selected || ordered[0]?.id)
  const creating = destination === newQueue
  const label = name ?? (scorer ? `Playground · ${scorer.name}` : '')
  const queue = queues.data?.find(
    (q) => q.id === (target?.queueId ?? destination),
  )
  const entry = item.data?.items.find(
    (i) => i.id === target?.queueItemId && i.evalRunItemId === answerId,
  )
  const configs =
    queue?.scoreConfigIds.flatMap((id) => byId.get(id) ?? []) ?? []
  async function start() {
    if (busy) return
    setError('')
    let id = destination
    try {
      if (creating && canCreate && scorer) {
        const result = await create.mutateAsync({
          name: label.trim(),
          scoreConfigIds: [scorer.id],
          assignmentMode: AssignmentMode.MANUAL,
          status: QueueStatus.ACTIVE,
        })
        id = result.queue?.id ?? ''
        if (!id) throw new Error('The queue could not be opened.')
        setQueueId(id)
      }
      const result = await add.mutateAsync({
        queueId: id,
        evalRunItemId: answerId,
      })
      if (!result.item?.id)
        throw new Error('Could not open this answer in Review.')
      setCreated({ queueId: id, queueItemId: result.item.id })
    } catch (e) {
      const message = e instanceof Error ? e.message : 'Could not start review.'
      setError(message)
      toast.error(message)
    }
  }
  const failed = [queues, scores, ...(target ? [item] : [])].find(
    (q) => q.isError,
  )
  const loading =
    queues.isPending || scores.isPending || (target && item.isPending)
  const panel = useRef<HTMLElement>(null)
  // The answer list has its own scroll container, especially on phones.
  // Reveal the editor once it has its real height, without scrolling on edits.
  useLayoutEffect(() => {
    if (!loading) panel.current?.scrollIntoView({ block: 'nearest' })
  }, [loading, entry?.id, creating])
  return (
    <section
      ref={panel}
      {...replayMask}
      aria-label="Grade answer"
      className="mt-2 min-w-0 rounded-lg border border-[var(--es-edge-strong)] bg-[var(--es-raised-bg)]"
    >
      <div className="flex items-center justify-between gap-2 border-b border-[var(--es-edge)] py-1 pl-4 pr-2">
        <h3 className="truncate font-medium">
          {target ? queue?.name || 'Review' : 'Grade here'}
        </h3>
        <button
          type="button"
          className={QUIET_BUTTON}
          disabled={busy}
          onClick={close}
        >
          Close
        </button>
      </div>
      {failed ? (
        <button
          type="button"
          className={QUIET_BUTTON}
          onClick={() => void failed.refetch()}
        >
          Retry loading review
        </button>
      ) : loading ? (
        <p className="px-4 py-3">Loading review…</p>
      ) : target ? (
        entry && queue ? (
          <InlineGrades
            key={entry.id + ':' + entry.reviewRevision}
            item={entry}
            configs={configs}
            editable={
              queue.status === QueueStatus.ACTIVE &&
              configs.length === queue.scoreConfigIds.length
            }
            close={close}
          />
        ) : (
          <p className="px-4 py-3">This review is no longer available.</p>
        )
      ) : (
        <div className="space-y-2.5 px-4 py-3">
          {active.length || canCreate ? (
            <>
              <div className="flex flex-wrap items-center gap-2">
                <span>Review queue</span>
                <Picker
                  value={destination}
                  placeholder="Choose a review queue"
                  disabled={busy}
                  options={[
                    ...active.map((q) => ({ id: q.id, label: q.name })),
                    ...(canCreate
                      ? [{ id: newQueue, label: 'New queue' }]
                      : []),
                  ]}
                  onChange={(v) => {
                    setQueueId(v)
                    setError('')
                  }}
                />
              </div>
              {creating ? (
                <>
                  {scorer ? (
                    <div className="flex flex-wrap items-center gap-2">
                      <Picker
                        value={scorer.id}
                        placeholder="Grade against"
                        disabled={busy}
                        onChange={setSelected}
                        options={ordered.map((c) => ({
                          id: c.id,
                          label: c.name,
                        }))}
                      />
                      <ui.Input
                        aria-label="Review queue name"
                        value={label}
                        onChange={(e) => setName(e.target.value)}
                        maxLength={512}
                        className={fieldClass + ' min-w-32 flex-1'}
                        disabled={busy}
                      />
                    </div>
                  ) : (
                    <Link
                      className={QUIET_BUTTON}
                      to="/evaluations/annotation-queues/new"
                      search={{ example: answerId }}
                    >
                      Set up a queue and scorer
                    </Link>
                  )}
                </>
              ) : (
                queue && <p>{configs.map((c) => c.name).join(' · ')}</p>
              )}
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  size="sm"
                  className={action}
                  disabled={
                    busy ||
                    (creating
                      ? !scorer || !label.trim()
                      : !active.some((q) => q.id === destination))
                  }
                  onClick={() => void start()}
                >
                  {busy
                    ? 'Opening…'
                    : creating
                      ? 'Create queue and add answer'
                      : 'Add answer and grade'}
                </Button>
                <span className="text-brand-main-300">
                  This answer will also appear in Review.
                </span>
              </div>
            </>
          ) : (
            <p>No manual review queues are available.</p>
          )}
          {error &&
            (isPlanLimitError(create.error) ? (
              <PlanLimitNotice error={create.error} />
            ) : (
              <p className="text-danger" role="alert">
                {error}
              </p>
            ))}
        </div>
      )}
    </section>
  )
}
