import type { StudioNode, StudioEdge, StudioNodeType, NodeConfig } from '../types'
import { getDefaultConfig } from '../node-registry'
import type { WorkflowNode, WorkflowEdge } from '@/server/workflows'

/**
 * Maps a proto node type string to a StudioNodeType.
 * Handles backward compatibility: 'trigger' → 'start'.
 */
function mapNodeType(type: string): StudioNodeType {
    if (type === 'trigger') return 'start'
    return type as StudioNodeType
}

/**
 * Converts proto WorkflowNode[] to StudioNode[].
 */
export function convertProtoNodesToStudio(protoNodes: WorkflowNode[]): StudioNode[] {
    return protoNodes.map((n) => {
        const nodeType = mapNodeType(n.type)
        const defaultCfg = getDefaultConfig(nodeType) as Record<string, unknown>
        const protoCfg = (n.config ?? {}) as Record<string, unknown>
        const config = { ...defaultCfg, ...protoCfg } as NodeConfig

        return {
            id: n.id,
            type: 'studioNode',
            position: { x: n.position?.x ?? 0, y: n.position?.y ?? 0 },
            data: {
                nodeType,
                label: n.label || nodeType,
                config,
                isConfigured: Object.keys(protoCfg).length > 0,
            },
        }
    })
}

/**
 * Converts proto WorkflowEdge[] to StudioEdge[].
 * Sets edge type to 'studioEdge' for custom rendering.
 */
export function convertProtoEdgesToStudio(protoEdges: WorkflowEdge[]): StudioEdge[] {
    return protoEdges.map((e) => ({
        id: e.id,
        source: e.source,
        target: e.target,
        sourceHandle: e.sourceHandle || undefined,
        targetHandle: e.targetHandle || undefined,
        type: 'studioEdge',
    }))
}
