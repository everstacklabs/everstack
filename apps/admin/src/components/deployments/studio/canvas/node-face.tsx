import { replayBlock } from '@/lib/replay-privacy'
import { SECTION_CARD_CLASS } from '@everstack/ui/rows'
import { useContext, useEffect, useMemo, useRef, type CSSProperties, type ReactNode } from 'react'
import { Handle, Position, useNodeConnections, useUpdateNodeInternals, type NodeProps } from '@xyflow/react'
import { Check, History, LoaderCircle, Pin, X } from 'lucide-react'
import { getNodeHandles, NODE_REGISTRY } from '../node-registry'
import type { HandleDef, StudioNode } from '../types'
import type { CallStatus } from '../testing/agent-trace'
import { isResource, type PortId } from '../utils/agent-bindings'
import { nodeExtent, TERMINALS, STACK_ROW, STACK_INSET, stackRows } from '../utils/node-geometry'
import { ResourceVisibilityContext } from './resource-visibility'
import { AgentBody, AgentResourceNode } from './agent-node'
import { DesignContext, nodeHint, nodeTone } from './node-appearance'
import { NodeMark } from './node-art'
import { useVersionDiffContext } from './version-diff-context'
import './node-face.css'

interface FaceProps extends Pick<NodeProps<StudioNode>, 'id' | 'data' | 'selected'> {
    status?: CallStatus
    duration?: number
    pinned?: boolean
    onConnect?: (id: string, port: PortId) => void
    onInsert?: (node: string, handle: string, at: { x: number; y: number }) => void
    children?: ReactNode
}

function OutputHandle({ id, handle, index, count, height, onInsert }: Pick<FaceProps, 'id' | 'onInsert'> & {
    handle: HandleDef
    index: number
    count: number
    height: number
}) {
    const down = useRef<{ x: number; y: number; time: number } | null>(null)
    const flow = useContext(DesignContext) === 'flow'
    const linked = useNodeConnections({ handleType: 'source', handleId: handle.id }).length > 0
    const offset = (index + 1) / (count + 1)
    const title = 'Add step' + (count > 1 ? ' on ' + (handle.label || handle.id) : '')
    return <Handle id={handle.id} type="source" position={flow ? Position.Right : Position.Bottom}
        className="studio-jack" data-linked={linked} data-route={handle.id}
        style={flow ? { top: height * offset } : { left: offset * 100 + '%' }}
        isConnectable={!!onInsert}
        role={onInsert ? 'button' : undefined} tabIndex={onInsert ? 0 : undefined}
        aria-label={onInsert ? title : undefined} title={onInsert ? title : undefined}
        onKeyDown={(e) => {
            if (!onInsert || (e.key !== 'Enter' && e.key !== ' ')) return
            e.stopPropagation()
            e.preventDefault()
            const rect = e.currentTarget.getBoundingClientRect()
            onInsert(id, handle.id, { x: rect.right, y: rect.bottom })
        }}
        onMouseDown={(e) => {
            if (e.button === 0) down.current = { x: e.clientX, y: e.clientY, time: Date.now() }
        }}
        onMouseUp={(e) => {
            const start = down.current
            down.current = null
            if (!start || !onInsert || Date.now() - start.time > 300) return
            if (Math.hypot(e.clientX - start.x, e.clientY - start.y) < 5) {
                e.stopPropagation()
                onInsert(id, handle.id, { x: e.clientX, y: e.clientY })
            }
        }}
        onClick={(e) => e.stopPropagation()}>
        {count > 1 && <span className="studio-route">{handle.label || handle.id}</span>}
    </Handle>
}

function RunBadge({ status, duration, pinned }: Pick<FaceProps, 'status' | 'duration' | 'pinned'>) {
    if (!status && !pinned) return null
    const Icon = status === 'succeeded' ? Check : status === 'running' ? LoaderCircle : X
    const elapsed = duration == null ? '' : duration >= 1000 ? (duration / 1000).toFixed(1) + 's' : duration + 'ms'
    const label = [pinned ? 'Pinned test output' : '', status, elapsed].filter(Boolean).join(' · ')
    return <div className="studio-run-badge" title={label} role="img" aria-label={label}>
        {pinned && <Pin aria-hidden size={12} />}
        {status && <Icon aria-hidden size={13} strokeWidth={2.5} className={status === 'running' ? 'motion-safe:animate-spin' : ''} />}
        {elapsed}
    </div>
}

// Shared by the editor, design inspector, version history and generated workflows.
// Read-only previews never subscribe to the draft or the current test session.
export function NodeFace({ id, data, selected, status, duration, pinned, onConnect, onInsert, children }: FaceProps) {
    const design = useContext(DesignContext)
    const flow = design === 'flow'
    const diff = useVersionDiffContext()
    const changed = diff.activeVersion !== null && diff.nodeIds.has(id)
    const { nodeType, config, label } = data
    const meta = NODE_REGISTRY[nodeType] ?? NODE_REGISTRY.start
    const resource = isResource(nodeType)
    const agent = nodeType === 'agent'
    const terminal = TERMINALS.has(nodeType)
    const handles = useMemo(() => getNodeHandles(nodeType, config), [nodeType, config])
    const outputs = handles.filter((h) => h.type === 'source')
    const branches = outputs.length > 1
    const links = useNodeConnections({ handleType: 'source' })
    const visibility = useContext(ResourceVisibilityContext)
    const collapsed = !!visibility?.collapsed.has(id)
    const rows = agent && flow && !collapsed ? stackRows(id, links) : undefined
    const { width, height, mainHeight } = nodeExtent(nodeType, outputs.length, design, rows)
    const update = useUpdateNodeInternals()
    const keys = JSON.stringify([handles.map((h) => h.id), agent && flow && links.map((e) => e.sourceHandle)])
    useEffect(() => { update(id) }, [id, keys, update, design, nodeType, collapsed])
    const hint = data.preview ? data.isConfigured ? '' : 'Needs setup' : nodeHint(data)
    const title = label || meta.label
    const detail = design === 'cards' && !terminal && !branches && !!hint
    const subtitle = detail ? meta.label : hint || meta.label
    const style = { width, height, '--node-tone': nodeTone(nodeType), '--stack-inset': STACK_INSET + 'px', '--stack-row': STACK_ROW + 'px', '--studio-main-h': mainHeight + 'px' } as CSSProperties

    return <div className="evs-studio-node" data-design={design} data-kind={nodeType}
        data-shape={agent ? 'agent' : resource ? 'resource' : terminal ? 'terminal' : 'step'}
        data-branches={branches} data-selected={selected} data-status={status} data-changed={changed}
        data-editable={!!onInsert} style={style}>
        <div className={SECTION_CARD_CLASS + ' studio-shell'}>
            {children}
            {resource ? <AgentResourceNode id={id} data={data} onConnect={onConnect} /> : <>
                {handles.filter((h) => h.type === 'target').map((h) => (
                    <Handle key={h.id} id={h.id} type="target" position={flow ? Position.Left : Position.Top}
                        className="studio-jack" isConnectable={!!onInsert} style={flow ? { top: mainHeight / 2 } : undefined} />
                ))}
                {agent ? <AgentBody id={id} data={data} onConnect={onConnect} /> :
                    <div className="studio-step">
                        <NodeMark data={data} />
                        <div className="studio-caption">
                            <div className="studio-node-title" {...replayBlock} title={title}>{title}</div>
                            {subtitle !== title && <div className="studio-node-hint text-brand-main-400" {...replayBlock} title={subtitle}>{subtitle}</div>}
                        </div>
                        {detail && <div className="studio-detail text-brand-main-300">
                            <span {...replayBlock} title={hint}>{hint}</span>
                        </div>}
                    </div>}
                {outputs.map((h, index) => <OutputHandle key={h.id} id={id} handle={h} index={index}
                    count={outputs.length} height={mainHeight} onInsert={onInsert} />)}
            </>}
            <RunBadge status={status} duration={duration} pinned={pinned} />
            {changed && <div className="studio-change"><History aria-hidden size={12} />Changed in v{diff.activeVersion}</div>}
        </div>
    </div>
}
