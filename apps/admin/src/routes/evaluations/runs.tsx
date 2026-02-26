import { useState } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useEvalRuns, useCreateEvalRun } from '@/hooks/evaluations/use-evals'
import { useDatasets } from '@/hooks/evaluations/use-datasets'
import { useScoreConfigs } from '@/hooks/evaluations/use-score-configs'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { Iconify } from '@everstack/ui/icons'
import { Button, Loader, toast } from '@everstack/ui/components'
import { ui } from '@everstack/ui'

const {
    Input,
    Label,
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
    Textarea,
} = ui

export const Route = createFileRoute('/evaluations/runs')({
    component: EvalRunsPage,
})

function statusBadge(status: string) {
    const statusMap: Record<string, { className: string; label: string }> = {
        pending: { className: 'bg-amber-500/15 text-amber-300', label: 'Pending' },
        running: { className: 'bg-blue-500/15 text-blue-300', label: 'Running' },
        completed: { className: 'bg-emerald-500/15 text-emerald-300', label: 'Completed' },
        failed: { className: 'bg-red-500/15 text-red-300', label: 'Failed' },
        cancelled: { className: 'bg-white/10 text-white/45', label: 'Cancelled' },
    }
    const s = statusMap[status?.toLowerCase()] ?? statusMap.pending
    return (
        <span className={`shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium ${s.className}`}>
            {s.label}
        </span>
    )
}

function EvalRunsPage() {
    const navigate = useNavigate()
    const { data: runs, isLoading } = useEvalRuns()
    const { data: datasets } = useDatasets()
    const { data: scoreConfigs } = useScoreConfigs()
    const createMutation = useCreateEvalRun()

    const [dialogOpen, setDialogOpen] = useState(false)
    const [name, setName] = useState('')
    const [description, setDescription] = useState('')
    const [datasetId, setDatasetId] = useState('')
    const [targetType, setTargetType] = useState('model')
    const [selectedScorers, setSelectedScorers] = useState<string[]>([])

    const handleCreate = async (e: React.FormEvent) => {
        e.preventDefault()
        try {
            await createMutation.mutateAsync({
                name,
                datasetId,
                description: description || undefined,
                evalTargetType: targetType,
                scorerConfigIds: selectedScorers,
            })
            setDialogOpen(false)
            setName('')
            setDescription('')
            setDatasetId('')
            setTargetType('model')
            setSelectedScorers([])
            toast.success('Evaluation run started successfully')
        } catch {
            toast.error('Failed to start evaluation run')
        }
    }

    const toggleScorer = (id: string) => {
        setSelectedScorers(prev =>
            prev.includes(id) ? prev.filter(s => s !== id) : [...prev, id]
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
            width: 110,
            minWidth: 90,
            render: (run: any) => statusBadge(run.status),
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
                    {run.createdAt ? new Date(run.createdAt).toLocaleDateString() : '-'}
                </span>
            ),
        },
    ]

}
