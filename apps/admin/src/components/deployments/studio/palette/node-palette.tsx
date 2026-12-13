import { useState } from 'react'
import { PanelLeftClose, PanelLeftOpen, Plug, Plus, Search, SearchX, X } from 'lucide-react'
import { ui, useMediaQuery } from '@everstack/ui'
import { InputWithIcon } from '@everstack/ui/components'
import { useStudioStore } from '@/stores/studio-store'
import { useConfiguredProviders } from '@/hooks/vault/use-providers'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { QuietIconButton, QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { useFederatedTools, useMcpServers } from '@/hooks/gateway/use-mcp'
import { useWorkflowActions } from '@/hooks/deployments/use-workflows'
import { actionLabel, matchesQuery } from '../utils/action-presets'
import { NODE_CATEGORIES, NODE_REGISTRY } from '../node-registry'
import { PaletteItem } from './palette-item'

const { Accordion, AccordionItem, AccordionTrigger, AccordionContent,
    Sheet, SheetContent, SheetHeader, SheetTitle, SheetTrigger } = ui

export function NodePalette() {
    const { isDesktop } = useMediaQuery()
    const collapsed = useStudioStore((s) => s.isPaletteCollapsed)
    const togglePalette = useStudioStore((s) => s.togglePalette)
    const pendingEdge = useStudioStore((s) => s.pendingEdgeInsertId)
    const setPendingEdge = useStudioStore((s) => s.setPendingEdgeInsert)
    const [open, setOpen] = useState(false)

    if (!isDesktop) {
        const close = () => {
            setOpen(false)
            setPendingEdge(null)
        }
        return (
            <Sheet open={open || !!pendingEdge} onOpenChange={(next) => next ? setOpen(true) : close()}>
                <SheetTrigger asChild>
                    <button type="button" className={`${QUIET_BUTTON} es-raised absolute left-3 top-3 z-10 h-9 bg-brand-main-800`}>
                        <Plus aria-hidden /> Add node
                    </button>
                </SheetTrigger>
                <SheetContent side="left" className="w-[min(22rem,100%)] gap-0" aria-describedby={undefined}>
                    <SheetHeader><SheetTitle>Nodes</SheetTitle></SheetHeader>
                    <PaletteContents onAdded={close} />
                </SheetContent>
            </Sheet>
        )
    }

    return (
        <div className={`flex h-full shrink-0 flex-col border-r border-[var(--es-edge)] motion-safe:transition-[width] duration-200 ${collapsed ? 'w-10' : 'w-[clamp(240px,21vw,300px)]'}`}>
            {collapsed ? (
                <div className="flex flex-col items-center pt-3">
                    <QuietIconButton label="Expand palette" icon={<PanelLeftOpen className="size-4" />} onClick={togglePalette} />
                </div>
            ) : (
                <PaletteContents onCollapse={() => { setPendingEdge(null); togglePalette() }} />
            )}
        </div>
    )
}

export function PaletteContents({ onAdded, onCollapse, picker }: { onAdded?: () => void; onCollapse?: () => void; picker?: boolean }) {
    const pendingEdge = useStudioStore((s) => s.pendingEdgeInsertId)
    const setPendingEdge = useStudioStore((s) => s.setPendingEdgeInsert)
    const editingEdge = useStudioStore((s) => picker
        ? s.edges.some((e) => e.source === s.handlePickerState?.nodeId && (e.sourceHandle || 'out') === s.handlePickerState?.handleId)
        : !!s.pendingEdgeInsertId)
    const nodes = useStudioStore((s) => s.nodes)
    const { data, isSuccess } = useConfiguredProviders()
    const [query, setQuery] = useState('')
    const [section, setSection] = useState('Nodes')
    const search = query.trim()
    const across = section === 'Nodes' && search.length > 1
    const showActions = section === 'Actions' || across
    const showTools = section === 'MCP' || across
    const catalog = useWorkflowActions(showActions)
    const tools = useFederatedTools(undefined, showTools)
    const servers = useMcpServers(undefined, showTools)
    const server = (id: string) => servers.data?.find((s) => s.id === id)
    const categories = section !== 'Nodes' ? [] : NODE_CATEGORIES.map((cat) => ({
        ...cat,
        nodes: cat.nodes.filter((node) => {
            if ((picker || editingEdge) && !node.handles.some((h) => h.type === 'target')) return false
            if (editingEdge && !node.handles.some((h) => h.type === 'source')) return false
            if (node.maxInstances && nodes.filter((n) => n.data.nodeType === node.type).length >= node.maxInstances) return false
            return matchesQuery(search, cat.label, node.label, node.description ?? '')
        }),
    })).filter((cat) => cat.nodes.length > 0)
    const actions = !showActions ? [] : (catalog.data ?? []).filter((action) => matchesQuery(search, action.category, action.method, actionLabel(action.method)))
    const groups = [...new Set(actions.map((a) => a.category))]
    const connected = !showTools ? [] : (tools.data ?? []).filter((tool) => server(tool.serverId)?.enabled !== false && matchesQuery(search, tool.name, server(tool.serverId)?.name ?? '', tool.description ?? ''))
    const empty = !categories.length && !groups.length && !connected.length
    const loading = (showTools && tools.isLoading) || (showActions && catalog.isLoading)
    const error = section === 'Actions' ? catalog.error : section === 'MCP' ? tools.error : null

    return <>
        <div className="px-3 py-2 es-rule-b">
            <div className="flex items-center justify-between gap-1.5">
                <InputWithIcon autoFocus={!!picker || !!pendingEdge} type="search" value={query}
                    onChange={(e) => setQuery(e.target.value)} aria-label="Search nodes"
                    placeholder={section === 'Nodes' ? 'Find a step or action' : section === 'MCP' ? 'Find a tool' : 'Find an action'}
                    className="w-full" icon={<Search className="size-4 text-brand-main-400" />} />
                {onCollapse && <QuietIconButton label="Collapse palette" icon={<PanelLeftClose className="size-4" />} onClick={onCollapse} />}
            </div>
            <div className="mt-2 flex gap-0.5" role="group" aria-label="Browse steps">
                {['Nodes', 'Actions', 'MCP'].map((label) => <button key={label} type="button"
                    aria-pressed={section === label} onClick={() => setSection(label)}
                    className={QUIET_BUTTON + ' h-7 min-w-0 flex-1 justify-center px-1 text-xs aria-pressed:bg-[var(--es-press)] aria-pressed:text-brand-main-50'}>
                    {label}
                </button>)}
            </div>
        </div>
        {pendingEdge && !picker && <div className="flex items-center justify-between gap-2 bg-[var(--es-press)] px-3 py-1.5 es-rule-b">
            <span className="text-xs text-brand-main-100">Insert between steps</span>
            <QuietIconButton label="Cancel insert" icon={<X className="size-3.5" />} onClick={() => setPendingEdge(null)} />
        </div>}
        <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
            {empty && (loading ? <p role="status" className="p-4 text-xs text-brand-main-400">Loading steps…</p>
                : error ? <ListEmpty compact icon={Plug} title="Could not load steps">{error.message}</ListEmpty>
                : section === 'MCP' && !search ? <ListEmpty compact icon={Plug} title="No connected tools">Register an MCP server and discover its tools in Gateway.</ListEmpty>
                : <ListEmpty compact icon={SearchX} title="No matching steps">Try a different name or category.</ListEmpty>)}
            <Accordion key={section + (search ? 'search' : 'all')} type="multiple" defaultValue={NODE_CATEGORIES.map((cat) => cat.category)}>
                {categories.map((cat) => (
                    <AccordionItem key={cat.category} value={cat.category} className="border-b border-[var(--es-edge)] last:border-b-0">
                        <AccordionTrigger className="px-4 py-2 text-xs font-medium text-brand-main-300 hover:no-underline hover:text-brand-main-100">
                            {cat.label}
                        </AccordionTrigger>
                        <AccordionContent className="pb-0">
                            <div className="flex flex-col">
                                {cat.nodes.map((meta) => <PaletteItem key={meta.type} meta={meta} picker={picker} onAdded={onAdded} />)}
                                {cat.category === 'ai' && isSuccess && !data.providers.some((p) => p.isActive) && (
                                    <ListEmpty compact icon={Plug} title="No providers">
                                        Connect a provider in Gateway under Providers.
                                    </ListEmpty>
                                )}
                            </div>
                        </AccordionContent>
                    </AccordionItem>
                ))}
            </Accordion>
            {groups.map((group) => <div key={group} className="border-b border-[var(--es-edge)] pb-1">
                <div className="px-4 py-2 text-xs font-medium text-brand-main-300">{group}</div>
                {actions.filter((a) => a.category === group).map((a) => <PaletteItem key={a.id}
                    meta={{ ...NODE_REGISTRY.workspace, label: actionLabel(a.method), description: [a.method, a.permission].filter(Boolean).join(' · ') }}
                    preset={{ type: 'workspace', action: a.id }} picker={picker} onAdded={onAdded} />)}
            </div>)}
            {!!connected.length && <div className="px-4 py-2 text-xs font-medium text-brand-main-300">Connected tools</div>}
            {connected.map((tool) => <PaletteItem key={tool.serverId + '/' + tool.name}
                meta={{ ...NODE_REGISTRY.mcpTool, label: tool.name, description: tool.description }} detail={server(tool.serverId)?.name ?? tool.serverId}
                preset={{ type: 'mcpTool', toolName: tool.name, serverId: tool.serverId }} picker={picker} onAdded={onAdded} />)}
        </div>
    </>
}
