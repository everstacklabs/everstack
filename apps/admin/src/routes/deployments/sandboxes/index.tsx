import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { ui } from '@everstack/ui'
import { OverviewTab, InstancesTab, ShellTab, LogsTab, MetricsTab, EventsTab, PortsTab, CronsTab, WebhooksTab, NetworkTab, SnapshotsTab, VolumesTab, SandboxProvider } from '@/components/deployments/sandbox'

const { Tabs, TabsContent, TabsList, TabsTrigger } = ui

// Inventory-first (Daytona-style): the instances list is the landing
// tab; clicking a row opens the sandbox detail page. The remaining
// tabs here are account-level surfaces (overview tiles, gateway
// network, snapshots, volumes) plus the legacy per-sandbox tabs which
// stay routable so old deep links keep working.
const sandboxSearchSchema = z.object({
    tab: z.enum(['overview', 'instances', 'shell', 'logs', 'metrics', 'events', 'ports', 'crons', 'webhooks', 'network', 'snapshots', 'volumes']).optional().default('instances'),
    sessionId: z.string().optional(),
    sandboxId: z.string().optional(),
})

export const Route = createFileRoute('/deployments/sandboxes/')({
    component: SandboxPage,
    validateSearch: sandboxSearchSchema,
})

function SandboxPage() {
    const { tab, sessionId, sandboxId } = Route.useSearch()
    const navigate = Route.useNavigate()

    return (
        <div className="flex flex-col h-full w-full">
            <SandboxProvider initialSessionId={sessionId} initialSandboxId={sandboxId}>
                <Tabs
                    value={tab}
                    onValueChange={(value) => navigate({ search: (prev) => ({ ...prev, tab: value as typeof tab }) })}
                    className="flex-1 flex flex-col overflow-hidden"
                >
                    <div className="px-3 pt-2">
                        <TabsList className="w-fit bg-brand-main-800/50 border border-brand-main-600 rounded p-1 h-auto gap-1">
                            <TabsTrigger className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1" value="overview">Overview</TabsTrigger>
                            <TabsTrigger className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1" value="instances">Instances</TabsTrigger>
                            <TabsTrigger className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1" value="events">Events</TabsTrigger>
                            <TabsTrigger className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1" value="shell">Shell</TabsTrigger>
                            <TabsTrigger className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1" value="logs">Logs</TabsTrigger>
                            <TabsTrigger className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1" value="metrics">Metrics</TabsTrigger>
                            <TabsTrigger className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1" value="ports">Ports</TabsTrigger>
                            <TabsTrigger className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1" value="crons">Crons</TabsTrigger>
                            <TabsTrigger className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1" value="webhooks">Webhooks</TabsTrigger>
                            <TabsTrigger className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1" value="network">Network</TabsTrigger>
                            <TabsTrigger className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1" value="snapshots">Snapshots</TabsTrigger>
                            <TabsTrigger className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1" value="volumes">Volumes</TabsTrigger>
                        </TabsList>
                    </div>

                    <div className="flex-1 overflow-hidden">
                        <TabsContent value="overview" className="h-full overflow-hidden flex flex-col">
                            <OverviewTab />
                        </TabsContent>
                        <TabsContent value="instances" className="h-full overflow-hidden flex flex-col">
                            <InstancesTab />
                        </TabsContent>
                        <TabsContent value="events" className="h-full overflow-hidden flex flex-col">
                            <EventsTab />
                        </TabsContent>
                        {/* forceMount keeps the xterm Terminal instance and its
                            WebSocket alive when the user switches to another
                            tab — otherwise every tab swap tears down the shell
                            and the user comes back to a fresh prompt with no
                            scrollback. Radix sets `hidden` on inactive content,
                            so the DOM stays out of layout while the React tree
                            survives. (Cross-route navigation still discards
                            state — that needs a sandbox-scoped store above the
                            route boundary; tracking separately.) */}
                        <TabsContent forceMount value="shell" className="h-full overflow-hidden flex-col data-[state=active]:flex data-[state=inactive]:hidden">
                            <ShellTab />
                        </TabsContent>
                        <TabsContent value="logs" className="h-full overflow-hidden flex flex-col">
                            <LogsTab />
                        </TabsContent>
                        <TabsContent value="metrics" className="h-full overflow-hidden flex flex-col">
                            <MetricsTab />
                        </TabsContent>
                        <TabsContent value="ports" className="h-full overflow-hidden flex flex-col">
                            <PortsTab />
                        </TabsContent>
                        <TabsContent value="crons" className="h-full overflow-hidden flex flex-col">
                            <CronsTab />
                        </TabsContent>
                        <TabsContent value="webhooks" className="h-full overflow-hidden flex flex-col">
                            <WebhooksTab />
                        </TabsContent>
                        <TabsContent value="network" className="h-full overflow-hidden flex flex-col">
                            <NetworkTab />
                        </TabsContent>
                        <TabsContent value="snapshots" className="h-full overflow-hidden flex flex-col">
                            <SnapshotsTab />
                        </TabsContent>
                        <TabsContent value="volumes" className="h-full overflow-hidden flex flex-col">
                            <VolumesTab />
                        </TabsContent>
                    </div>
                </Tabs>
            </SandboxProvider>
        </div>
    )
}
