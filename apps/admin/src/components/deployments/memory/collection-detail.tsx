import { useState } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { Trash2 } from 'lucide-react'
import { useCollection, useDeleteCollection } from '@/hooks/deployments/use-memory'
import { Button, toast } from '@everstack/ui/components'
import { SkelBlock } from '@everstack/ui/rows'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { OverflowMenu, PrimaryAction } from '@/components/layout/shell/toolbar-controls'
import { AddDocumentsDialog } from './add-documents-dialog'
import { QueryPlayground } from './query-playground'

interface Props {
    collectionName: string
}

export function CollectionDetail({ collectionName }: Props) {
    const navigate = useNavigate()
    const { data: collection, isLoading, error } = useCollection(collectionName)
    const deleteMutation = useDeleteCollection()
    const [adding, setAdding] = useState(false)

    const handleDelete = () => {
        if (!confirm(`Delete collection "${collectionName}"? This cannot be undone.`)) return
        deleteMutation.mutate(collectionName, {
            onSuccess: () => {
                toast.success(`Collection "${collectionName}" deleted`)
                navigate({ to: '/deployments/memory' })
            },
            onError: (err) => toast.error(`Failed to delete: ${err.message}`),
        })
    }

    // Both actions act on a loaded collection, so they appear once it has.
    const toolbar = (
        <PageToolbar>
            <span className="ml-auto" />
            {collection && <PrimaryAction label="Add documents" className="h-7" onClick={() => setAdding(true)} />}
            {collection && (
                <OverflowMenu
                    label="More collection actions"
                    actions={[
                        {
                            key: 'delete',
                            label: deleteMutation.isPending ? 'Deleting...' : 'Delete collection',
                            icon: <Trash2 />,
                            disabled: deleteMutation.isPending,
                            onSelect: handleDelete,
                        },
                    ]}
                />
            )}
        </PageToolbar>
    )

    let body
    if (isLoading) {
        body = (
            <div role="status" aria-label="Loading collection" className="space-y-6 px-4 py-3">
                <div className="grid grid-cols-2 gap-4 md:grid-cols-4">
                    {Array.from({ length: 4 }, (_, i) => (
                        <SkelBlock key={i} className="h-[62px] rounded-lg" />
                    ))}
                </div>
                <SkelBlock className="h-24 rounded-lg" />
            </div>
        )
    } else if (error) {
        body = (
            <ListEmpty icon="lucide:triangle-alert" title="Could not load the collection">
                {error.message}
            </ListEmpty>
        )
    } else if (!collection) {
        body = (
            <ListEmpty
                icon="lucide:brain"
                title="Collection not found"
                action={
                    <Button
                        variant="outline"
                        onClick={() => navigate({ to: '/deployments/memory', search: { tab: 'collections' } })}
                    >
                        Back to collections
                    </Button>
                }
            />
        )
    } else {
        body = (
            <>
                <div className="px-4 py-3">
                    <div className="grid grid-cols-2 gap-4 md:grid-cols-4">
                        <MetadataItem label="Documents" value={String(collection.documentCount)} />
                        <MetadataItem label="Embedding model" value={collection.embeddingModel || 'default'} />
                        <MetadataItem label="Dimension" value={String(collection.embeddingDimension)} />
                        <MetadataItem label="Distance metric" value={collection.distanceMetric} />
                    </div>
                </div>

                <div className="min-h-0 flex-1 px-4 py-3">
                    <QueryPlayground collectionName={collectionName} />
                </div>
            </>
        )
    }

    return (
        <div className="flex h-full w-full flex-col overflow-auto">
            {toolbar}
            {body}
            <AddDocumentsDialog collectionName={collectionName} open={adding} onOpenChange={setAdding} />
        </div>
    )
}

function MetadataItem({ label, value }: { label: string; value: string }) {
    return (
        <div className="rounded-lg border border-brand-main-700 bg-brand-main-800/50 p-3">
            <div className="text-xs uppercase tracking-wider text-brand-main-300">{label}</div>
            <div className="mt-1 font-mono text-sm text-brand-main-100">{value}</div>
        </div>
    )
}
