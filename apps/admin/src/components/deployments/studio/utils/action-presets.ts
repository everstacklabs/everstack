import type { StudioNodeData, StudioNodeType } from '../types'
import { getDefaultConfig, NODE_REGISTRY } from '../node-registry'

export type ActionPreset =
    | { type: 'workspace'; action: string }
    | { type: 'mcpTool'; serverId: string; toolName: string }

export function readPreset(text: string): ActionPreset | undefined {
    if (!text || text.length > 2048) return
    try {
        const value = JSON.parse(text)
        // Only carry identifiers. Dropping external content must never seed
        // an arbitrary config, test settings, or arguments.
        if (value?.type === 'workspace' && typeof value.action === 'string' && /^\/everstack\.[\w.]+\/\w+$/.test(value.action)) {
            return { type: 'workspace', action: value.action }
        }
        if (value?.type === 'mcpTool' && typeof value.serverId === 'string' && typeof value.toolName === 'string' && value.serverId && value.toolName) {
            return { type: 'mcpTool', serverId: value.serverId, toolName: value.toolName }
        }
    } catch { return }
}

export function actionLabel(id: string) {
    const method = id.split('/').pop() ?? id
    return method.replace(/([a-z0-9])([A-Z])/g, '$1 $2').replace(/([A-Z])([A-Z][a-z])/g, '$1 $2')
}

export function initialNodeData(type: StudioNodeType, preset?: ActionPreset): StudioNodeData {
    if (type === 'workspace' && preset?.type === type) return {
        nodeType: type, label: actionLabel(preset.action), config: { action: preset.action, arguments: {} }, isConfigured: true,
    }
    if (type === 'mcpTool' && preset?.type === type) return {
        nodeType: type, label: preset.toolName, config: { serverId: preset.serverId, toolName: preset.toolName, arguments: {} }, isConfigured: true,
    }
    return { nodeType: type, label: NODE_REGISTRY[type].label, config: getDefaultConfig(type), isConfigured: false }
}

export function matchesQuery(query: string, ...fields: string[]) {
    const haystack = fields.join(' ').toLowerCase()
    return query.toLowerCase().trim().split(/\s+/).every((word) => haystack.includes(word))
}
