import { useState, useMemo } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import {
  useScoreConfigs,
  useCreateScoreConfig,
  useDeleteScoreConfig,
  useBuiltinMetrics,
} from '@/hooks/evaluations/use-score-configs'
import type { BuiltinMetric } from '@/server/datasets'
import { Iconify } from '@everstack/ui/icons'
import { Button, Loader, toast } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { Trash2, Plus, Sparkles } from 'lucide-react'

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
  SheetHeader,
  SheetTitle,
  SheetDescription,
  SheetBody,
  Textarea,
} = ui

export const Route = createFileRoute('/evaluations/score-configs')({
  component: ScoreConfigsPage,
})

function ScoreConfigsPage() {
  const gate = useFeatureGate(FeatureKey.EVALUATIONS)

  if (gate.isBlocked) {
    return (
      <FeatureGateBanner
        featureName="Score Configurations"
        description="Configure scoring criteria for evaluations and annotations."
        requiredTier="Pro"
        upgradeUrl={gate.upgradeUrl}
        isCE={gate.isCE}
      />
    )
  }

  return <ScoreConfigsPageContent />
}

function ScoreConfigsPageContent() {
  const { data: configs, isLoading } = useScoreConfigs()
  const { data: builtinMetrics } = useBuiltinMetrics()
  const createMutation = useCreateScoreConfig()
  const deleteMutation = useDeleteScoreConfig()

  const [dialogOpen, setDialogOpen] = useState(false)
  const [builtinDialogOpen, setBuiltinDialogOpen] = useState(false)
  const [deleteConfirmId, setDeleteConfirmId] = useState<string | null>(null)
  const [deleteConfirmName, setDeleteConfirmName] = useState<string>('')
  const [name, setName] = useState('')
  const [dataType, setDataType] = useState('numeric')
  const [description, setDescription] = useState('')
  const [minValue, setMinValue] = useState('')
  const [maxValue, setMaxValue] = useState('')
  const [evalPrompt, setEvalPrompt] = useState('')
  const [evalModel, setEvalModel] = useState('')
  const [scorerCode, setScorerCode] = useState('')
  const [scorerLanguage, setScorerLanguage] = useState('python')
  const [useSandbox, setUseSandbox] = useState(false)

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault()
    try {
      await createMutation.mutateAsync({
        name,
        dataType,
        description: description || undefined,
        minValue: minValue ? Number(minValue) : undefined,
        maxValue: maxValue ? Number(maxValue) : undefined,
        evalPrompt: evalPrompt || undefined,
        evalModel: evalModel || undefined,
        scorerCode: scorerCode || undefined,
        scorerLanguage: dataType === 'code_scorer' ? scorerLanguage : undefined,
        useSandbox: useSandbox || undefined,
      })
      setDialogOpen(false)
      resetForm()
      toast.success('Score config created')
    } catch {
      toast.error('Failed to create score config')
    }
  }

  const resetForm = () => {
    setName('')
    setDataType('numeric')
    setDescription('')
    setMinValue('')
    setMaxValue('')
    setEvalPrompt('')
    setEvalModel('')
    setScorerCode('')
    setScorerLanguage('python')
    setUseSandbox(false)
  }

  const handleSelectBuiltinMetric = (metric: BuiltinMetric) => {
    setName(metric.name)
    setDataType('llm_judge')
    setDescription(metric.description)
    setMinValue(String(metric.minValue))
    setMaxValue(String(metric.maxValue))
    setEvalPrompt(metric.evalPrompt)
    setEvalModel('')
    setBuiltinDialogOpen(false)
    setDialogOpen(true)
  }

  const categoryBadge = (category: string) => {
    const map: Record<string, string> = {
      rag: 'bg-blue-500/15 text-blue-300 light:text-blue-600',
      safety: 'bg-red-500/15 text-red-300 light:text-red-600',
    }
    return (
      <span
        className={`shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium ${map[category] ?? 'bg-white/10 light:bg-black/10 text-white/45 light:text-black/45'} light:text-black/45`}
      >
        {category}
      </span>
    )
  }

  const handleDelete = async (id: string) => {
    try {
      await deleteMutation.mutateAsync(id)
      setDeleteConfirmId(null)
      setDeleteConfirmName('')
      toast.success('Score config deleted')
    } catch {
      toast.error('Failed to delete score config')
    }
  }

  const dataTypeBadge = (type: string) => {
    const map: Record<string, string> = {
      numeric: 'bg-blue-500/15 text-blue-300 light:text-blue-600',
      boolean: 'bg-emerald-500/15 text-emerald-300 light:text-emerald-600',
      categorical: 'bg-purple-500/15 text-purple-300 light:text-purple-600',
      llm_judge: 'bg-amber-500/15 text-amber-300 light:text-amber-700',
      code_scorer: 'bg-cyan-500/15 text-cyan-300 light:text-cyan-700',
    }
    return (
      <span
        className={`shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium ${map[type?.toLowerCase()] ?? 'bg-white/10 light:bg-black/10 text-white/45 light:text-black/45'} light:text-black/45`}
      >
        {type}
      </span>
    )
  }

  const columns: ColumnConfig<any>[] = useMemo(
    () => [
      {
        id: 'name',
        header: 'Name',
        width: 200,
        minWidth: 140,
        render: (row: any) => (
          <span className="truncate font-medium text-brand-secondary-100 text-xs">
            {row.name}
          </span>
        ),
      },
      {
        id: 'type',
        header: 'Type',
        width: 140,
        render: (row: any) => dataTypeBadge(row.dataType),
      },
      {
        id: 'description',
        header: 'Description',
        width: 300,
        minWidth: 120,
        render: (row: any) => (
          <span className="truncate text-xs text-brand-main-100">
            {row.description || '-'}
          </span>
        ),
      },
      {
        id: 'range',
        header: 'Range',
        width: 120,
        minWidth: 80,
        render: (row: any) => (
          <span className="text-xs text-brand-main-100">
            {row.minValue !== undefined && row.maxValue !== undefined
              ? `${row.minValue} - ${row.maxValue}`
              : '-'}
          </span>
        ),
      },
    ],
    [],
  )

}
