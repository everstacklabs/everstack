import { SlidingTabsList, SEGMENTED_LIST_CLASS, SEGMENTED_TRIGGER_CLASS } from '@/components/layout/shell/sliding-tabs'
import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { ui } from '@everstack/ui'
import { McpServersList } from '@/components/gateway/mcp/mcp-servers-list'
import { McpToolCatalog } from '@/components/gateway/mcp/mcp-tool-catalog'
import { McpPublishPanel } from '@/components/gateway/mcp/mcp-publish-panel'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'

const { Tabs, TabsContent, TabsTrigger } = ui

const mcpSearchSchema = z.object({
    tab: z.enum(['servers', 'tools', 'publish']).optional().default('servers'),
    search: z.string().optional(),
})

type McpTab = 'servers' | 'tools' | 'publish'

export const Route = createFileRoute('/gateway/mcp')({
    component: McpGatewayPage,
    validateSearch: mcpSearchSchema,
})

function McpGatewayPage() {
    const { tab } = Route.useSearch()
    const navigate = Route.useNavigate()

    return (
        <div className="flex flex-col h-full w-full">
            <Tabs value={tab} onValueChange={(value) => navigate({ search: { tab: value as McpTab } })} className="flex-1 flex flex-col overflow-hidden">
                <PageToolbar>
                    <SlidingTabsList className={SEGMENTED_LIST_CLASS}>
                        <TabsTrigger className={SEGMENTED_TRIGGER_CLASS} value="servers">Servers</TabsTrigger>
                        <TabsTrigger className={SEGMENTED_TRIGGER_CLASS} value="tools">Tools</TabsTrigger>
                        <TabsTrigger className={SEGMENTED_TRIGGER_CLASS} value="publish">Publish</TabsTrigger>
                    </SlidingTabsList>
                </PageToolbar>

                <div className="flex-1 overflow-hidden">
                    <TabsContent value="servers" className="h-full overflow-hidden flex flex-col">
                        <McpServersList />
                    </TabsContent>
                    <TabsContent value="tools" className="h-full overflow-hidden flex flex-col">
                        <McpToolCatalog />
                    </TabsContent>
                    <TabsContent value="publish" className="h-full overflow-auto flex flex-col">
                        <McpPublishPanel />
                    </TabsContent>
                </div>
            </Tabs>
        </div>
    )
}
