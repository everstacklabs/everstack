import { replayMask } from '@/lib/replay-privacy'
import { useState } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { McpServersList } from '@/components/gateway/mcp/mcp-servers-list'
import { McpToolCatalog } from '@/components/gateway/mcp/mcp-tool-catalog'
import { McpPublishPanel } from '@/components/gateway/mcp/mcp-publish-panel'
import { RegisterMcpServerDialog } from '@/components/gateway/mcp/register-mcp-server-dialog'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PageViews } from '@/components/layout/shell/page-views'
import { PrimaryAction, ToolbarSearch } from '@/components/layout/shell/toolbar-controls'
import { useFederatedTools, useMcpServers } from '@/hooks/gateway/use-mcp'
import { usePermissions } from '@/hooks/auth'
import { restorePageMemory, useRememberPage } from '@/lib/page-memory'

const MCP_TABS = ['servers', 'tools', 'publish'] as const
type McpTab = (typeof MCP_TABS)[number]

const mcpSearchSchema = z.object({
    tab: z.enum(MCP_TABS).optional().catch(undefined),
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

    // Search and Register act on the servers and their tools; Publish is
    // this gateway's own MCP endpoint, which has neither.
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
                        { key: 'publish', label: 'Publish' },
                    ]}
                />
            </PageToolbar>
            <PageTabsTrailing>
                <div className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5" {...replayMask}>
                    {tab !== 'publish' &&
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
                    {tab !== 'publish' && register && (
                        <PrimaryAction compact label="Register server" className="h-7" onClick={register} />
                    )}
                </div>
            </PageTabsTrailing>

            <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
                {tab === 'servers' && <McpServersList onRegister={register} />}
                {tab === 'tools' && <McpToolCatalog onShowServers={() => navigate({ search: { tab: 'servers' } })} />}
                {tab === 'publish' && (
                    <div className="min-h-0 flex-1 overflow-auto">
                        <McpPublishPanel />
                    </div>
                )}
            </div>
            <RegisterMcpServerDialog open={registering} onOpenChange={setRegistering} />
        </div>
    )
}
