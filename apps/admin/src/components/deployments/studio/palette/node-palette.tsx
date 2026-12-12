import { Icon } from '@iconify/react'
import { Search, ui } from '@everstack/ui'
import { NODE_CATEGORIES } from '../node-registry'

const { Accordion, AccordionItem, AccordionTrigger, AccordionContent } = ui
import { PaletteItem } from './palette-item'
import { useStudioStore } from '@/stores/studio-store'
import { InputWithIcon } from '@everstack/ui/components'
import { useCallback, useMemo } from 'react'
import { useConfiguredProviders } from '@/hooks/vault/use-providers'
import { QuietIconButton } from '@/components/layout/shell/toolbar-controls'

export function NodePalette() {
    const isPaletteCollapsed = useStudioStore((s) => s.isPaletteCollapsed)
    const togglePalette = useStudioStore((s) => s.togglePalette)
    const pendingEdgeInsertId = useStudioStore((s) => s.pendingEdgeInsertId)
    const setPendingEdgeInsert = useStudioStore((s) => s.setPendingEdgeInsert)
    const { data: configuredProvidersData } = useConfiguredProviders()
    const hasActiveProviders = useMemo(() => {
        const providers = configuredProvidersData?.providers ?? []
        return providers.some(p => p.isActive)
    }, [configuredProvidersData])

    const handleSearch = useCallback((value: string) => {
        console.log(value)
    }, [])

    const handleCollapse = useCallback(() => {
        setPendingEdgeInsert(null)
        togglePalette()
    }, [setPendingEdgeInsert, togglePalette])

    return (
        <div
            className="flex h-full flex-col border-r border-[var(--es-edge)] transition-all duration-200"
            style={{ width: isPaletteCollapsed ? 40 : 340 }}
        >
            {isPaletteCollapsed ? (
                <div className="flex flex-col items-center pt-3">
                    <QuietIconButton
                        label="Expand palette"
                        icon={<Icon icon="lucide:panel-right" className="size-4" />}
                        onClick={handleCollapse}
                    />
                </div>
            ) : (
                <>
                    <div className="flex items-center justify-between px-3 py-2 gap-1.5 es-rule-b">
                        <InputWithIcon
                            onChange={(e) => handleSearch(e.target.value)}
                            placeholder="Search nodes"
                            className="w-full"
                            icon={<Search className="text-brand-main-400 size-4" />}
                        />
                        <QuietIconButton
                            label="Collapse palette"
                            icon={<Icon icon="lucide:panel-left" className="size-4" />}
                            onClick={handleCollapse}
                        />
                    </div>
                    {pendingEdgeInsertId && (
                        <div className="flex items-center justify-between gap-2 bg-[var(--es-press)] px-3 py-1.5 es-rule-b">
                            <span className="text-xs text-brand-main-100">
                                Select a node to insert on the edge
                            </span>
                            <QuietIconButton
                                label="Cancel insert"
                                icon={<Icon icon="lucide:x" className="size-3.5" />}
                                onClick={() => setPendingEdgeInsert(null)}
                            />
                        </div>
                    )}
                    <div className="flex-1 overflow-y-auto">
                        <Accordion
                            type="multiple"
                            defaultValue={NODE_CATEGORIES.map((cat) => cat.category)}
                        >
                            {NODE_CATEGORIES.map((cat) => (
                                <AccordionItem
                                    key={cat.category}
                                    value={cat.category}
                                    className="border-b border-[var(--es-edge)] last:border-b-0"
                                >
                                    <AccordionTrigger className="px-4 py-2 text-xs font-medium text-brand-main-300 hover:no-underline hover:text-brand-main-100">
                                        {cat.label}
                                    </AccordionTrigger>
                                    <AccordionContent className="pb-0">
                                        <div className="flex flex-col">
                                            {cat.nodes.map((meta) => (
                                                <PaletteItem
                                                    key={meta.type}
                                                    meta={meta}
                                                />
                                            ))}
                                            {cat.category === 'ai' && !hasActiveProviders && (
                                                <p className="px-4 py-2 text-xs text-brand-main-400">
                                                    No providers configured. Add one in Vault, under LLM providers.
                                                </p>
                                            )}
                                        </div>
                                    </AccordionContent>
                                </AccordionItem>
                            ))}
                        </Accordion>
                    </div>
                </>
            )}
        </div>
    )
}
