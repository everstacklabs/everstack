import { useState } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import {
    useDatasets,
    useCreateDataset,
    useDeleteDataset,
} from '@/hooks/evaluations/use-datasets'
import { usePermissions } from '@/hooks/auth'
import { usePermissionSet } from '@/hooks/authz/use-permission-set'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { Iconify } from '@everstack/ui/icons'
import { Button, Loader, toast } from '@everstack/ui/components'
import { Trash2 } from 'lucide-react'
import { formatTimestamp } from '@everstack/utils/functions/index'
import { ui } from '@everstack/ui'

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

export const Route = createFileRoute('/evaluations/datasets')({
    component: DatasetsPage,
})

function DatasetsPage() {
    const gate = useFeatureGate(FeatureKey.EVALUATIONS)

    if (gate.isBlocked) {
        return (
            <FeatureGateBanner
                featureName="Datasets"
                description="Create and manage evaluation datasets with input/expected output pairs."
                requiredTier="Pro"
                upgradeUrl={gate.upgradeUrl}
                isCE={gate.isCE}
            />
        )
    }

    return <DatasetsPageContent />
}

function DatasetsPageContent() {
    const navigate = useNavigate()
    const { data: datasets, isLoading } = useDatasets()
    const createMutation = useCreateDataset()
    const deleteMutation = useDeleteDataset()

    // Per-resource delete gating: a creator/shared user resolves via the backend
    // PermissionSet; owners/admins resolve via their coarse role. Falls back to
    // the role when authz is disabled or the snapshot is empty.
    const { can } = usePermissions()
    const deleteChecks = (datasets ?? []).map((d: { id: string }) => ({
        permission: 'resource:delete' as const,
        object: `dataset:${d.id}`,
    }))
    const { permissions } = usePermissionSet(deleteChecks)
    const canDeleteDataset = (id: string) =>
        can('resource:delete') || permissions.has('resource:delete', `dataset:${id}`)

    const [dialogOpen, setDialogOpen] = useState(false)
    const [name, setName] = useState('')
    const [description, setDescription] = useState('')

    const [deleteConfirmId, setDeleteConfirmId] = useState<string | null>(null)
    const [deleteConfirmName, setDeleteConfirmName] = useState<string>('')

    const handleCreate = async (e: React.FormEvent) => {
        e.preventDefault()
        try {
            await createMutation.mutateAsync({
                name,
                description: description || undefined,
            })
            setDialogOpen(false)
            setName('')
            setDescription('')
            toast.success('Dataset created successfully')
        } catch {
            toast.error('Failed to create dataset')
        }
    }

    const handleDelete = async (id: string) => {
        try {
            await deleteMutation.mutateAsync(id)
            setDeleteConfirmId(null)
            setDeleteConfirmName('')
            toast.success('Dataset deleted successfully')
        } catch {
            toast.error('Failed to delete dataset')
        }
    }

    const columns: ColumnConfig<any>[] = [
        {
            id: 'name',
            header: 'Name',
            width: 220,
            minWidth: 140,
            render: (dataset: any) => (
                <span className="truncate font-medium text-brand-secondary-100 text-xs">
                    {dataset.name}
                </span>
            ),
        },
        {
            id: 'description',
            header: 'Description',
            width: 300,
            minWidth: 120,
            render: (dataset: any) => (
                <span className="truncate text-xs text-brand-main-100">
                    {dataset.description || '-'}
                </span>
            ),
        },
        {
            id: 'itemCount',
            header: 'Items',
            width: 80,
            minWidth: 60,
            render: (dataset: any) => (
                <span className="px-1.5 py-0.5 rounded text-xs font-medium bg-purple-500/20 text-purple-300">
                    {dataset.itemCount ?? 0}
                </span>
            ),
        },
        {
            id: 'createdAt',
            header: 'Created',
            width: 160,
            minWidth: 140,
            render: (dataset: any) => (
                <span className="truncate text-xs text-brand-main-100">
                    {dataset.createdAt ? formatTimestamp(dataset.createdAt) : '-'}
                </span>
            ),
        },
        {
            id: 'actions',
            header: '',
            width: 60,
            minWidth: 60,
            maxWidth: 60,
            resizable: false,
            render: (dataset: any) => (
                <div className="flex items-center justify-center" data-row-actions>
                    {canDeleteDataset(dataset.id) && (
                        <button
                            type="button"
                            className="p-1 rounded hover:bg-red-500/20 hover:text-red-400 transition-colors"
                            onClick={() => {
                                setDeleteConfirmId(dataset.id)
                                setDeleteConfirmName(dataset.name)
                            }}
                            title="Delete dataset"
                        >
                            <Trash2 size={14} />
                        </button>
                    )}
                </div>
            ),
        },
    ]

}
