import { useEffect, useState } from 'react'
import { useReactFlow } from '@xyflow/react'
import { Check, Pin, Search, SearchX, TriangleAlert } from 'lucide-react'
import { ui } from '@everstack/ui'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { useExecutionStore } from '@/stores/execution-store'
import { useStudioStore } from '@/stores/studio-store'
import { NODE_REGISTRY } from '../node-registry'
import { isResource, owner, resourceSummary } from '../utils/agent-bindings'
import { designFor, nodeSize } from '../utils/node-geometry'
import type { StudioNode } from '../types'
import { nodeHint, nodeTone } from './node-appearance'

const { Dialog, DialogTrigger, DialogContent, DialogTitle, DialogDescription, Command, CommandInput, CommandList, CommandEmpty, CommandItem } = ui

function FinderResults({ close }: { close: () => void }) {
    const nodes = useStudioStore((s) => s.nodes)
    const edges = useStudioStore((s) => s.edges)
    const selected = useStudioStore((s) => s.selectNode)
    const design = useStudioStore((s) => designFor(s.viewport.nodeDesign))
    const pinned = useExecutionStore((s) => s.pinnedOutputs)
    const error = useExecutionStore((s) => s.errorNodeId)
    const completed = useExecutionStore((s) => s.completedNodeIds)
    const { setCenter } = useReactFlow<StudioNode>()

    function locate(node: StudioNode) {
        close()
        const { width, mainHeight } = nodeSize(node, design, edges)
        void setCenter(node.position.x + width / 2, node.position.y + mainHeight / 2, { zoom: 1 })
        selected(node.id)
    }

    return <Command className="rounded-none bg-transparent text-brand-main-50 [&_[data-slot=command-input-wrapper]]:px-4">
        <CommandInput placeholder="Find a step, model, skill or tool…" aria-label="Find in workflow" />
        <CommandList className="max-h-[min(440px,60vh)] scroll-py-1 p-1.5">
            <CommandEmpty className="py-0"><ListEmpty compact icon={SearchX} title="No matching steps" /></CommandEmpty>
            {nodes.map((node) => {
                const { id, data } = node
                const { label, nodeType, config } = data
                const meta = NODE_REGISTRY[nodeType]
                const parentId = owner(id, edges)?.source
                const parent = parentId && nodes.find((n) => n.id === parentId)?.data.label
                const hint = isResource(nodeType) ? resourceSummary(nodeType, config) : nodeHint(data)
                const detail = Array.from(new Set([parent, meta.label, hint].filter((v) => v && v !== label))).join(' · ')
                const status = id === error ? 'Failed' : completed.includes(id) ? 'Completed' : ''
                return <CommandItem key={id} value={id}
                    keywords={[label, detail, status, pinned[id] ? 'Pinned' : '']}
                    className="gap-3 rounded-md px-3 py-2 text-brand-main-50 data-[selected=true]:bg-[var(--es-hover)] data-[selected=true]:text-brand-main-50"
                    onSelect={() => locate(node)}>
                    <meta.Icon aria-hidden className="size-4" style={{ color: nodeTone(nodeType) }} />
                    <span className="min-w-0 flex-1">
                        <span className="block truncate text-sm font-medium">{label}</span>
                        {detail && <span className="block truncate text-xs text-brand-main-400">{detail}</span>}
                    </span>
                    {pinned[id] && <Pin aria-label="Pinned" className="size-3.5 text-brand-main-300" />}
                    {status && (id === error ? <TriangleAlert aria-label={status} className="size-3.5 text-danger" />
                        : <Check aria-label={status} className="size-3.5 text-success" />)}
                </CommandItem>
            })}
        </CommandList>
    </Command>
}

export function FindNode() {
    const [open, setOpen] = useState(false)
    useEffect(() => {
        const shortcut = (event: KeyboardEvent) => {
            if (event.key !== '/' || event.altKey || event.metaKey || event.ctrlKey || event.defaultPrevented || event.isComposing) return
            if ((event.target as HTMLElement)?.closest('input, textarea, select, [contenteditable], [role="dialog"], [role="menu"], [role="combobox"]')) return
            event.preventDefault()
            setOpen(true)
        }
        window.addEventListener('keydown', shortcut)
        return () => window.removeEventListener('keydown', shortcut)
    }, [])
    return <Dialog open={open} onOpenChange={setOpen}>
        <DialogTrigger asChild>
            <button type="button" title="Find in workflow (/)" aria-label="Find in workflow" aria-keyshortcuts="/"
                className="grid size-8 shrink-0 place-items-center text-brand-main-300 hover:bg-[var(--es-hover)] hover:text-brand-main-50">
                <Search aria-hidden className="size-3.5" />
            </button>
        </DialogTrigger>
        <DialogContent showCloseButton={false} className="es-floating top-[15vh] translate-y-0 gap-0! overflow-hidden p-0!">
            <DialogTitle className="sr-only">Find in workflow</DialogTitle>
            <DialogDescription className="sr-only">Select a step to locate it on the canvas and open its settings.</DialogDescription>
            <FinderResults close={() => setOpen(false)} />
        </DialogContent>
    </Dialog>
}
