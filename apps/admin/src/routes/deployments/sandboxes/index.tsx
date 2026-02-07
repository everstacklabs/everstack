import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { ui } from '@everstack/ui'
import { OverviewTab, InstancesTab, ShellTab, LogsTab, MetricsTab } from '@/components/deployments/sandbox'

const { Tabs, TabsContent, TabsList, TabsTrigger } = ui

const sandboxSearchSchema = z.object({
    tab: z.enum(['overview', 'instances', 'shell', 'logs', 'metrics']).optional().default('overview'),
    sessionId: z.string().optional(),
})

export const Route = createFileRoute('/deployments/sandboxes/')({
    component: SandboxPage,
    validateSearch: sandboxSearchSchema,
})

function SandboxPage() {
    const { tab, sessionId } = Route.useSearch()
    const navigate = Route.useNavigate()

    return (
        <div className="flex flex-col h-full w-full">
            <Tabs
                value={tab}
                onValueChange={(value) => navigate({ search: (prev) => ({ ...prev, tab: value as typeof tab }) })}
                className="flex-1 flex flex-col overflow-hidden"
            >
                <div className="px-3 pt-2">
                    <TabsList className="w-fit bg-brand-main-800/50 border border-brand-main-600 rounded p-1 h-auto gap-1">
                        <TabsTrigger className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1" value="overview">Overview</TabsTrigger>
                        <TabsTrigger className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1" value="instances">Instances</TabsTrigger>
                        <TabsTrigger className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1" value="shell">Shell</TabsTrigger>
                        <TabsTrigger className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1" value="logs">Logs</TabsTrigger>
                        <TabsTrigger className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1" value="metrics">Metrics</TabsTrigger>
                    </TabsList>
                </div>

                <div className="flex-1 overflow-hidden">
                    <TabsContent value="overview" className="h-full overflow-hidden flex flex-col">
                        <OverviewTab />
                    </TabsContent>
                    <TabsContent value="instances" className="h-full overflow-hidden flex flex-col">
                        <InstancesTab />
                    </TabsContent>
                    <TabsContent value="shell" className="h-full overflow-hidden flex flex-col">
                        <ShellTab sessionId={sessionId} />
                    </TabsContent>
                    <TabsContent value="logs" className="h-full overflow-hidden flex flex-col">
                        <LogsTab sessionId={sessionId} />
                    </TabsContent>
                    <TabsContent value="metrics" className="h-full overflow-hidden flex flex-col">
                        <MetricsTab sessionId={sessionId} />
                    </TabsContent>
                </div>
            </Tabs>
        </div>
    )
}
