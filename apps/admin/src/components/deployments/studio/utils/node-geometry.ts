import type { NodeDesign, StudioEdge, StudioNode, StudioNodeType } from '../types'
import { ports } from './agent-bindings'
import { getNodeHandles, NODE_REGISTRY } from '../node-registry'

export const DEFAULT_NODE_DESIGN: NodeDesign = 'compact'
export const TERMINALS = new Set<StudioNodeType>(['start', 'response', 'stop'])
export const STACK_ROW = 58
export const STACK_GAP = 64
export const STACK_WIDTH = 202
export const STACK_CHILD = 48
export const STACK_INSET = 10

export function stackRows(id: string, edges: Pick<StudioEdge, 'source' | 'sourceHandle'>[]) {
    return ports.reduce((rows, port) => rows + (port.many
        ? Math.max(1, edges.filter((e) => e.source === id && e.sourceHandle === port.id).length)
        : 1), 0)
}

// Existing positions were authored for a top-to-bottom canvas.
export function designFor(value?: string): NodeDesign {
    return value === 'flow' || value === 'cards' || value === 'compact' ? value : DEFAULT_NODE_DESIGN
}

export function cardSizes(design: NodeDesign) {
    return design === 'compact'
        ? { agent: 260, resource: 164, height: 44, gap: 14, space: 56, step: 206 }
        : { agent: 296, resource: 188, height: 68, gap: 18, space: 76, step: 224 }
}

// Geometry is shared by the renderer, handle placement, auto layout, and
// palette insertion. The main route lines up with the agent heading.
export function nodeExtent(type: StudioNodeType, outputs: number, design: NodeDesign = DEFAULT_NODE_DESIGN, rows: number = ports.length) {
    const resource = NODE_REGISTRY[type]?.category === 'agentResource'
    if (design === 'flow') {
        if (resource) return { width: STACK_WIDTH, height: STACK_CHILD, mainHeight: STACK_CHILD }
        const mainHeight = Math.max(68, outputs * 30 + 12)
        if (type === 'agent') return { width: outputs > 1 ? 308 : 248, height: mainHeight + rows * STACK_ROW + STACK_INSET * 2, mainHeight }
        return { width: outputs > 1 ? 278 : STACK_WIDTH, height: mainHeight, mainHeight }
    }
    const sizes = cardSizes(design)
    if (resource) return { width: sizes.resource, height: sizes.height, mainHeight: sizes.height }
    const compact = design === 'compact'
    const agent = type === 'agent'
    const width = agent ? sizes.agent : Math.max(sizes.step, (outputs + 1) * 64)
    const mainHeight = compact ? (agent ? 132 : 54) : agent ? 184 : TERMINALS.has(type) || outputs > 1 ? 68 : 94
    return { width, height: mainHeight + (outputs > 1 ? compact ? 26 : 32 : 0), mainHeight }
}

export function nodeSize(node: StudioNode, design: NodeDesign, edges: StudioEdge[] = []) {
    const { nodeType, config } = node.data
    return nodeExtent(nodeType, getNodeHandles(nodeType, config).filter((h) => h.type === 'source').length, design,
        nodeType === 'agent' && design === 'flow' ? stackRows(node.id, edges) : undefined)
}

export function availablePosition(nodes: StudioNode[], design: NodeDesign, type: StudioNodeType, start: { x: number; y: number }, dx: number, dy: number, edges: StudioEdge[] = []) {
    const next = { ...start }
    const size = nodeExtent(type, getNodeHandles(type).filter((h) => h.type === 'source').length, design)
    const bounds = nodes.map((n) => ({ ...n.position, ...nodeSize(n, design, edges) }))
    while (bounds.some((b) => next.x < b.x + b.width + 10 && next.x + size.width + 10 > b.x &&
        next.y < b.y + b.height + 10 && next.y + size.height + 10 > b.y)) {
        next.x += dx
        next.y += dy
    }
    return next
}
