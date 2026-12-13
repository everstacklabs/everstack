import { useState } from 'react'
import { PanelLeftClose, PanelLeftOpen, Plug, Plus, Search, SearchX, X } from 'lucide-react'
import { ui, useMediaQuery } from '@everstack/ui'
import { InputWithIcon } from '@everstack/ui/components'
import { useStudioStore } from '@/stores/studio-store'
import { useConfiguredProviders } from '@/hooks/vault/use-providers'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { QuietIconButton, QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { NODE_CATEGORIES } from '../node-registry'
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
        <div className={`flex h-full shrink-0 flex-col border-r border-[var(--es-edge)] motion-safe:transition-[width] duration-200 ${collapsed ? 'w-10' : 'w-[340px]'}`}>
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

function PaletteContents({ onAdded, onCollapse }: { onAdded?: () => void; onCollapse?: () => void }) {
    const pendingEdge = useStudioStore((s) => s.pendingEdgeInsertId)
    const setPendingEdge = useStudioStore((s) => s.setPendingEdgeInsert)
    const { data, isSuccess } = useConfiguredProviders()
    const [query, setQuery] = useState('')
    const search = query.trim().toLowerCase()
    const categories = NODE_CATEGORIES.map((cat) => ({
        ...cat,
        nodes: cat.nodes.filter((node) => `${cat.label} ${node.label}`.toLowerCase().includes(search)),
    })).filter((cat) => cat.nodes.length > 0)

    return (
        <>
            <div className="flex items-center justify-between px-3 py-2 gap-1.5 es-rule-b">
                <InputWithIcon
                    value={query}
                    onChange={(e) => setQuery(e.target.value)}
                    aria-label="Search nodes"
                    placeholder="Search nodes"
                    className="w-full"
                    icon={<Search className="text-brand-main-400 size-4" />}
                />
                {onCollapse && (
                    <QuietIconButton label="Collapse palette" icon={<PanelLeftClose className="size-4" />} onClick={onCollapse} />
                )}
            </div>
            {pendingEdge && (
                <div className="flex items-center justify-between gap-2 bg-[var(--es-press)] px-3 py-1.5 es-rule-b">
                    <span className="text-xs text-brand-main-100">Select a node to insert on the edge</span>
                    <QuietIconButton label="Cancel insert" icon={<X className="size-3.5" />} onClick={() => setPendingEdge(null)} />
                </div>
            )}
            <div className="min-h-0 flex-1 overflow-y-auto">
                {categories.length === 0 && (
                    <ListEmpty compact icon={SearchX} title="No matching nodes">Try another name or category.</ListEmpty>
                )}
                <Accordion key={search ? 'search' : 'all'} type="multiple" defaultValue={NODE_CATEGORIES.map((cat) => cat.category)}>
                    {categories.map((cat) => (
                        <AccordionItem key={cat.category} value={cat.category} className="border-b border-[var(--es-edge)] last:border-b-0">
                            <AccordionTrigger className="px-4 py-2 text-xs font-medium text-brand-main-300 hover:no-underline hover:text-brand-main-100">
                                {cat.label}
                            </AccordionTrigger>
                            <AccordionContent className="pb-0">
                                <div className="flex flex-col">
                                    {cat.nodes.map((meta) => <PaletteItem key={meta.type} meta={meta} onAdded={onAdded} />)}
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
            </div>
        </>
    )
}
