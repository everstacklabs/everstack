import { Wrench } from 'lucide-react'
import { ListError } from '@/components/layout/shell/list-error'
import { useMemo } from 'react'
import { useFederatedTools, useMcpServers } from '@/hooks/gateway/use-mcp'
import type { McpTool } from '@/server/mcp'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { ui } from '@everstack/ui'
import { SkelRows } from '@everstack/ui/rows'
import { useSearch } from '@tanstack/react-router'
import { ListEmpty } from '@/components/layout/shell/list-empty'

const { Button } = ui

/** Every tool the registered servers offer; `onShowServers` leads to them when there are none. */
export function McpToolCatalog({ onShowServers }: { onShowServers?: () => void }) {
    const { data: tools, isLoading, error, refetch } = useFederatedTools()
    const { data: servers } = useMcpServers()

    const search = useSearch({ strict: false })

    const serverMap = useMemo(
        () => new Map((servers ?? []).map((s) => [s.id, s.name])),
        [servers]
    )

    const sourceTools = tools ?? []

    const filteredTools = useMemo(() => {
        let filtered = [...sourceTools]

        const searchTerm = (search as Record<string, unknown>)?.search as string | undefined
        if (searchTerm) {
            const term = searchTerm.toLowerCase()
            filtered = filtered.filter(t =>
                t.name.toLowerCase().includes(term) ||
                t.description.toLowerCase().includes(term) ||
                (serverMap.get(t.serverId) ?? '').toLowerCase().includes(term)
            )
        }

        return filtered
    }, [sourceTools, search, serverMap])

    const columns: ColumnConfig<McpTool>[] = [
        {
            id: 'name',
            header: 'Tool',
            width: 240,
            minWidth: 140,
            render: (tool: McpTool) => (
                <span className="truncate font-medium text-brand-main-50 text-xs font-mono">
                    {tool.name}
                </span>
            ),
        },
        {
            id: 'description',
            header: 'Description',
            width: 320,
            minWidth: 120,
            render: (tool: McpTool) => (
                <span className="truncate text-xs text-brand-main-100">
                    {tool.description || '-'}
                </span>
            ),
        },
        {
            id: 'server',
            header: 'Server',
            width: 180,
            minWidth: 100,
            render: (tool: McpTool) => (
                <span className="shrink-0 rounded bg-[var(--es-hover)] px-1.5 py-0.5 text-[11px] font-medium text-brand-main-300">
                    {serverMap.get(tool.serverId) ?? tool.serverId}
                </span>
            ),
        },
        {
            id: 'schema',
            header: 'Schema',
            width: 90,
            minWidth: 70,
            render: (tool: McpTool) => (
                <span className="text-xs text-brand-main-100">
                    {tool.inputSchema ? `${Object.keys(tool.inputSchema.properties ?? tool.inputSchema).length} params` : '-'}
                </span>
            ),
        },
    ]

    if (isLoading) {
        return <SkelRows count={6} label="Loading MCP tools" lead="none" lines={1} meta flush className="es-rule-b" />
    }

    return (
        <div className="flex-1 min-h-0 w-full h-full overflow-hidden flex flex-col">
            {error ? (
                <ListError title="Couldn't load MCP tools" error={error} onRetry={refetch} />
            ) : sourceTools.length === 0 ? (
                <ListEmpty
                    icon={Wrench}
                    title="No tools discovered yet"
                    action={
                        (servers?.length ?? 0) === 0 && onShowServers ? (
                            <Button variant="outline" onClick={onShowServers}>
                                Go to servers
                            </Button>
                        ) : undefined
                    }
                >
                    {(servers?.length ?? 0) === 0
                        ? 'Tools appear here once an MCP server is registered.'
                        : 'Tools appear here once a registered server connects and lists them.'}
                </ListEmpty>
            ) : (
                <ResponsiveTable
                    columns={columns}
                    data={filteredTools}
                    enableResizing={true}
                    minTableWidth="100%"
                    emptyMessage="No tools match your search."
                    rowKey={(tool) => `${tool.serverId}-${tool.name}`}
                />
            )}
        </div>
    )
}
