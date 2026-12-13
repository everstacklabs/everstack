import type { AgentConfig, AgentResourceType, AutomationConfigs, StudioEdge, StudioNode, StudioNodeType } from '../types'
import { getDefaultConfig, NODE_REGISTRY } from '../node-registry'

// Matches internal/workflows/contract.AgentPort.
export const MAX_AGENT_ATTACHMENTS = 32
export const ports = [
    { id: 'ai:model', label: 'Model', type: 'agentModel', side: 'left', row: 0, many: false },
    { id: 'ai:fallback', label: 'Fallback', type: 'agentModel', side: 'left', row: 1, many: false },
    { id: 'ai:memory', label: 'Memory', type: 'agentMemory', side: 'left', row: 2, many: false },
    { id: 'ai:tool', label: 'Tools', type: 'agentTool', side: 'right', row: 0, many: true },
    { id: 'ai:skill', label: 'Skills', type: 'agentSkill', side: 'right', row: 1, many: true },
    { id: 'ai:output', label: 'Output', type: 'agentOutput', side: 'right', row: 2, many: false },
] as const
export type AgentPort = (typeof ports)[number]
export type PortId = AgentPort['id']
export const agentPort = (handle?: string | null) => ports.find((p) => p.id === handle)
export const isResource = (type: StudioNodeType): type is AgentResourceType => NODE_REGISTRY[type]?.category === 'agentResource'

export function owner(id: string, edges: StudioEdge[]) {
    return edges.find((e) => e.target === id && agentPort(e.sourceHandle))
}

export function newResource(node: StudioNode, port: AgentPort, id: string, edges: StudioEdge[]): StudioNode {
    const cfg = node.data.config as AgentConfig
    const settings = getDefaultConfig(port.type)
    const primary = port.id === 'ai:model'
    const label = port.id === 'ai:fallback' ? 'Fallback model' : NODE_REGISTRY[port.type].label
    if (primary) Object.assign(settings, { model: cfg.useInline ? cfg.inlineAgent?.model || '' : cfg.agentModel || '' })
    if (port.id === 'ai:memory' && cfg.memoryEnabled) Object.assign(settings, {
        mode: 'vector', collection: cfg.memoryCollection, topK: cfg.memoryTopK, minScore: cfg.memoryMinScore, storeResponses: cfg.memoryStoreResponses,
    })
    const occupied = edges.filter((e) => e.source === node.id && e.sourceHandle === port.id).length
    return {
        id, type: 'studioNode', position: { ...node.position },
        data: { label: occupied ? label + ' ' + (occupied + 1) : label, nodeType: port.type, config: settings, isConfigured: false },
    }
}

function caption(value: unknown, fallback: string): string {
    return typeof value === 'string' && value.trim() ? value : fallback
}

export function resourceSummary(type: AgentResourceType, config: StudioNode['data']['config']): string {
    switch (type) {
        case 'agentModel': return caption((config as AutomationConfigs['agentModel']).model, 'Select model')
        case 'agentMemory': {
            const m = config as AutomationConfigs['agentMemory']
            if (m.mode === 'vector') return caption(m.collection, 'Select collection')
            if (!Number.isInteger(m.turns) || m.turns < 1) return 'Recent turns'
            return m.turns === 1 ? '1 recent turn' : m.turns + ' recent turns'
        }
        case 'agentSkill': return caption((config as AutomationConfigs['agentSkill']).name, 'Select skill')
        case 'agentTool': return caption((config as AutomationConfigs['agentTool']).name, 'Configure tool')
        case 'agentOutput': {
            const schema = (config as AutomationConfigs['agentOutput']).schema
            if (schema?.type === 'array') return 'JSON array'
            const count = Object.keys(schema?.properties ?? {}).length
            return count + (count === 1 ? ' JSON field' : ' JSON fields')
        }
    }
}
