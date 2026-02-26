import { useState, useMemo } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { useScoreConfigs, useCreateScoreConfig, useDeleteScoreConfig } from '@/hooks/evaluations/use-score-configs'
import { Iconify } from '@everstack/ui/icons'
import { Button, Loader, toast } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { Trash2, Plus } from 'lucide-react'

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

export const Route = createFileRoute('/evaluations/score-configs')({
    component: ScoreConfigsPage,
})

function ScoreConfigsPage() {
    const { data: configs, isLoading } = useScoreConfigs()
    const createMutation = useCreateScoreConfig()
    const deleteMutation = useDeleteScoreConfig()

    const [dialogOpen, setDialogOpen] = useState(false)
    const [deleteConfirmId, setDeleteConfirmId] = useState<string | null>(null)
    const [deleteConfirmName, setDeleteConfirmName] = useState<string>('')
    const [name, setName] = useState('')
    const [dataType, setDataType] = useState('numeric')
    const [description, setDescription] = useState('')
    const [minValue, setMinValue] = useState('')
    const [maxValue, setMaxValue] = useState('')
    const [evalPrompt, setEvalPrompt] = useState('')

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
        }
        return (
            <span className={`inline-flex items-center rounded-md px-2 py-0.5 text-xs font-medium ${map[type?.toLowerCase()] ?? 'bg-brand-main-900/60 text-white/60'}`}>
                {type}
            </span>
        )
    }

    const columns: ColumnConfig<any>[] = useMemo(() => [
        {
            id: 'name',
            header: 'Name',
            width: 200,
            render: (row: any) => (
                <span className="text-white font-medium">{row.name}</span>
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
            render: (row: any) => (
                <span className="text-white/60 truncate">{row.description || '-'}</span>
            ),
        },
        {
            id: 'range',
            header: 'Range',
            width: 120,
            render: (row: any) => (
                <span className="text-white/60">
                    {row.minValue !== undefined && row.maxValue !== undefined
                        ? `${row.minValue} - ${row.maxValue}`
                        : '-'}
                </span>
            ),
        },
    ], [])

}
