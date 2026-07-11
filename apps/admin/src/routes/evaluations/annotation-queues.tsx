import { useState, useMemo } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import {
  useAnnotationQueues,
  useCreateQueue,
  useDeleteQueue,
} from '@/hooks/evaluations/use-annotations'
import { useScoreConfigs } from '@/hooks/evaluations/use-score-configs'
import { Iconify } from '@everstack/ui/icons'
import { Button, Loader, toast } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { Trash2, Plus } from 'lucide-react'
import { formatTimestamp } from '@everstack/utils/functions/index'

const {
  Input,
  Label,
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
  SheetBody,
  Textarea,
} = ui

export const Route = createFileRoute('/evaluations/annotation-queues')({
  component: AnnotationQueuesPage,
})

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

function AnnotationQueuesPageContent() {
  const navigate = useNavigate()
  const { data: queues, isLoading } = useAnnotationQueues()
  const { data: scoreConfigs } = useScoreConfigs()
  const createMutation = useCreateQueue()
  const deleteMutation = useDeleteQueue()

  const [dialogOpen, setDialogOpen] = useState(false)
  const [deleteConfirmId, setDeleteConfirmId] = useState<string | null>(null)
  const [deleteConfirmName, setDeleteConfirmName] = useState<string>('')
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [selectedScoreConfigIds, setSelectedScoreConfigIds] = useState<
    string[]
  >([])

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault()
    try {
      await createMutation.mutateAsync({
        name,
        description: description || undefined,
        scoreConfigIds: selectedScoreConfigIds,
      })
      setDialogOpen(false)
      setName('')
      setDescription('')
      setSelectedScoreConfigIds([])
      toast.success('Annotation queue created')
    } catch {
      toast.error('Failed to create annotation queue')
    }
  }

  const toggleScoreConfig = (id: string) => {
    setSelectedScoreConfigIds((prev) =>
      prev.includes(id) ? prev.filter((s) => s !== id) : [...prev, id],
    )
  }

  const handleDelete = async (id: string) => {
    try {
      await deleteMutation.mutateAsync(id)
      setDeleteConfirmId(null)
      setDeleteConfirmName('')
      toast.success('Annotation queue deleted')
    } catch {
      toast.error('Failed to delete annotation queue')
    }
  }

  const columns: ColumnConfig<any>[] = useMemo(
    () => [
      {
        id: 'name',
        header: 'Name',
        width: 180,
        minWidth: 120,
        render: (row: any) => (
          <span className="truncate font-medium text-brand-secondary-100 text-xs">
            {row.name}
          </span>
        ),
      },
      {
        id: 'description',
        header: 'Description',
        width: 220,
        minWidth: 100,
        render: (row: any) => (
          <span className="truncate text-xs text-brand-main-100">
            {row.description || '-'}
          </span>
        ),
      },
      {
        id: 'scoreConfigs',
        header: 'Score Configs',
        width: 130,
        minWidth: 80,
        render: (row: any) => (
          <span className="text-xs text-brand-main-100">
            {row.scoreConfigIds?.length ?? 0} configs
          </span>
        ),
      },
      {
        id: 'items',
        header: 'Items',
        width: 200,
        render: (row: any) => (
          <div className="flex gap-1.5">
            <span className="shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium bg-amber-500/15 text-amber-300 light:text-amber-700">
              {row.pendingCount ?? 0} pending
            </span>
            <span className="shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium bg-emerald-500/15 text-emerald-300 light:text-emerald-600">
              {row.completedCount ?? 0} done
            </span>
          </div>
        ),
      },
      {
        id: 'created',
        header: 'Created',
        width: 160,
        minWidth: 140,
        render: (row: any) => (
          <span className="truncate text-xs text-brand-main-100">
            {row.createdAt ? formatTimestamp(row.createdAt) : '-'}
          </span>
        ),
      },
    ],
    [],
  )

}
