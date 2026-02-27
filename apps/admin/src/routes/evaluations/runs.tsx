import { useState } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useEvalRuns, useCreateEvalRun, useDeleteEvalRun } from '@/hooks/evaluations/use-evals'
import { useDatasets } from '@/hooks/evaluations/use-datasets'
import { useScoreConfigs } from '@/hooks/evaluations/use-score-configs'
import { useGatewayModels } from '@/hooks/deployments/use-gateway-models'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { Iconify } from '@everstack/ui/icons'
import { Button, Loader, toast } from '@everstack/ui/components'
import { formatTimestamp } from '@everstack/utils/functions/index'
import { Activity, CheckCircle, XCircle, Clock, Check, X, Trash2 } from 'lucide-react'
import { ui } from '@everstack/ui'

const {
  Input,
  Label,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
  SheetBody,
  Textarea,
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} = ui

export const Route = createFileRoute('/evaluations/runs')({
  component: EvalRunsPage,
})

function StatusIcon({ status }: { status?: string }) {
  const s = status?.toLowerCase()
  if (s === 'completed')
    return <Check className="h-4 w-4 text-emerald-400" />
  if (s === 'running')
    return <Activity className="h-4 w-4 text-blue-400 animate-pulse" />
  if (s === 'failed') return <X className="h-4 w-4 text-red-400" />
  if (s === 'cancelled') return <X className="h-4 w-4 text-white/40" />
  return <Clock className="h-4 w-4 text-yellow-400" />
}

function EvalRunsPage() {
  const navigate = useNavigate()
  const { data: runs, isLoading } = useEvalRuns()
  const { data: datasets } = useDatasets()
  const { data: scoreConfigs } = useScoreConfigs()
  const { data: gatewayModels } = useGatewayModels()
  const createMutation = useCreateEvalRun()
  const deleteMutation = useDeleteEvalRun()

  const [dialogOpen, setDialogOpen] = useState(false)
  const [deleteTarget, setDeleteTarget] = useState<{ id: string; name: string } | null>(null)
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [datasetId, setDatasetId] = useState('')
  const [targetType, setTargetType] = useState('model')
  const [modelId, setModelId] = useState('')
  const [selectedScorers, setSelectedScorers] = useState<string[]>([])
  const [retrievalEnabled, setRetrievalEnabled] = useState(false)
  const [retrievalCollections, setRetrievalCollections] = useState('')
  const [retrievalTopK, setRetrievalTopK] = useState('5')
  const [retrievalIncludeTrace, setRetrievalIncludeTrace] = useState(true)

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault()
    try {
      const evalConfig: Record<string, any> = {}
      if (retrievalEnabled) {
        evalConfig.retrieval = {
          enabled: true,
          vector_collections: retrievalCollections
            ? retrievalCollections.split(',').map((s) => s.trim()).filter(Boolean)
            : [],
          top_k: Number(retrievalTopK) || 5,
          include_trace_context: retrievalIncludeTrace,
        }
      }

      await createMutation.mutateAsync({
        name,
        datasetId,
        description: description || undefined,
        evalTargetType: targetType,
        evalTargetId: targetType === 'model' ? modelId || undefined : undefined,
        scorerConfigIds: selectedScorers,
        evalConfig: Object.keys(evalConfig).length > 0 ? evalConfig : undefined,
      })
      setDialogOpen(false)
      setName('')
      setDescription('')
      setDatasetId('')
      setTargetType('model')
      setModelId('')
      setSelectedScorers([])
      setRetrievalEnabled(false)
      setRetrievalCollections('')
      setRetrievalTopK('5')
      setRetrievalIncludeTrace(true)
      toast.success('Evaluation run started successfully')
    } catch {
      toast.error('Failed to start evaluation run')
    }
  }

  const handleDelete = async () => {
    if (!deleteTarget) return
    try {
      await deleteMutation.mutateAsync(deleteTarget.id)
      toast.success('Evaluation run deleted')
    } catch {
      toast.error('Failed to delete evaluation run')
    } finally {
      setDeleteTarget(null)
    }
  }

  const toggleScorer = (id: string) => {
    setSelectedScorers((prev) =>
      prev.includes(id) ? prev.filter((s) => s !== id) : [...prev, id],
    )
  }

  const columns: ColumnConfig<any>[] = [
    {
      id: 'name',
      header: 'Name',
      width: 220,
      minWidth: 140,
      render: (run: any) => (
        <span className="truncate font-medium text-brand-secondary-100 text-xs">
          {run.name}
        </span>
      ),
    },
    {
      id: 'status',
      header: 'Status',
      width: 60,
      minWidth: 50,
      render: (run: any) => <StatusIcon status={run.status} />,
    },
    {
      id: 'dataset',
      header: 'Dataset',
      width: 180,
      minWidth: 120,
      render: (run: any) => (
        <span className="truncate text-xs text-brand-main-100">
          {run.datasetName ?? run.datasetId}
        </span>
      ),
    },
    {
      id: 'target',
      header: 'Target',
      width: 120,
      minWidth: 80,
      render: (run: any) => (
        <span className="truncate text-xs text-brand-main-100 capitalize">
          {run.evalTargetType}
        </span>
      ),
    },
    {
      id: 'progress',
      header: 'Progress',
      width: 120,
      minWidth: 80,
      render: (run: any) => (
        <span className="text-xs text-brand-main-100 font-mono">
          {run.completedItems ?? 0}/{run.totalItems ?? 0}
        </span>
      ),
    },
    {
      id: 'createdAt',
      header: 'Created',
      width: 160,
      minWidth: 140,
      render: (run: any) => (
        <span className="truncate text-xs text-brand-main-100">
          {run.createdAt ? formatTimestamp(run.createdAt) : '-'}
        </span>
      ),
    },
  ]

}
