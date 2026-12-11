import { useState, useCallback, useEffect, useRef, type ReactNode } from 'react'
import { createFileRoute, Link, useNavigate } from '@tanstack/react-router'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import {
  useAnnotationQueue,
  useQueueStats,
  useSubmitAnnotation,
} from '@/hooks/evaluations/use-annotations'
import { useScoreConfigs } from '@/hooks/evaluations/use-score-configs'
import { getNextItem, skipItem } from '@/server/annotations'
import { useSession } from '@/hooks/auth'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ui } from '@everstack/ui'
import { Button } from '@everstack/ui/components'
import { SkelBlock, SkelLine } from '@everstack/ui/rows'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { DetailHeading, QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { ExternalLink, Keyboard } from 'lucide-react'

const { Input, Label, Textarea } = ui

export const Route = createFileRoute(
  '/evaluations/annotation-queues_/$queueId_/annotate',
)({
  component: AnnotateTrooperPage,
})

/**
 * The queue's counts in one summary card, a figure per cell. While the
 * stats load only the figures are placeholders; the labels render for real.
 */
function QueueFigures({ figures }: { figures: Array<{ label: string; value?: ReactNode }> }) {
  return (
    <dl className="es-raised grid grid-cols-2 overflow-hidden rounded-[10px] md:grid-cols-5">
      {figures.map((f) => (
        <div key={f.label} className="min-w-0 px-4 py-3 shadow-[inset_-0.5px_-0.5px_0_var(--es-edge)]">
          <dt className="truncate text-xs text-brand-main-400">{f.label}</dt>
          <dd className="mt-1 text-[15px] font-medium tabular-nums text-brand-main-50">
            {f.value === undefined ? <SkelLine className="my-1.5 w-10" /> : f.value}
          </dd>
        </div>
      ))}
    </dl>
  )
}

/** A link in running text: the same quiet dashed underline as the settings pages. */
const TEXT_LINK =
  'inline-flex items-center gap-1 text-brand-main-100 underline decoration-dashed decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50'

function AnnotateTrooperPage() {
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

  return <AnnotateTrooperPageContent />
}

function AnnotateTrooperPageContent() {
  const { queueId } = Route.useParams()
  const navigate = useNavigate()
  const { data: session } = useSession()
  const orgId = session?.user?.organizations?.[0]?.id ?? ''
  const { data: queue } = useAnnotationQueue(queueId)
  const { data: stats, isLoading: statsLoading } = useQueueStats(queueId)
  const { data: scoreConfigs } = useScoreConfigs()
  const submitMutation = useSubmitAnnotation()
  const queryClient = useQueryClient()

  const [scores, setScores] = useState<Record<string, number>>({})
  const [comment, setComment] = useState('')
  const [isSkipping, setIsSkipping] = useState(false)
  const [timeOnItemMs, setTimeOnItemMs] = useState(0)
  const itemStartedAtRef = useRef<number>(Date.now())
  const commentRef = useRef<HTMLTextAreaElement | null>(null)

  // Fetch next item
  const {
    data: nextItemData,
    isLoading: loadingNext,
    refetch: refetchNext,
  } = useQuery({
    queryKey: ['annotation-next-item', orgId, queueId],
    queryFn: async () => {
      const response = await getNextItem({ tenantId: orgId, queueId })
      return response
    },
    enabled: !!orgId && !!queueId,
    refetchOnWindowFocus: false,
    staleTime: 0,
  })

  const currentItem = (nextItemData as any)?.item

  // Reset the time-on-item clock when a new item loads.
  useEffect(() => {
    if (currentItem?.id) {
      itemStartedAtRef.current = Date.now()
      setTimeOnItemMs(0)
    }
  }, [currentItem?.id])

  // Wall-clock tick for the time-on-item indicator. Annotators care
  // about "how long am I spending on this item" more than any absolute
  // SLA; the number shows up in the metric strip.
  useEffect(() => {
    if (!currentItem) return
    const id = setInterval(
      () => setTimeOnItemMs(Date.now() - itemStartedAtRef.current),
      1000,
    )
    return () => clearInterval(id)
  }, [currentItem])

  const handleScoreChange = useCallback((configId: string, value: number) => {
    setScores((prev) => ({ ...prev, [configId]: value }))
  }, [])

  const handleSubmit = async () => {
    if (!currentItem) return
    try {
      await submitMutation.mutateAsync({
        queueId,
        itemId: currentItem.id,
        scores,
        comment: comment || undefined,
      })
      setScores({})
      setComment('')
      await refetchNext()
      queryClient.invalidateQueries({ queryKey: ['annotation-queue-stats'] })
    } catch {
      // Error handled by mutation
    }
  }

  const handleSkip = async () => {
    if (!currentItem) return
    setIsSkipping(true)
    try {
      await skipItem({ tenantId: orgId, queueId, itemId: currentItem.id })
      setScores({})
      setComment('')
      await refetchNext()
      queryClient.invalidateQueries({ queryKey: ['annotation-queue-stats'] })
    } finally {
      setIsSkipping(false)
    }
  }

  // Get the score configs relevant to this queue
  const queueScoreConfigIds = (queue as any)?.scoreConfigIds ?? []
  const relevantConfigs =
    scoreConfigs?.filter((sc: any) => queueScoreConfigIds.includes(sc.id)) ?? []

  // Keyboard shortcuts for high-volume annotators.
  //   Enter / Cmd+Enter   submit
  //   S                   skip
  //   T                   open trace in new tab
  //   1-9                 set first numeric scorer to N/10 (0.1..0.9)
  //                       (Boolean scorers: 1 = Yes, 0 = No)
  //   ?                   toggle help (TODO: surface as overlay)
  //
  // Skipped when the user is typing in the comment textarea.
  useEffect(() => {
    if (!currentItem) return
    const onKey = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null
      const isText =
        target instanceof HTMLTextAreaElement ||
        target instanceof HTMLInputElement
      // Allow Cmd/Ctrl+Enter to submit even from textarea.
      const isSubmitCombo = e.key === 'Enter' && (e.metaKey || e.ctrlKey)

      if (isText && !isSubmitCombo) return

      if (isSubmitCombo) {
        e.preventDefault()
        handleSubmit()
        return
      }
      switch (e.key) {
        case 'Enter':
          e.preventDefault()
          handleSubmit()
          return
        case 's':
        case 'S':
          e.preventDefault()
          handleSkip()
          return
        case 't':
        case 'T':
          if (currentItem?.traceId) {
            e.preventDefault()
            window.open(
              `/observability/traces?trace=${encodeURIComponent(currentItem.traceId)}`,
              '_blank',
            )
          }
          return
      }
      // 0-9: shortcut to set the first scorer's value.
      if (e.key >= '0' && e.key <= '9' && relevantConfigs.length > 0) {
        e.preventDefault()
        const first = relevantConfigs[0] as any
        const n = Number(e.key)
        if (first.dataType === 'boolean') {
          handleScoreChange(first.id, n === 0 ? 0 : 1)
        } else {
          const min = Number(first.minValue ?? 0)
          const max = Number(first.maxValue ?? 1)
          const v = min + ((max - min) * n) / 10
          handleScoreChange(first.id, Number(v.toFixed(3)))
        }
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [currentItem, relevantConfigs]) // eslint-disable-line react-hooks/exhaustive-deps

  const counts = stats as any
  const pendingItems = counts?.pendingItems ?? 0
  const count = (n: number | undefined) => (n ?? (statsLoading ? undefined : 0))?.toLocaleString()

  return (
    <div className="flex flex-col h-full w-full overflow-hidden">
      <PageToolbar>
        <div className="min-w-0 flex-1 basis-0">
          <DetailHeading
            backTo={`/evaluations/annotation-queues/${queueId}`}
            backLabel="Queue"
            title={(queue as any)?.name ?? queueId}
            meta={stats ? `${pendingItems.toLocaleString()} remaining` : undefined}
          />
        </div>
        {/* The shortcuts were a faint line under the stats; the row names them on demand. */}
        <QuietIconButton
          label="Keyboard shortcuts"
          icon={<Keyboard className="size-4" />}
          tooltip={
            <span>
              <kbd className="font-mono">Enter</kbd> submit, <kbd className="font-mono">S</kbd> skip,{' '}
              <kbd className="font-mono">T</kbd> open trace, <kbd className="font-mono">0-9</kbd> set first score
            </span>
          }
        />
      </PageToolbar>
      <div className="flex-shrink-0 p-3 pb-0">
        <QueueFigures
          figures={[
            { label: 'Total', value: count(counts?.totalItems) },
            { label: 'Remaining', value: count(counts?.pendingItems) },
            { label: 'Completed', value: count(counts?.completedItems) },
            { label: 'Skipped', value: count(counts?.skippedItems) },
            { label: 'Time on item', value: currentItem ? `${Math.floor(timeOnItemMs / 1000)}s` : '-' },
          ]}
        />
      </div>

      <div className="flex-1 flex min-h-0 overflow-hidden">
        {/* Left panel: the item under review */}
        <div className="flex-1 overflow-auto p-4">
          {loadingNext ? (
            <div role="status" aria-label="Loading next item" className="space-y-3">
              <SkelLine className="w-64" />
              <SkelBlock className="min-h-[300px] rounded-[10px]" />
            </div>
          ) : !currentItem ? (
            <ListEmpty
              icon="heroicons:check-circle"
              title="All items annotated"
              action={
                <Button
                  variant="outline"
                  onClick={() =>
                    navigate({
                      to: '/evaluations/annotation-queues/$queueId',
                      params: { queueId },
                    })
                  }
                >
                  Back to queue
                </Button>
              }
            >
              There are no more pending items in this queue.
            </ListEmpty>
          ) : (
            <div className="space-y-3">
              <div className="flex items-center gap-4 text-xs">
                <div className="flex items-center gap-1.5">
                  <span className="text-brand-main-400">
                    Trace ID
                  </span>
                  <Link
                    to="/observability/traces"
                    search={{ trace: currentItem.traceId } as any}
                    target="_blank"
                    className={`${TEXT_LINK} font-mono`}
                  >
                    {currentItem.traceId}
                    <ExternalLink className="h-3 w-3" />
                  </Link>
                </div>
                {currentItem.observationId && (
                  <div className="flex items-center gap-1.5">
                    <span className="text-brand-main-400">
                      Observation
                    </span>
                    <span className="font-mono text-brand-main-50">
                      {currentItem.observationId}
                    </span>
                  </div>
                )}
              </div>

              <div className="es-raised min-h-[300px] rounded-[10px] p-4">
                <p className="text-sm text-brand-main-400">
                  Trace viewer will be integrated here. The trace data for{' '}
                  {currentItem.traceId} would be displayed, showing the full
                  request/response, model used, and any observations.
                </p>
                {currentItem.metadata && (
                  <pre className="mt-4 overflow-auto font-mono text-xs text-brand-main-300">
                    {JSON.stringify(currentItem.metadata, null, 2)}
                  </pre>
                )}
              </div>
            </div>
          )}
        </div>

        {/* Right panel: Score form */}
        <div className="w-[380px] overflow-auto border-l border-[var(--es-edge)] p-4">
          {currentItem && (
            <div className="space-y-5">
              <h3 className="text-[13px] font-medium text-brand-main-200">
                Scores
              </h3>

              {relevantConfigs.length === 0 ? (
                <p className="text-sm text-brand-main-400">
                  No score configs assigned to this queue.
                </p>
              ) : (
                relevantConfigs.map((config: any) => (
                  <div key={config.id} className="space-y-2">
                    <Label className="text-brand-main-100">{config.name}</Label>
                    {config.description && (
                      <p className="text-xs text-brand-main-400">
                        {config.description}
                      </p>
                    )}

                    {config.dataType === 'boolean' ? (
                      <div className="flex gap-2">
                        <Button
                          type="button"
                          variant={
                            scores[config.id] === 1 ? 'default' : 'outline'
                          }
                          aria-pressed={scores[config.id] === 1}
                          onClick={() => handleScoreChange(config.id, 1)}
                        >
                          Yes
                        </Button>
                        <Button
                          type="button"
                          variant={
                            scores[config.id] === 0 ? 'default' : 'outline'
                          }
                          aria-pressed={scores[config.id] === 0}
                          onClick={() => handleScoreChange(config.id, 0)}
                        >
                          No
                        </Button>
                      </div>
                    ) : (
                      <Input
                        type="number"
                        min={config.minValue ?? 0}
                        max={config.maxValue ?? 1}
                        step={0.1}
                        value={scores[config.id] ?? ''}
                        onChange={(e) =>
                          handleScoreChange(config.id, Number(e.target.value))
                        }
                        placeholder={`${config.minValue ?? 0} - ${config.maxValue ?? 1}`}
                        className="w-full"
                      />
                    )}
                  </div>
                ))
              )}

              <div className="space-y-2">
                <Label className="text-brand-main-100">
                  Comment (optional)
                </Label>
                <Textarea
                  ref={commentRef}
                  value={comment}
                  onChange={(e: React.ChangeEvent<HTMLTextAreaElement>) =>
                    setComment(e.target.value)
                  }
                  rows={3}
                  placeholder="Any additional notes... (Cmd+Enter to submit)"
                />
              </div>

              <div className="flex gap-2 pt-2">
                <Button
                  variant="outline"
                  className="flex-1"
                  onClick={handleSkip}
                  disabled={isSkipping}
                >
                  {isSkipping ? 'Skipping...' : 'Skip'}
                </Button>
                <Button
                  className="flex-1"
                  onClick={handleSubmit}
                  disabled={submitMutation.isPending}
                >
                  {submitMutation.isPending ? 'Submitting...' : 'Submit'}
                </Button>
              </div>

              {submitMutation.error && (
                <div className="rounded-lg border border-danger-border bg-danger-surface p-3 text-sm text-danger">
                  {(submitMutation.error as Error).message}
                </div>
              )}
            </div>
          )}
        </div>
      </div>
    </div>
  )
}
