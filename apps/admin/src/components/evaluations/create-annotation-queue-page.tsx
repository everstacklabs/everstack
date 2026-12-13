import { useState } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { Button, toast } from '@everstack/ui/components'
import { Plus } from 'lucide-react'
import {
  useCreateQueue,
  useUpdateQueue,
  useAddItemToQueue,
  usePopulateFromSource,
  type QualitySelection,
} from '@/hooks/evaluations/use-annotations'
import {
  useCreateScoreConfig,
  useScoreConfigs,
} from '@/hooks/evaluations/use-score-configs'
import { usePermissions, useSession, useTeamMembers } from '@/hooks/auth'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import {
  AssignmentMode,
  QueueStatus,
  type AnnotationQueue,
} from '@/server/annotations'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { PlanLimitNotice } from '@/components/billing/plan-limit-notice'
import { isPlanLimitError } from '@/lib/plan-limit-error'
import { replayMask } from '@/lib/replay-privacy'
import {
  Check,
  fieldClass,
  fieldHint,
  fieldRow,
  FormRow,
  Picker,
} from './definition-fields'
import { scorerKind } from './outcomes'
import { gradeKind } from './review'

function NewCriterion({
  onAdd,
  onCancel,
}: {
  onAdd: (id: string) => void
  onCancel: () => void
}) {
  const [name, setName] = useState('')
  const [type, setType] = useState('boolean')
  const [items, setItems] = useState('')
  const [min, setMin] = useState('0')
  const [max, setMax] = useState('5')
  const create = useCreateScoreConfig()
  const labels = items
    .split('\n')
    .map((v) => v.trim())
    .filter(Boolean)
  const canAdd =
    name.trim() &&
    (type !== 'categorical' ||
      (labels.length >= 2 && new Set(labels).size === labels.length)) &&
    (type !== 'numeric' ||
      (min !== '' && max !== '' && Number(max) > Number(min)))
  return (
    <div className="space-y-3 rounded-lg border border-[var(--es-edge)] p-3">
      <div className={fieldRow}>
        <ui.Input
          className={fieldClass + ' min-w-36 flex-1'}
          placeholder="What should reviewers check?"
          aria-label="Criterion name"
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
        <Picker
          value={type}
          onChange={setType}
          options={[
            { id: 'boolean', label: 'Yes or no' },
            { id: 'numeric', label: 'Number' },
            { id: 'categorical', label: 'Category' },
          ]}
          placeholder="Grade type"
        />
      </div>
      {type === 'categorical' && (
        <ui.Textarea
          value={items}
          onChange={(e) => setItems(e.target.value)}
          aria-label="Categories"
          placeholder="Enter at least two labels, one per line"
          className={fieldClass + ' h-auto min-h-20 py-2'}
        />
      )}
      {type === 'numeric' && (
        <div className={fieldRow}>
          <label className={fieldHint}>
            Minimum
            <ui.Input
              className={fieldClass + ' w-28'}
              value={min}
              type="number"
              step="any"
              onChange={(e) => setMin(e.target.value)}
            />
          </label>
          <label className={fieldHint}>
            Maximum
            <ui.Input
              className={fieldClass + ' w-28'}
              value={max}
              type="number"
              step="any"
              onChange={(e) => setMax(e.target.value)}
            />
          </label>
        </div>
      )}
      <div className={fieldRow}>
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={create.isPending || !canAdd}
          onClick={() =>
            create.mutate(
              {
                name: name.trim(),
                scorerType: 'manual',
                outputType: type,
                dataType: type.toUpperCase(),
                categories: type === 'categorical' ? labels : undefined,
                minValue: type === 'numeric' ? Number(min) : undefined,
                maxValue: type === 'numeric' ? Number(max) : undefined,
              },
              {
                onSuccess: (res) => {
                  if (res.scoreConfig?.id) onAdd(res.scoreConfig.id)
                },
                onError: (e) => {
                  if (!isPlanLimitError(e)) toast.error(e.message)
                },
              },
            )
          }
        >
          Save scorer
        </Button>
        <button type="button" className={QUIET_BUTTON} onClick={onCancel}>
          Cancel
        </button>
        <span className={fieldHint}>Saved in Scorers for future reviews.</span>
      </div>
      {isPlanLimitError(create.error) && (
        <PlanLimitNotice error={create.error} />
      )}
    </div>
  )
}

export function CreateAnnotationQueuePage({
  queue,
  onClose,
  exampleId,
  traceId,
  selection,
  scorerId,
}: {
  selection?: QualitySelection
  scorerId?: string
  queue?: AnnotationQueue
  onClose?: () => void
  exampleId?: string
  traceId?: string
}) {
  const navigate = useNavigate()
  const { can } = usePermissions()
  const { data: session } = useSession()
  const self = session?.user?.user?.id
  const teamGate = useFeatureGate(FeatureKey.TEAM_MANAGEMENT)
  const members = useTeamMembers({
    enabled: can('org:manage_members') && !teamGate.isBlocked,
  })
  const [name, setName] = useState(queue?.name ?? '')
  const [description, setDescription] = useState(queue?.description ?? '')
  const [selected, setSelected] = useState(
    queue?.scoreConfigIds ?? (scorerId ? [scorerId] : []),
  )
  const [reviewers, setReviewers] = useState(queue?.annotators ?? [])
  const [mode, setMode] = useState(
    queue?.assignmentMode || AssignmentMode.MANUAL,
  )
  const [newCriterion, setNewCriterion] = useState(false)
  const [status, setStatus] = useState(queue?.status ?? QueueStatus.ACTIVE)
  const create = useCreateQueue()
  const update = useUpdateQueue()
  const add = useAddItemToQueue()
  const batch = usePopulateFromSource()
  const configs = useScoreConfigs()
  const available = (configs.data ?? [])
    .filter(
      (c) =>
        !c.isArchived &&
        (scorerKind(c) === 'manual' ||
          selected.includes(c.id) ||
          !!c.outputType),
    )
    .sort(
      (a, b) =>
        Number(scorerKind(a) !== 'manual') - Number(scorerKind(b) !== 'manual'),
    )
  const missing = selected.filter((id) => !available.some((c) => c.id === id))
  const people = new Map(
    (members.data?.members ?? [])
      .filter((m) => m.user)
      .map((m) => [m.user.id, m.user.name || m.user.email]),
  )
  if (self) people.set(self, 'You')
  for (const id of reviewers) if (!people.has(id)) people.set(id, id)
  const pending =
    create.isPending || update.isPending || add.isPending || batch.isPending
  const canSave =
    can(queue ? 'resource:edit' : 'resource:create') &&
    name.trim() &&
    selected.length &&
    !missing.length &&
    !newCriterion &&
    !pending &&
    !configs.isPending
  const error = update.error ?? create.error
  const toggle = (id: string, checked: boolean) =>
    setSelected((prev) =>
      checked ? [...prev, id] : prev.filter((v) => v !== id),
    )
  async function save() {
    if (!canSave) return
    const params = {
      name: name.trim(),
      description: description.trim(),
      scoreConfigIds: selected,
      status,
      assignmentMode: reviewers.length ? mode : AssignmentMode.MANUAL,
      annotators: reviewers,
    }
    try {
      if (queue) {
        await update.mutateAsync({ ...params, id: queue.id })
        toast.success('Queue settings saved')
        onClose?.()
        return
      }
      const result = await create.mutateAsync(params)
      const id = result.queue?.id
      if (!id) throw new Error('The server did not return the queue.')
      if (selection) {
        try {
          const { addedCount } = await batch.mutateAsync({
            queueId: id,
            maxItems: 1000,
            ...selection,
          })
          toast.success(
            `Queue created with ${addedCount} ${addedCount === 1 ? 'response' : 'responses'}`,
          )
        } catch (error) {
          toast.error(
            `Queue created. ${error instanceof Error ? error.message : 'Could not add responses.'}`,
          )
        }
      } else if (exampleId || traceId) {
        try {
          await add.mutateAsync({
            queueId: id,
            evalRunItemId: exampleId,
            traceId,
          })
          toast.success('Queue created and example added')
        } catch {
          toast.error('Queue created. The example could not be added.')
        }
      } else toast.success('Queue created')
      void navigate({
        to: '/evaluations/annotation-queues/$queueId',
        params: { queueId: id },
      })
    } catch (e) {
      if (!isPlanLimitError(e)) toast.error((e as Error).message)
    }
  }
  return (
    <div
      className="@container min-h-0 flex-1 overflow-y-auto scrollbar-macos"
      {...replayMask}
    >
      <form
        className="mx-auto w-full max-w-4xl pb-8 text-[13px]"
        onSubmit={(e) => {
          e.preventDefault()
          void save()
        }}
      >
        <FormRow title="Queue">
          <ui.Input
            aria-label="Queue name"
            className={fieldClass}
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="Travel support review"
            required
            maxLength={512}
          />
          <ui.Textarea
            aria-label="Instructions"
            className={fieldClass + ' h-auto min-h-20 resize-y py-2'}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            placeholder="What should reviewers pay attention to?"
          />
          {queue && (
            <Picker
              value={String(status)}
              onChange={(v) => setStatus(Number(v))}
              placeholder="Queue status"
              options={[
                { id: String(QueueStatus.ACTIVE), label: 'Active' },
                { id: String(QueueStatus.PAUSED), label: 'Paused' },
                { id: String(QueueStatus.ARCHIVED), label: 'Archived' },
              ]}
            />
          )}
        </FormRow>
        {selection && (
          <FormRow title="Responses">
            <p className={fieldHint}>
              {'comparisonId' in selection
                ? 'Add up to 1,000 of the candidate’s answers that scored worse.'
                : 'Add up to 1,000 flagged answers from this live rule.'}
            </p>
          </FormRow>
        )}
        <FormRow title="Criteria">
          <p className={fieldHint}>
            Choose what people will grade. Use an automatic scorer here to check
            how often people agree with it.
          </p>
          {configs.isPending ? (
            <p className={fieldHint}>Loading scorers…</p>
          ) : configs.isError ? (
            <button
              type="button"
              className={QUIET_BUTTON}
              onClick={() => void configs.refetch()}
            >
              Retry loading scorers
            </button>
          ) : (
            <>
              {available.map((c) => (
                <div
                  key={c.id}
                  className="flex items-start justify-between gap-3"
                >
                  <Check
                    checked={selected.includes(c.id)}
                    onChange={(checked) => toggle(c.id, checked)}
                  >
                    <span className="min-w-0 break-words">
                      {c.name}
                      {scorerKind(c) !== 'manual' && (
                        <span className="ml-2 text-xs text-brand-main-300">
                          Check scorer
                        </span>
                      )}
                    </span>
                  </Check>
                  <span className={fieldHint + ' pt-1 capitalize'}>
                    {gradeKind(c) === 'boolean' ? 'Yes or no' : gradeKind(c)}
                  </span>
                </div>
              ))}
              {missing.length > 0 && (
                <button
                  type="button"
                  className={QUIET_BUTTON}
                  onClick={() =>
                    setSelected(selected.filter((id) => !missing.includes(id)))
                  }
                >
                  Remove {missing.length} unavailable{' '}
                  {missing.length === 1 ? 'scorer' : 'scorers'}
                </button>
              )}
            </>
          )}
          {can('resource:create') &&
            (newCriterion ? (
              <NewCriterion
                onCancel={() => setNewCriterion(false)}
                onAdd={(id) => {
                  toggle(id, true)
                  setNewCriterion(false)
                }}
              />
            ) : (
              <button
                type="button"
                className={QUIET_BUTTON}
                onClick={() => setNewCriterion(true)}
              >
                <Plus />
                New human scorer
              </button>
            ))}
        </FormRow>
        <FormRow title="Reviewers">
          <Check
            checked={!reviewers.length}
            onChange={(checked) =>
              setReviewers(checked ? [] : self ? [self] : [])
            }
            disabled={!self}
          >
            Anyone with review access
          </Check>
          {!!reviewers.length && (
            <>
              <div className="grid gap-x-4 gap-y-1 sm:grid-cols-2">
                {[...people].map(([id, label]) => (
                  <Check
                    key={id}
                    checked={reviewers.includes(id)}
                    disabled={id === self}
                    onChange={(checked) =>
                      setReviewers(
                        checked
                          ? [...reviewers, id]
                          : reviewers.filter((v) => v !== id),
                      )
                    }
                  >
                    <span className="min-w-0 truncate">{label}</span>
                  </Check>
                ))}
              </div>
              <Picker
                value={String(mode)}
                onChange={(v) => setMode(Number(v))}
                placeholder="Assignment method"
                options={[
                  {
                    id: String(AssignmentMode.MANUAL),
                    label: 'Claim next available',
                  },
                  {
                    id: String(AssignmentMode.ROUND_ROBIN),
                    label: 'Round robin',
                  },
                  {
                    id: String(AssignmentMode.RANDOM),
                    label: 'Random assignment',
                  },
                ]}
              />
              <p className={fieldHint}>
                Assignment changes apply to new examples. Unfinished reviews
                from removed members return to the queue.
              </p>
            </>
          )}
        </FormRow>
        {(exampleId || traceId) && (
          <FormRow title="First example">
            <p className={fieldHint}>
              The selected example will be added when you create this queue.
            </p>
          </FormRow>
        )}
        <div className="flex flex-wrap items-center justify-end gap-2 px-4 py-4">
          {error &&
            (isPlanLimitError(error) ? (
              <PlanLimitNotice error={error} />
            ) : (
              <p role="alert" className="mr-auto text-danger">
                {error.message}
              </p>
            ))}
          <button
            type="button"
            className={QUIET_BUTTON}
            disabled={pending}
            onClick={
              onClose ??
              (() => void navigate({ to: '/evaluations/annotation-queues' }))
            }
          >
            Cancel
          </button>
          <Button size="sm" type="submit" disabled={!canSave}>
            {pending ? 'Saving…' : queue ? 'Save changes' : 'Create queue'}
          </Button>
        </div>
      </form>
    </div>
  )
}
