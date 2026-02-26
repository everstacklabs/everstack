import { useState, useMemo } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useAnnotationQueues, useCreateQueue, useDeleteQueue } from '@/hooks/evaluations/use-annotations'
import { useScoreConfigs } from '@/hooks/evaluations/use-score-configs'
import { Iconify } from '@everstack/ui/icons'
import { Button, Loader, toast } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { Trash2, Plus } from 'lucide-react'

const {
    Input,
    Label,
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
    Textarea,
} = ui

export const Route = createFileRoute('/evaluations/annotation-queues')({
    component: AnnotationQueuesPage,
})

function AnnotationQueuesPage() {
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
    const [selectedScoreConfigIds, setSelectedScoreConfigIds] = useState<string[]>([])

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
        setSelectedScoreConfigIds(prev =>
            prev.includes(id) ? prev.filter(s => s !== id) : [...prev, id]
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

    const columns: ColumnConfig<any>[] = useMemo(() => [
        {
            id: 'name',
            header: 'Name',
            width: 180,
            render: (row: any) => (
                <span className="text-white font-medium">{row.name}</span>
            ),
        },
        {
            id: 'description',
            header: 'Description',
            width: 220,
            render: (row: any) => (
                <span className="text-white/60 truncate">{row.description || '-'}</span>
            ),
        },
        {
            id: 'scoreConfigs',
            header: 'Score Configs',
            width: 130,
            render: (row: any) => (
                <span className="text-white/60">{row.scoreConfigIds?.length ?? 0} configs</span>
            ),
        },
        {
            id: 'items',
            header: 'Items',
            width: 200,
            render: (row: any) => (
                <div className="flex gap-2">
                    <span className="inline-flex items-center rounded-md px-2 py-0.5 text-xs font-medium bg-amber-500/15 text-amber-300">
                        {row.pendingCount ?? 0} pending
                    </span>
                    <span className="inline-flex items-center rounded-md px-2 py-0.5 text-xs font-medium bg-emerald-500/15 text-emerald-300">
                        {row.completedCount ?? 0} done
                    </span>
                </div>
            ),
        },
        {
            id: 'created',
            header: 'Created',
            width: 130,
            render: (row: any) => (
                <span className="text-white/60">
                    {row.createdAt ? new Date(row.createdAt).toLocaleDateString() : '-'}
                </span>
            ),
        },
    ], [])

}
