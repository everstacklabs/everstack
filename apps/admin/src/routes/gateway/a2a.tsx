import { SlidingTabsList, SEGMENTED_LIST_CLASS, SEGMENTED_TRIGGER_CLASS } from '@/components/layout/shell/sliding-tabs'
import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { ui } from '@everstack/ui'
import { A2aPublishTable } from '@/components/gateway/a2a/a2a-publish-table'
import { RemoteAgents } from '@/components/gateway/a2a/remote-agents'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'

const { Tabs, TabsContent, TabsTrigger } = ui

const a2aSearchSchema = z.object({
    tab: z.enum(['publish', 'remotes']).optional().default('publish'),
})

export const Route = createFileRoute('/gateway/a2a')({
    component: A2aPage,
    validateSearch: a2aSearchSchema,
})

function A2aPage() {
    const { tab } = Route.useSearch()
    const navigate = Route.useNavigate()

    return (
        <div className="flex h-full w-full flex-col">
            <Tabs
                value={tab}
                onValueChange={(value) => navigate({ search: { tab: value as 'publish' | 'remotes' } })}
                className="flex flex-1 flex-col overflow-hidden"
            >
                <PageToolbar>
                    <SlidingTabsList className={SEGMENTED_LIST_CLASS}>
                        <TabsTrigger
                            className={SEGMENTED_TRIGGER_CLASS}
                            value="publish"
                        >
                            Publish agents
                        </TabsTrigger>
                        <TabsTrigger
                            className={SEGMENTED_TRIGGER_CLASS}
                            value="remotes"
                        >
                            Remote agents
                        </TabsTrigger>
                    </SlidingTabsList>
                </PageToolbar>
                <div className="flex-1 overflow-auto">
                    <TabsContent value="publish">
                        <A2aPublishTable />
                    </TabsContent>
                    <TabsContent value="remotes">
                        <RemoteAgents />
                    </TabsContent>
                </div>
            </Tabs>
        </div>
    )
}
