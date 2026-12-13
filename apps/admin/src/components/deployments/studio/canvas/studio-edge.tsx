import { useContext } from 'react'
import { EdgeLabelRenderer, useStore, type EdgeProps } from '@xyflow/react'
import { Plus, X } from 'lucide-react'
import { useExecutionStore } from '@/stores/execution-store'
import { useStudioStore } from '@/stores/studio-store'
import { connectorStatus } from '../testing/agent-trace'
import { agentPort } from '../utils/agent-bindings'
import { DesignContext } from './node-appearance'
import { edgePath, ReadOnlyStudioEdge } from './read-only-studio-edge'

export function StudioEdgeComponent(props: EdgeProps) {
    const { id, source, target, sourceHandleId } = props
    const editable = useStore((s) => s.nodesConnectable)
    const hovered = useStudioStore((s) => editable && s.hoveredEdgeId === id)
    const removeEdge = useStudioStore((s) => s.removeEdge)
    const insert = useStudioStore((s) => s.setPendingEdgeInsert)
    const flow = useContext(DesignContext) === 'flow'
    const port = agentPort(sourceHandleId)
    const connection = useExecutionStore((s) => port ? connectorStatus(s.events, target) : undefined)
    const traversed = useExecutionStore((s) => port ? connection === 'succeeded' :
        (s.completedNodeIds.includes(target) || s.activeNodeId === target || s.errorNodeId === target) &&
        s.events.some((e) => e.nodeId === source && e.data?.handle === (sourceHandleId || 'out') &&
            (e.type === 'node.completed' || e.data?.recovered === 'true')))
    const line = <ReadOnlyStudioEdge {...props} connection={connection} traversed={traversed} hovered={hovered} />
    if (!hovered) return line
    const [, x, y] = edgePath(props, flow)
    return <>
        {line}
        <EdgeLabelRenderer>
            <div className="nodrag nopan pointer-events-auto absolute z-50 flex gap-1 rounded-lg bg-brand-main-800 p-0.5 shadow-md ring-1 ring-[var(--es-edge-strong)]"
                style={{ transform: `translate(-50%, -50%) translate(${x}px, ${y}px)` }}
                onClick={(e) => e.stopPropagation()}>
                {!port && <button type="button" onClick={() => insert(id)}
                    className="grid size-6 place-items-center rounded-md text-brand-main-100 hover:bg-[var(--es-press)]"
                    title="Add node" aria-label="Add node">
                    <Plus aria-hidden size={14} />
                </button>}
                <button type="button" onClick={() => removeEdge(id)}
                    className="grid size-6 place-items-center rounded-md text-brand-main-100 hover:bg-danger-solid hover:text-white"
                    title={port ? 'Disconnect resource' : 'Delete edge'} aria-label={port ? 'Disconnect resource' : 'Delete edge'}>
                    <X aria-hidden size={14} />
                </button>
            </div>
        </EdgeLabelRenderer>
    </>
}
