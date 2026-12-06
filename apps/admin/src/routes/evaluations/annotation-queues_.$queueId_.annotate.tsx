import { useState, useCallback, useEffect, useRef } from 'react'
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
import { Loader, Button } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { DetailHeading, QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import {
  Clock,
  CheckCircle,
  SkipForward,
  ClipboardList,
  ExternalLink,
  Timer,
  Keyboard,
} from 'lucide-react'

const { Card, CardContent, Input, Label, Textarea } = ui

export const Route = createFileRoute(
  '/evaluations/annotation-queues_/$queueId_/annotate',
)({
  component: AnnotateTrooperPage,
})

function MetricCard({
  icon,
  label,
  value,
}: {
  icon: React.ReactNode
  label: string
  value: React.ReactNode
}) {
  return (
    <Card className="border-brand-main-600 bg-brand-main-900/50 rounded">
      <CardContent>
        <div className="flex items-center justify-between gap-2">
          <div className="flex items-center gap-2 min-w-0">
            <div className="p-1.5 rounded bg-brand-secondary-600/20 border border-brand-secondary-500/30">
              <div className="text-brand-secondary-300">{icon}</div>
            </div>
            <div className="min-w-0">
              <div className="text-xs text-white light:text-brand-main-50 uppercase tracking-wide truncate">
                {label}
              </div>
            </div>
          </div>
          <div className="text-sm font-semibold text-white light:text-brand-main-50">
            {value}
          </div>
        </div>
      </CardContent>
    </Card>
  )
}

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
  const { data: stats } = useQueueStats(queueId)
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

  const totalItems = (stats as any)?.totalItems ?? 0
  const pendingItems = (stats as any)?.pendingItems ?? 0
  const completedItems = (stats as any)?.completedItems ?? 0
  const skippedItems = (stats as any)?.skippedItems ?? 0

}
