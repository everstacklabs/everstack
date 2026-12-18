import { replayMask } from '@/lib/replay-privacy'
import { useState } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { McpServersList } from '@/components/gateway/mcp/mcp-servers-list'
import { McpToolCatalog } from '@/components/gateway/mcp/mcp-tool-catalog'
import { InstanceMcpPanel } from '@/components/gateway/mcp/instance-mcp-panel'
import { RegisterMcpServerDialog } from '@/components/gateway/mcp/register-mcp-server-dialog'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PageViews } from '@/components/layout/shell/page-views'
import { PrimaryAction, ToolbarSearch } from '@/components/layout/shell/toolbar-controls'
import { useFederatedTools, useMcpServers } from '@/hooks/gateway/use-mcp'
import { usePermissions } from '@/hooks/auth'
import { restorePageMemory, useRememberPage } from '@/lib/page-memory'

const MCP_TABS = ['servers', 'tools', 'instance'] as const
type McpTab = (typeof MCP_TABS)[number]

const mcpSearchSchema = z.object({
    // Preserve bookmarked URLs and the last view saved before the rename.
    tab: z.preprocess((tab) => tab === 'publish' ? 'instance' : tab, z.enum(MCP_TABS).optional().catch(undefined)),
    search: z.string().optional(),
})

/** Only the view is remembered; a search is a one-off. */
const MEMORY_KEYS = ['tab'] as const

export const Route = createFileRoute('/gateway/mcp')({
    component: McpGatewayPage,
    validateSearch: mcpSearchSchema,
    beforeLoad: restorePageMemory('mcp', MEMORY_KEYS, (s) => mcpSearchSchema.safeParse(s).success),
})

function McpGatewayPage() {
    const search = Route.useSearch()
    const tab: McpTab = search.tab ?? 'servers'
    const navigate = Route.useNavigate()
    const { can } = usePermissions()
    const canRegister = can('resource:create')
    const [registering, setRegistering] = useState(false)
    const servers = useMcpServers()
    const tools = useFederatedTools()
    useRememberPage('mcp', { tab: search.tab }, MEMORY_KEYS)

    // Search and Register here apply only to external servers and their tools.
    const listed = tab === 'servers' ? servers.data : tab === 'tools' ? tools.data : undefined
    const canSearch = (listed?.length ?? 0) > 0 || !!search.search
    const register = canRegister ? () => setRegistering(true) : undefined

    return (
        <div className="flex h-full w-full flex-col">
            <PageToolbar>
                <PageViews<McpTab>
                    label="MCP views"
                    value={tab}
                    // A search belongs to the list it was typed over.
                    onChange={(value) => navigate({ search: { tab: value }, replace: true })}
                    tabs={[
                        { key: 'servers', label: 'Servers', count: servers.data?.length },
                        { key: 'tools', label: 'Tools', count: tools.data?.length },
                        { key: 'instance', label: 'Instance MCP' },
                    ]}
                />
            </PageToolbar>
            <PageTabsTrailing>
                <div className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5" {...replayMask}>
                    {tab !== 'instance' &&
                        canSearch &&
                        (tab === 'servers' ? (
                            <ToolbarSearch
                                compact
                                label="Search servers"
                                placeholder="Search servers"
                                value={search.search ?? ''}
                                onChange={(q) =>
                                    navigate({ search: (prev) => ({ ...prev, search: q || undefined }), replace: true })
                                }
                            />
                        ) : (
                            <ToolbarSearch
                                compact
                                label="Search tools"
                                placeholder="Search tools"
                                value={search.search ?? ''}
                                onChange={(q) =>
                                    navigate({ search: (prev) => ({ ...prev, search: q || undefined }), replace: true })
                                }
                            />
                        ))}
                    {tab !== 'instance' && register && (
                        <PrimaryAction compact label="Register server" className="h-7" onClick={register} />
                    )}
                </div>
            </PageTabsTrailing>

            <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
                {tab === 'servers' && <McpServersList />}
                {tab === 'tools' && <McpToolCatalog onShowServers={() => navigate({ search: { tab: 'servers' } })} />}
                {tab === 'instance' && (
                    <div className="min-h-0 flex-1 overflow-auto">
                        <InstanceMcpPanel />
                    </div>
                )}
            </div>
            <RegisterMcpServerDialog open={registering} onOpenChange={setRegistering} />
        </div>
    )
}
