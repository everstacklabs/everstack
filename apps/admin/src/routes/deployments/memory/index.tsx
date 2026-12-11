import { useState } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { OverviewTab, CollectionsTab, QueryTab } from '@/components/deployments/memory'
import { CreateCollectionDialog } from '@/components/deployments/memory/create-collection-dialog'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageViews } from '@/components/layout/shell/page-views'
import { PrimaryAction, ToolbarSearch } from '@/components/layout/shell/toolbar-controls'
import { useCollections } from '@/hooks/deployments/use-memory'
import { restorePageMemory, useRememberPage } from '@/lib/page-memory'

const MEMORY_TABS = ['overview', 'collections', 'query'] as const
type MemoryTab = (typeof MEMORY_TABS)[number]

const memorySearchSchema = z.object({
    tab: z.enum(MEMORY_TABS).optional().catch(undefined),
    search: z.string().optional().catch(undefined),
})

/** Only the view is remembered; a search is a one-off. */
const MEMORY_KEYS = ['tab'] as const

export const Route = createFileRoute('/deployments/memory/')({
    component: MemoryIndexPage,
    validateSearch: memorySearchSchema,
    beforeLoad: restorePageMemory('memory', MEMORY_KEYS, (s) => memorySearchSchema.safeParse(s).success),
})

function MemoryIndexPage() {
    const search = Route.useSearch()
    const tab: MemoryTab = search.tab ?? 'overview'
    const navigate = Route.useNavigate()
    const [creating, setCreating] = useState(false)
    const collections = useCollections()
    useRememberPage('memory', { tab: search.tab }, MEMORY_KEYS)

    const create = () => setCreating(true)
    const canSearch = tab === 'collections' && ((collections.data?.length ?? 0) > 0 || !!search.search)

    return (
        <div className="flex h-full w-full flex-col">
            <PageToolbar>
                <PageViews<MemoryTab>
                    label="Memory views"
                    value={tab}
                    // A search belongs to the list it was typed over.
                    onChange={(value) => navigate({ search: { tab: value }, replace: true })}
                    tabs={[
                        { key: 'collections', label: 'Collections', count: collections.data?.length },
                        { key: 'query', label: 'Query' },
                    ]}
                />
                <span className="ml-auto" />
                {canSearch && (
                    <ToolbarSearch
                        label="Search collections"
                        placeholder="Search collections"
                        className="max-md:w-28"
                        value={search.search ?? ''}
                        onChange={(q) => navigate({ search: (prev) => ({ ...prev, search: q || undefined }), replace: true })}
                    />
                )}
                <PrimaryAction label="Create collection" className="h-7" onClick={create} />
            </PageToolbar>

            <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
                {tab === 'overview' && <OverviewTab onCreate={create} />}
                {tab === 'collections' && (
                    <CollectionsTab
                        search={search.search ?? ''}
                        onCreate={create}
                        onClearSearch={() => navigate({ search: (prev) => ({ ...prev, search: undefined }), replace: true })}
                    />
                )}
                {tab === 'query' && <QueryTab onCreate={create} />}
            </div>
            <CreateCollectionDialog open={creating} onOpenChange={setCreating} />
        </div>
    )
}
