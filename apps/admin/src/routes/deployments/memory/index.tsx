import { SlidingTabsList, SEGMENTED_LIST_CLASS, SEGMENTED_TRIGGER_CLASS } from '@/components/layout/shell/sliding-tabs'
import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { ui } from '@everstack/ui'
import { OverviewTab, CollectionsTab, QueryTab } from '@/components/deployments/memory'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'

const { Tabs, TabsContent, TabsTrigger } = ui

const memorySearchSchema = z.object({
    tab: z.enum(['overview', 'collections', 'query']).optional().default('overview'),
})

export const Route = createFileRoute('/deployments/memory/')({
    component: MemoryIndexPage,
    validateSearch: memorySearchSchema,
})

function MemoryIndexPage() {
    const { tab } = Route.useSearch()
    const navigate = Route.useNavigate()

    return (
        <div className="flex flex-col h-full w-full">
            <Tabs
                value={tab}
                onValueChange={(value) => navigate({ search: (prev) => ({ ...prev, tab: value as typeof tab }) })}
                className="flex-1 flex flex-col overflow-hidden"
            >
                <PageToolbar>
                    <SlidingTabsList className={SEGMENTED_LIST_CLASS}>
                        <TabsTrigger className={SEGMENTED_TRIGGER_CLASS} value="overview">Overview</TabsTrigger>
                        <TabsTrigger className={SEGMENTED_TRIGGER_CLASS} value="collections">Collections</TabsTrigger>
                        <TabsTrigger className={SEGMENTED_TRIGGER_CLASS} value="query">Query</TabsTrigger>
                    </SlidingTabsList>
                </PageToolbar>

                <div className="flex-1 overflow-hidden">
                    <TabsContent value="overview" className="h-full overflow-hidden flex flex-col">
                        <OverviewTab />
                    </TabsContent>
                    <TabsContent value="collections" className="h-full overflow-hidden flex flex-col">
                        <CollectionsTab />
                    </TabsContent>
                    <TabsContent value="query" className="h-full overflow-hidden flex flex-col">
                        <QueryTab />
                    </TabsContent>
                </div>
            </Tabs>
        </div>
    )
}
