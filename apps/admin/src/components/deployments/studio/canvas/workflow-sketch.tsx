import { replayBlock } from '@/lib/replay-privacy'
import { useId, useMemo } from 'react'
import { Background, BackgroundVariant, ReactFlow, ReactFlowProvider } from '@xyflow/react'
import '@xyflow/react/dist/style.css'
import { getNodeHandles, NODE_REGISTRY, previewNodeConfig } from '../node-registry'
import type { NodeConfig, StudioEdge, StudioNode, StudioNodeType } from '../types'
import { arrangeGraph } from '../utils/arrange'
import { DesignContext } from './node-appearance'
import { InitialView } from './initial-view'
import ReadOnlyStudioNode from './read-only-studio-node'
import { ReadOnlyStudioEdge } from './read-only-studio-edge'

interface Sketch {
    nodes: { id: string; type: string; label: string; status: string }[]
    edges: {
        id: string; source: string; target: string
        sourceHandle?: string; targetHandle?: string; source_handle?: string; target_handle?: string
    }[]
}

const nodeTypes = { studioNode: ReadOnlyStudioNode }
const edgeTypes = { studioEdge: ReadOnlyStudioEdge }

// The agent API returns a structural summary without any model, tool or
// secret configuration. Infer ports from the edges and hide default values.
function sketch({ nodes, edges }: Sketch) {
    const handles = new Map<string, ReturnType<typeof getNodeHandles>>()
    const steps: StudioNode[] = nodes.map((n, index) => {
        const type = (Object.hasOwn(NODE_REGISTRY, n.type) ? n.type : 'start') as StudioNodeType
        const config = previewNodeConfig(type, n.id, edges) as NodeConfig
        handles.set(n.id, getNodeHandles(type, config))
        return {
            id: n.id, type: 'studioNode', position: { x: 0, y: index * 180 },
            data: {
                nodeType: type, label: n.label || NODE_REGISTRY[type].label,
                config, isConfigured: n.status === 'ready', preview: true,
            },
        }
    })
    const links: StudioEdge[] = edges.map((e) => {
        const source = e.sourceHandle || e.source_handle
        const target = e.targetHandle || e.target_handle
        return {
            id: e.id, type: 'studioEdge', source: e.source, target: e.target,
            sourceHandle: source && source !== 'null' ? source : handles.get(e.source)?.find((h) => h.type === 'source')?.id,
            targetHandle: target && target !== 'null' ? target : handles.get(e.target)?.find((h) => h.type === 'target')?.id,
        }
    })
    return { steps: arrangeGraph(steps, links, 'compact') ?? steps, links }
}

export function WorkflowSketch({ graph, interactive = false }: { graph: Sketch; interactive?: boolean }) {
    const id = useId()
    const { steps, links } = useMemo(() => sketch(graph), [graph])
    return <DesignContext.Provider value="compact">
        <ReactFlowProvider key={JSON.stringify([steps.map((n) => [n.id, n.data.nodeType, n.data.label, n.data.isConfigured]), links])}>
            <ReactFlow {...replayBlock} defaultNodes={steps} defaultEdges={links} nodeTypes={nodeTypes} edgeTypes={edgeTypes}
                nodesDraggable={false} nodesConnectable={false} elementsSelectable={false}
                panOnDrag={interactive} zoomOnScroll={interactive} zoomOnPinch={interactive}
                zoomOnDoubleClick={false} preventScrolling={interactive} minZoom={.05}
                deleteKeyCode={null} proOptions={{ hideAttribution: true }}>
                <InitialView responsive minZoom={.05} />
                <Background id={id} variant={BackgroundVariant.Dots} gap={20} size={1} color="var(--es-edge)" />
            </ReactFlow>
        </ReactFlowProvider>
    </DesignContext.Provider>
}
