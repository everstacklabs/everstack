import { createContext, memo, useContext } from 'react'
import { useStore, type NodeProps } from '@xyflow/react'
import { Ellipsis, Play, Settings2 } from 'lucide-react'
import { useExecutionStore } from '@/stores/execution-store'
import { useStudioStore } from '@/stores/studio-store'
import { isResource, owner } from '../utils/agent-bindings'
import { connectorStatus } from '../testing/agent-trace'
import type { StudioNode } from '../types'
import { NodeFace } from './node-face'
import type { NodeContextMenuState } from './node-context-menu'

export const NodeMenuContext = createContext<((state: NodeContextMenuState) => void) | null>(null)

function StudioNodeComponent({ id, data, selected }: NodeProps<StudioNode>) {
    const editable = useStore((state) => state.nodesConnectable)
    const openMenu = useContext(NodeMenuContext)
    const resource = isResource(data.nodeType)
    const direct = data.nodeType === 'agentTool'
    const connect = useStudioStore((s) => s.connectResource)
    const insert = useStudioStore((s) => s.openHandlePicker)
    const select = useStudioStore((s) => s.selectNode)
    const parent = useStudioStore((s) => resource ? owner(id, s.edges)?.source : undefined)
    const saved = useStudioStore((s) => !!s.workflowId)
    const running = useExecutionStore((s) => s.isExecuting)
    const test = useExecutionStore((s) => s.testThrough)
    const pinned = useExecutionStore((s) => !!s.pinnedOutputs[id])
    const status = useExecutionStore((s) =>
        s.activeNodeId === id ? 'running' : s.errorNodeId === id ? 'failed'
            : s.completedNodeIds.includes(id) ? 'succeeded' : resource ? connectorStatus(s.events, id) : undefined)
    const duration = useExecutionStore((s) => status && !resource ?
        s.events.find((e) => e.nodeId === id && e.durationMs != null)?.durationMs : undefined)
    const testId = !resource ? id : direct && parent ? id : parent
    const testLabel = direct ? 'Test tool' : resource ? 'Test agent' : 'Test here'

    return <NodeFace id={id} data={data} selected={selected} status={status} duration={duration} pinned={pinned}
        onConnect={editable ? connect : undefined} onInsert={editable ? insert : undefined}>
        {editable && <div className="studio-node-actions nodrag nopan" onClick={(e) => e.stopPropagation()}>
            <div className="es-floating rounded-lg" role="group" aria-label="Step actions">
                <button type="button" title={direct ? 'Test tool' : resource ? 'Test agent' : 'Test here'}
                    disabled={!saved || running || !testId} onClick={() => testId && test(testId)}>
                    <Play aria-hidden size={14} /><span className="sr-only">{testLabel} · {data.label}</span>
                </button>
                <button type="button" title="Settings" onClick={() => select(id)}>
                    <Settings2 aria-hidden size={15} /><span className="sr-only">Configure {data.label}</span>
                </button>
                {openMenu && <button type="button" title="More actions"
                    onClick={(e) => {
                        const rect = e.currentTarget.getBoundingClientRect()
                        openMenu({ nodeId: id, x: rect.left, y: rect.bottom })
                    }}><Ellipsis aria-hidden size={16} /><span className="sr-only">More actions for {data.label}</span></button>}
            </div>
        </div>}
    </NodeFace>
}

export default memo(StudioNodeComponent)
