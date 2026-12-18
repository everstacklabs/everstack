import { replayBlock } from '@/lib/replay-privacy'
import { useContext, useState, type CSSProperties } from 'react'
import { Handle, Position, useNodeConnections, useNodesData } from '@xyflow/react'
import { ChevronRight, ChevronsDownUp, ChevronsUpDown, Plus, Unplug } from 'lucide-react'
import type { AgentConfig, AutomationConfigs, StudioNode, StudioNodeData } from '../types'
import { NODE_REGISTRY } from '../node-registry'
import { agentPort, isResource, MAX_AGENT_ATTACHMENTS, ports, resourceSummary, type PortId } from '../utils/agent-bindings'
import { ResourceVisibilityContext } from './resource-visibility'
import { DesignContext, nodeTone } from './node-appearance'
import { modelCaption, NodeMark } from './node-art'

interface Props {
    id: string
    data: StudioNodeData
    onConnect?: (id: string, port: PortId) => void
}

export function AgentBody({ id, data, onConnect }: Props) {
    const design = useContext(DesignContext)
    const flow = design === 'flow'
    const links = useNodeConnections({ handleType: 'source' })
    const visibility = useContext(ResourceVisibilityContext)
    const collapsed = !!visibility?.collapsed.has(id)
    const resourceCount = links.filter((link) => agentPort(link.sourceHandle)).length
    const foldLabel = collapsed ? 'Show connected cards' : 'Hide connected cards'
    const FoldIcon = collapsed ? ChevronsUpDown : ChevronsDownUp
    const primary = links.find((e) => e.sourceHandle === 'ai:model')
    const resource = useNodesData<StudioNode>(primary?.target ?? '')
    const toolsFull = links.filter((edge) => edge.sourceHandle === 'ai:tool').length >= MAX_AGENT_ATTACHMENTS
    const [dragging, setDragging] = useState(false)
    const config = data.config as AgentConfig
    const model = primary ? (resource?.data.config as AutomationConfigs['agentModel'] | undefined)?.model :
        config.useInline ? config.inlineAgent?.model : config.agentModel
    const hint = data.preview ? (data.isConfigured ? 'Agent' : 'Needs setup') : [config.useInline ? 'Inline' : config.agentName || 'Saved agent', model ? modelCaption(model) : (config.useInline ? 'Choose a model' : '')]
        .filter(Boolean).join(' · ')

    return <div data-studio-agent={id} className="studio-agent" data-dragging={dragging || undefined}
        onDragOver={(e) => {
            if (onConnect && e.dataTransfer.types.includes('application/studio-agent-tool')) setDragging(true)
        }}
        onDragLeave={(e) => {
            if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDragging(false)
        }}
        onDrop={() => setDragging(false)}>
        <div className="studio-agent-heading es-rule-b">
            <NodeMark data={data} />
            <div className="studio-caption">
                <div className="studio-node-title" {...replayBlock} title={data.label}>{data.label}</div>
                <div className="studio-node-hint text-brand-main-400" {...replayBlock} title={hint}>{dragging ? (toolsFull ? 'Tool limit reached' : 'Drop to connect as a tool') : hint}</div>
            </div>
            {visibility && resourceCount > 0 && <button type="button" className="studio-fold nodrag nopan"
                data-dense={resourceCount > 8} aria-expanded={!collapsed} aria-label={foldLabel} title={foldLabel}
                onClick={(e) => { e.stopPropagation(); visibility.toggle(id) }}>
                <FoldIcon size={15} aria-hidden />
            </button>}
        </div>
        <div className="studio-sockets">
            {ports.map((port) => {
                const bound = links.filter((e) => e.sourceHandle === port.id)
                const filled = bound.length > 0
                const left = port.side === 'left'
                const { Icon } = NODE_REGISTRY[port.type]
                const full = port.many && bound.length >= MAX_AGENT_ATTACHMENTS
                const add = !filled || (port.many && !full)
                const action = (full ? 'Review ' : add ? 'Connect ' : 'Edit ') + port.label
                const tip = full ? `${action} · limit of ${MAX_AGENT_ATTACHMENTS} reached`
                    : filled && port.many ? `${action} · ${bound.length} attached` : action
                const position = flow || !left ? Position.Right : Position.Left
                const style: CSSProperties & { '--node-tone': string; '--attached'?: number } = {
                    '--node-tone': nodeTone(port.type),
                    ...(flow ? { '--attached': collapsed ? 1 : Math.max(1, bound.length) } : { gridColumn: left ? 1 : 2, gridRow: port.row + 1 }),
                }
                return <div key={port.id} className="studio-socket" data-side={port.side}
                    data-filled={filled} style={style}>
                    <button type="button" className="nodrag nopan" aria-label={action} title={tip} disabled={!onConnect}
                        onClick={(e) => { e.stopPropagation(); onConnect?.(id, port.id) }}>
                        <Icon size={15} aria-hidden />
                        <span>{port.label}</span>
                        {port.many && filled && <b>{bound.length}</b>}
                        {onConnect && (add ? <Plus aria-hidden size={14} /> : flow && <ChevronRight aria-hidden size={14} />)}
                    </button>
                    <Handle id={port.id} type="source" position={position} className="studio-port"
                        isConnectable={!!onConnect && add} title={tip}
                        onClick={(e) => { e.stopPropagation(); onConnect?.(id, port.id) }} />
                </div>
            })}
        </div>
    </div>
}

export function AgentResourceNode({ data, onConnect }: Props) {
    const binding = useNodeConnections({ handleType: 'target' })[0]
    const design = useContext(DesignContext)
    if (!isResource(data.nodeType)) return null
    const meta = NODE_REGISTRY[data.nodeType]
    const side = design === 'flow' ? Position.Left : meta.handles[0].position === 'right' ? Position.Right : Position.Left
    const fallback = binding?.sourceHandle === 'ai:fallback'
    const label = data.label === meta.label && fallback ? 'Fallback model' : data.label
    const summary = resourceSummary(data.nodeType, data.config)
    const hint = !binding ? 'Disconnected' : data.preview ? (data.isConfigured ? 'Connected' : 'Needs setup') : label === summary ? meta.label : summary
    return <div className="studio-resource" data-filled={!!binding} {...replayBlock} title={label + ' · ' + hint}>
        <Handle id="binding" type="target" position={side} isConnectable={!!onConnect && !binding} className="studio-port" />
        <NodeMark data={data} />
        <div className="studio-caption">
            <div className="studio-node-title">{label}</div>
            <div className="studio-node-hint text-brand-main-400">{data.nodeType === 'agentModel' ? modelCaption(hint) : hint}</div>
        </div>
        {!binding && <Unplug aria-label="Disconnected" className="studio-unplugged" size={14} />}
    </div>
}
