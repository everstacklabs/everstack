import { useMemo } from 'react'
import { useCollections, useDeleteCollection } from '@/hooks/deployments/use-memory'
import { Button, toast } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import { Trash2 } from 'lucide-react'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { useNavigate } from '@tanstack/react-router'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { MemoryServiceError, type MemoryCollection } from '@/server/memory'

interface Props {
    search: string
    onCreate: () => void
    onClearSearch: () => void
}

export function CollectionList({ search, onCreate, onClearSearch }: Props) {
    const { data: collections, isLoading, error } = useCollections()
    const deleteMutation = useDeleteCollection()
    const navigate = useNavigate()

    const query = search.trim().toLowerCase()
    const filtered = useMemo(
        () =>
            (collections ?? []).filter(
                (c) => !query || [c.name, c.embeddingModel, c.distanceMetric].filter(Boolean).join(' ').toLowerCase().includes(query),
            ),
        [collections, query],
    )

    const columns: ColumnConfig<MemoryCollection>[] = [
        {
            id: 'name',
            header: 'Name',
            width: 220,
            minWidth: 150,
            render: (c) => <span className="truncate text-xs font-medium text-brand-main-50">{c.name}</span>,
        },
        {
            id: 'documents',
            header: 'Documents',
            width: 110,
            minWidth: 80,
            render: (c) => <span className="font-mono text-xs tabular-nums text-brand-main-200">{c.documentCount}</span>,
        },
        {
            id: 'embeddingModel',
            header: 'Embedding model',
            width: 220,
            minWidth: 150,
            render: (c) => (
                <span className="truncate font-mono text-xs text-brand-main-300">{c.embeddingModel || 'default'}</span>
            ),
        },
        {
            id: 'distanceMetric',
            header: 'Distance metric',
            width: 140,
            minWidth: 100,
            render: (c) => (
                <span className="shrink-0 rounded bg-[var(--es-hover)] px-1.5 py-0.5 text-[10px] font-medium text-brand-main-300">
                    {c.distanceMetric}
                </span>
            ),
        },
        {
            id: 'createdAt',
            header: 'Created',
            width: 160,
            minWidth: 120,
            render: (c) => (
                <span className="text-xs text-brand-main-300">
                    {c.createdAt ? new Date(c.createdAt).toLocaleDateString() : '-'}
                </span>
            ),
        },
    ]

    if (isLoading) {
        return <SkelRows count={6} label="Loading collections" lead="none" lines={1} meta trail="icon" flush className="es-rule-b" />
    }

    if (error) {
        const isServiceDown = error instanceof MemoryServiceError && error.detail.includes('connection refused')
        return (
            <ListEmpty
                icon={isServiceDown ? 'lucide:cloud-off' : 'lucide:triangle-alert'}
                title={isServiceDown ? 'Memory service unavailable' : 'Could not load collections'}
                action={
                    <Button variant="outline" onClick={() => window.location.reload()}>
                        Retry
                    </Button>
                }
            >
                {error.message}
            </ListEmpty>
        )
    }

    if (!collections || collections.length === 0) {
        return (
            <ListEmpty
                icon="lucide:brain"
                title="No collections yet"
                action={<Button onClick={onCreate}>Create collection</Button>}
            >
                A collection stores documents as vectors, so agents can search them by meaning.
            </ListEmpty>
        )
    }

    if (filtered.length === 0) {
        return (
            <ListEmpty
                icon="lucide:search"
                title="No collections match"
                action={
                    <Button variant="outline" onClick={onClearSearch}>
                        Clear search
                    </Button>
                }
            />
        )
    }

    return (
        <div className="flex flex-1 flex-col overflow-hidden">
            <ResponsiveTable
                tableId="memory-collections"
                data={filtered}
                columns={columns}
                rowKey={(c) => c.id || c.name}
                minTableWidth="100%"
                onRowClick={(c) => navigate({ to: '/deployments/memory/$collectionName', params: { collectionName: c.name } })}
                rowActions={[
                    {
                        label: 'Delete',
                        icon: <Trash2 className="h-4 w-4" />,
                        variant: 'destructive',
                        onClick: (c) => {
                            if (!confirm(`Delete collection "${c.name}"? This cannot be undone.`)) return
                            deleteMutation.mutate(c.name, {
                                onSuccess: () => toast.success(`Collection "${c.name}" deleted`),
                                onError: (err) => toast.error(`Failed to delete: ${err.message}`),
                            })
                        },
                    },
                ]}
            />
        </div>
    )
}
