import { useState } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import {
    useCreatePrompt,
    useDeletePrompt,
    usePrompts,
} from '@/hooks/evaluations/use-prompts'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { Iconify } from '@everstack/ui/icons'
import { Button, Loader, toast } from '@everstack/ui/components'
import { Trash2 } from 'lucide-react'
import { formatTimestamp } from '@everstack/utils/functions/index'
import { ui } from '@everstack/ui'
import type { Prompt } from '@/server/prompts'

const {
    Badge,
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

export const Route = createFileRoute('/evaluations/prompts-library')({
    component: EvaluationsPromptsLibraryPage,
})

function EvaluationsPromptsLibraryPage() {
    const gate = useFeatureGate(FeatureKey.PROMPT_MANAGEMENT)

    if (gate.isBlocked) {
        return (
            <FeatureGateBanner
                featureName="Prompt Management"
                description="Version and manage prompt templates for consistent evaluation workflows."
                requiredTier="Pro"
                upgradeUrl={gate.upgradeUrl}
                isCE={gate.isCE}
            />
        )
    }

    return <PromptsLibraryContent />
}

function PromptsLibraryContent() {
    const navigate = useNavigate()
    const { data: prompts, isLoading } = usePrompts()
    const createMutation = useCreatePrompt()
    const deleteMutation = useDeletePrompt()

    const [dialogOpen, setDialogOpen] = useState(false)
    const [name, setName] = useState('')
    const [description, setDescription] = useState('')
    const [tags, setTags] = useState('')

    const [deleteConfirm, setDeleteConfirm] = useState<{ id: string; name: string } | null>(null)

    const handleCreate = async (e: React.FormEvent) => {
        e.preventDefault()
        try {
            await createMutation.mutateAsync({
                name: name.trim(),
                description: description || undefined,
                tags: tags
                    .split(',')
                    .map((t) => t.trim())
                    .filter(Boolean),
            })
            setDialogOpen(false)
            setName('')
            setDescription('')
            setTags('')
            toast.success('Prompt created successfully')
        } catch (err) {
            toast.error((err as Error)?.message ?? 'Failed to create prompt')
        }
    }

    const handleDelete = async (id: string) => {
        try {
            await deleteMutation.mutateAsync(id)
            setDeleteConfirm(null)
            toast.success('Prompt deleted successfully')
        } catch {
            toast.error('Failed to delete prompt')
        }
    }

    const columns: ColumnConfig<Prompt>[] = [
        {
            id: 'name',
            header: 'Name',
            width: 220,
            minWidth: 140,
            render: (prompt) => (
                <span className="truncate font-medium text-brand-secondary-100 text-xs">
                    {prompt.name}
                </span>
            ),
        },
        {
            id: 'description',
            header: 'Description',
            width: 260,
            minWidth: 120,
            render: (prompt) => (
                <span className="truncate text-xs text-brand-main-100">
                    {prompt.description || '-'}
                </span>
            ),
        },
        {
            id: 'versions',
            header: 'Versions',
            width: 90,
            minWidth: 70,
            render: (prompt) => (
                <span className="px-1.5 py-0.5 rounded text-xs font-medium bg-purple-500/20 text-purple-300 light:text-purple-600">
                    {prompt.versionCount > 0 ? `v${prompt.latestVersion}` : 'empty'}
                </span>
            ),
        },
        {
            id: 'labels',
            header: 'Labels',
            width: 180,
            minWidth: 100,
            render: (prompt) => {
                const entries = Object.entries(prompt.labels ?? {})
                if (entries.length === 0) {
                    return <span className="text-xs text-white/30 light:text-black/30">-</span>
                }
                return (
                    <div className="flex items-center gap-1 overflow-hidden">
                        {entries.map(([label, version]) => (
                            <Badge
                                key={label}
                                variant="outline"
                                className="text-[10px] border-emerald-400/30 text-emerald-300 light:text-emerald-600 shrink-0"
                            >
                                {label} → v{version}
                            </Badge>
                        ))}
                    </div>
                )
            },
        },
        {
            id: 'tags',
            header: 'Tags',
            width: 160,
            minWidth: 90,
            render: (prompt) =>
                prompt.tags?.length ? (
                    <div className="flex items-center gap-1 overflow-hidden">
                        {prompt.tags.map((tag) => (
                            <Badge
                                key={tag}
                                variant="outline"
                                className="text-[10px] border-brand-main-500 text-white/60 light:text-black/60 shrink-0"
                            >
                                {tag}
                            </Badge>
                        ))}
                    </div>
                ) : (
                    <span className="text-xs text-white/30 light:text-black/30">-</span>
                ),
        },
        {
            id: 'updatedAt',
            header: 'Updated',
            width: 160,
            minWidth: 140,
            render: (prompt) => (
                <span className="truncate text-xs text-brand-main-100">
                    {prompt.updatedAt ? formatTimestamp(prompt.updatedAt) : '-'}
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
            render: (prompt) => (
                <div className="flex items-center justify-center" data-row-actions>
                    <button
                        type="button"
                        className="p-1 rounded hover:bg-red-500/20 hover:text-red-400 light:hover:text-red-600 transition-colors"
                        onClick={() => setDeleteConfirm({ id: prompt.id, name: prompt.name })}
                        title="Delete prompt"
                    >
                        <Trash2 size={14} />
                    </button>
                </div>
            ),
        },
    ]

}
