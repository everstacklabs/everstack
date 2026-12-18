import { getNodeHandles } from '../node-registry'
import { agentPort, isResource, MAX_AGENT_ATTACHMENTS } from './agent-bindings'
import type { JsonObject } from '@everstack/client'
import type { StudioNode, StudioEdge, StartConfig } from '../types'

// Both Studio tests and draft saves serialize the very same graph. Ignore
// React Flow's transient selection, dragging and DOM measurement state.
export function workflowGraph(nodes: StudioNode[], edges: StudioEdge[]) {
    return {
        nodes: nodes.map(({ id, data, position }) => ({
            id, type: data.nodeType, label: data.label, position,
            config: data.config as JsonObject,
        })),
        edges: edges.map(({ id, source, target, sourceHandle, targetHandle }) => ({
            id, source, target,
            sourceHandle: sourceHandle ?? undefined,
            targetHandle: targetHandle ?? undefined,
        })),
    }
}

export function workflowStart(nodes: StudioNode[]) {
    return nodes.find((node) => node.data.nodeType === 'start')
}

export function workflowResources(nodes: StudioNode[]) {
    return workflowStart(nodes)?.data.config as StartConfig | undefined
}


export function upstream(nodeId: string, edges: StudioEdge[]) {
    const stack = [nodeId]
    const ids = new Set<string>()
    while (stack.length) {
        const current = stack.pop()
        for (const { source, target } of edges) {
            if (target === current && source !== nodeId && !ids.has(source)) {
                ids.add(source)
                stack.push(source)
            }
        }
    }
    return ids
}

// The engine follows one successor per output and rejects cycles. Keep
// multiple incoming branches legal, including joins at Response.
export function validConnection(connection: Pick<StudioEdge, 'source' | 'target' | 'sourceHandle' | 'targetHandle'>, edges: StudioEdge[], nodes?: StudioNode[]) {
    const { source, target, sourceHandle, targetHandle } = connection
    if (source === target) return false
    const port = agentPort(sourceHandle)
    const from = nodes?.find((n) => n.id === source)
    const to = nodes?.find((n) => n.id === target)
    if (nodes && (!from || !to)) return false
    if (port) {
        if (from?.data.nodeType !== 'agent' || to?.data.nodeType !== port.type || targetHandle !== 'binding') return false
        if (edges.some((e) => e.target === target)) return false
        return edges.filter((e) => e.source === source && e.sourceHandle === port.id).length < (port.many ? MAX_AGENT_ATTACHMENTS : 1)
    }
    if (sourceHandle?.startsWith('ai:') || targetHandle === 'binding') return false
    if ((from && isResource(from.data.nodeType)) || (to && isResource(to.data.nodeType))) return false
    if (from && !getNodeHandles(from.data.nodeType, from.data.config)
        .some((h) => h.type === 'source' && h.id === (sourceHandle || 'out'))) return false
    if (to && !getNodeHandles(to.data.nodeType, to.data.config)
        .some((h) => h.type === 'target' && h.id === (targetHandle || 'in'))) return false
    if (edges.some((e) => e.source === source && (e.sourceHandle || 'out') === (sourceHandle || 'out'))) return false
    return !upstream(source, edges).has(target)
}
