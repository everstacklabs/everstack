import { replayBlock } from '@/lib/replay-privacy'
import { useMemo, useState } from 'react'
import { Background, BackgroundVariant, ReactFlow, ReactFlowProvider, useReactFlow } from '@xyflow/react'
import { Columns2, LayoutGrid, List, Maximize2, Minus, Plus } from 'lucide-react'
import { ui } from '@everstack/ui'
import { Segmented } from '@everstack/ui/rows'
import { useStudioStore } from '@/stores/studio-store'
import { starters } from '../starters'
import type { NodeDesign, StudioEdge, StudioNode } from '../types'
import { arrangeGraph } from '../utils/arrange'
import { designFor } from '../utils/node-geometry'
import { InitialView } from './initial-view'
import { DesignContext } from './node-appearance'
import ReadOnlyStudioNode from './read-only-studio-node'
import { ReadOnlyStudioEdge } from './read-only-studio-edge'

const { Button, Dialog, DialogContent, DialogDescription, DialogTitle, DialogTrigger } = ui
const layouts = [
    { value: 'compact', label: 'Compact', icon: <List aria-hidden />, title: 'Smaller steps for large workflows' },
    { value: 'flow', label: 'Stack', icon: <Columns2 aria-hidden />, title: 'Steps across the top with resources beside their agent' },
    { value: 'cards', label: 'Cards', icon: <LayoutGrid aria-hidden />, title: 'Vertical steps with configuration details' },
] as const
const nodeTypes = { studioNode: ReadOnlyStudioNode }
const edgeTypes = { studioEdge: ReadOnlyStudioEdge }
const fit = { padding: .16, maxZoom: 1, minZoom: .08 }

export function PreviewControls() {
    const { zoomIn, zoomOut, fitView } = useReactFlow()
    return <div className="es-floating absolute bottom-4 left-4 z-10 flex rounded-lg p-0.5">
        <Button size="icon" variant="ghost" className="size-7" aria-label="Zoom out preview" onClick={() => zoomOut()}><Minus /></Button>
        <Button size="icon" variant="ghost" className="size-7" aria-label="Zoom in preview" onClick={() => zoomIn()}><Plus /></Button>
        <Button size="icon" variant="ghost" className="size-7" aria-label="Fit preview" onClick={() => fitView(fit)}><Maximize2 /></Button>
    </div>
}

function LayoutPreview({ onClose }: { onClose: () => void }) {
    const current = useStudioStore((s) => designFor(s.viewport.nodeDesign))
    const nodes = useStudioStore((s) => s.nodes)
    const edges = useStudioStore((s) => s.edges)
    const arrange = useStudioStore((s) => s.arrange)
    const [design, setDesign] = useState<NodeDesign>(current)
    const [showExample, setShowExample] = useState(!nodes.length)
    const example = useMemo(() => starters().find((item) => item.id === 'triage')!, [])
    const previewNodes = showExample ? example.nodes : nodes
    const previewEdges = showExample ? example.edges : edges
    const layout = useMemo(() => arrangeGraph(previewNodes, previewEdges, design)
        ?.map(({ id, data, position }) => ({ id, data, position, type: 'studioNode' })), [previewNodes, previewEdges, design])
    const same = current === design
    const [invalid, setInvalid] = useState(false)

    return <>
        <header className="flex flex-wrap items-center justify-between gap-3 px-5 py-4 pr-12 es-rule-b">
            <div>
                <DialogTitle className="text-base font-medium tracking-tight">Node layout</DialogTitle>
                <DialogDescription className="sr-only">Compare layouts before moving any steps on the canvas.</DialogDescription>
            </div>
            <Segmented<NodeDesign> label="Layout" options={layouts} value={design} onChange={setDesign} />
        </header>
        <div className="relative min-h-0 min-w-0 overflow-hidden bg-brand-main-950 light:bg-brand-main-900" aria-label="Layout preview">
            {layout ? <DesignContext.Provider value={design}>
                <ReactFlowProvider key={design + showExample}>
                    <ReactFlow<StudioNode, StudioEdge> {...replayBlock} defaultNodes={layout} defaultEdges={previewEdges}
                        nodeTypes={nodeTypes} edgeTypes={edgeTypes} minZoom={.08} maxZoom={2}
                        nodesDraggable={false} nodesConnectable={false} elementsSelectable={false}
                        deleteKeyCode={null} proOptions={{ hideAttribution: true }}>
                        <InitialView responsive minZoom={.08} />
                        <Background id="studio-layout" variant={BackgroundVariant.Dots} gap={20} size={1} color="var(--es-edge-strong)" />
                    </ReactFlow>
                    <PreviewControls />
                </ReactFlowProvider>
            </DesignContext.Provider> :
                <p role="alert" className="p-5 text-sm text-brand-main-200">Remove cycles or duplicate connections to preview this layout.</p>}
            {nodes.length > 0 && <Button size="sm" variant="outline" className="absolute top-4 left-4 z-10 bg-brand-main-900"
                onClick={() => setShowExample(!showExample)}>{showExample ? 'Show my workflow' : 'Show agent example'}</Button>}
        </div>
        <footer className="flex flex-wrap items-center gap-3 border-t border-[var(--es-edge)] px-5 py-3">
            <p aria-live="polite" className="mr-auto text-xs text-brand-main-300">
                {invalid ? 'Remove cycles or duplicate connections first.' : showExample
                    ? 'Only the layout is applied. The example stays here.'
                    : 'Applying a layout moves your nodes. You can undo this.'}
            </p>
            <Button variant="outline" size="sm" onClick={onClose}>Cancel</Button>
            <Button size="sm" disabled={!layout || same} onClick={() => {
                if (arrange(design)) onClose()
                else setInvalid(true)
            }}>Apply layout</Button>
        </footer>
    </>
}

export function NodeLayout() {
    const [open, setOpen] = useState(false)
    const design = useStudioStore((s) => designFor(s.viewport.nodeDesign))
    const current = layouts.find((l) => l.value === design)!
    return <Dialog open={open} onOpenChange={setOpen}>
        <DialogTrigger asChild>
            <button type="button" aria-label="Node layout" title="Change node layout"
                className="flex h-8 shrink-0 items-center gap-1.5 px-2.5 text-xs font-medium text-brand-main-200 hover:bg-[var(--es-hover)] hover:text-brand-main-50 [&_svg]:size-3.5">
                {current.icon}<span className="hidden @min-[395px]:inline">{current.label}</span>
            </button>
        </DialogTrigger>
        <DialogContent className="h-[min(86dvh,920px)] w-[calc(100vw-2rem)] max-w-[1240px]! grid-rows-[auto_minmax(0,1fr)_auto] overflow-hidden gap-0! p-0!">
            <LayoutPreview onClose={() => setOpen(false)} />
        </DialogContent>
    </Dialog>
}
