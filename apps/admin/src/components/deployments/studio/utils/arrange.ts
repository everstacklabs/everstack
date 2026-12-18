import { availablePosition, cardSizes, DEFAULT_NODE_DESIGN, nodeSize, STACK_GAP, STACK_ROW, STACK_WIDTH, STACK_CHILD, STACK_INSET } from './node-geometry'
import { getNodeHandles } from '../node-registry'
import type { StudioEdge, StudioNode, NodeDesign } from '../types'
import { agentPort, ports } from './agent-bindings'

type Offset = { x: number; y: number }
interface Group {
    id: string
    order: number
    rank: number
    width: number
    height: number
    bank: number
    offsets: Map<string, Offset>
    incoming: Group[]
    outgoing: Group[]
}

// Keep an agent and its satellites in a single layout box. Both side
// columns reserve the same space so main-path inputs and outputs line up.
function makeGroup(node: StudioNode, order: number, bindings: StudioEdge[], design: NodeDesign): Group {
    const { width: w, height: h, mainHeight } = nodeSize(node, design, bindings)
    const root = { id: node.id, order, rank: 0, incoming: [], outgoing: [] }
    // Stack puts named resources in a column aligned to the six rows of
    // the agent. Keep extra tools together and let later rows move down.
    if (design === 'flow') {
        const offsets = new Map<string, Offset>([[node.id, { x: -mainHeight / 2, y: -w / 2 }]])
        let slot = 0
        for (const port of ports) {
            const group = bindings.filter((e) => e.sourceHandle === port.id)
            for (const [index, edge] of group.entries()) {
                offsets.set(edge.target, {
                    x: mainHeight / 2 + STACK_INSET + (slot + index) * STACK_ROW + (STACK_ROW - STACK_CHILD) / 2,
                    y: w / 2 + STACK_GAP,
                })
            }
            slot += Math.max(1, group.length)
        }
        return { ...root, offsets, width: 2 * h - mainHeight, height: w, bank: bindings.length ? STACK_GAP + STACK_WIDTH : 0 }
    }
    const sizes = cardSizes(design)
    const pitch = sizes.height + sizes.gap
    const sideWidth = sizes.resource + sizes.space
    const offsets = new Map<string, Offset>([[node.id, { x: -w / 2, y: -h / 2 }]])
    let height = h
    for (const side of ['left', 'right'] as const) {
        const items = bindings.filter((e) => agentPort(e.sourceHandle)?.side === side)
            .sort((a, b) => agentPort(a.sourceHandle)!.row - agentPort(b.sourceHandle)!.row)
        const stack = items.length * pitch - sizes.gap
        height = Math.max(height, stack)
        items.forEach((item, i) => {
            offsets.set(item.target, {
                x: side === 'left' ? -w / 2 - sideWidth : w / 2 + sizes.space,
                y: i * pitch - stack / 2,
            })
        })
    }
    return { ...root, offsets, width: w + (bindings.length ? sideWidth * 2 : 0), height, bank: 0 }
}

function resourcePositions(agent: StudioNode, edges: StudioEdge[], design: NodeDesign) {
    const group = makeGroup(agent, 0, edges.filter((e) => e.source === agent.id && agentPort(e.sourceHandle)), design)
    const origin = group.offsets.get(agent.id)!
    const positions = new Map<string, Offset>()
    for (const [id, offset] of group.offsets) {
        if (id === agent.id) continue
        const along = offset.y - origin.y
        const cross = offset.x - origin.x
        positions.set(id, {
            x: agent.position.x + (design === 'flow' ? along : cross),
            y: agent.position.y + (design === 'flow' ? cross : along),
        })
    }
    return positions
}

// Reuse auto-layout for just this agent. Never move the rest of the graph or
// a resource dragged out of its original slot. A disconnected resource
// yields its slot to the remaining group if the rows close up.
export function placeResources(agent: StudioNode, nodes: StudioNode[], previous: StudioEdge[], edges: StudioEdge[], design: NodeDesign, oldAgent = agent) {
    const before = resourcePositions(oldAgent, previous, design)
    const next = resourcePositions(agent, edges, design)
    const fixed = nodes.filter((n) => {
        const old = before.get(n.id)
        return old ? Math.abs(old.x - n.position.x) > 1 || Math.abs(old.y - n.position.y) > 1 : !next.has(n.id)
    })
    const manual = new Set(fixed.map((n) => n.id))
    const placed = new Map<string, Offset>()
    const sizes = cardSizes(design)
    const step = design === 'flow' ? STACK_ROW : sizes.height + sizes.gap
    for (const [id, offset] of before) {
        if (!next.has(id)) next.set(id, offset)
    }
    for (const [id, offset] of next) {
        if (manual.has(id)) continue
        const node = nodes.find((n) => n.id === id)
        if (!node) continue
        const position = availablePosition(fixed, design, node.data.nodeType, offset, 0, step, edges)
        fixed.push({ ...node, position })
        placed.set(id, position)
    }
    return nodes.map((n) => placed.has(n.id) ? { ...n, position: placed.get(n.id)! } : n)
}

// Rank the control-flow DAG by longest path. Keep split branches in port
// order, center joins, and place loose groups to the right of the main flow.
// The result depends only on graph structure, never old coordinates.
export function arrangeGraph(nodes: StudioNode[], edges: StudioEdge[], design: NodeDesign = DEFAULT_NODE_DESIGN): StudioNode[] | undefined {
    const bindings = new Map<string, StudioEdge[]>()
    const nodeById = new Map(nodes.map((n) => [n.id, n]))
    const owned = new Set<string>()
    for (const edge of edges) {
        const port = agentPort(edge.sourceHandle)
        if (!port || nodeById.get(edge.source)?.data.nodeType !== 'agent' || nodeById.get(edge.target)?.data.nodeType !== port.type) continue
        if (owned.has(edge.target)) return
        owned.add(edge.target)
        const list = bindings.get(edge.source) ?? []
        list.push(edge)
        bindings.set(edge.source, list)
    }
    const groups = new Map<string, Group>()
    for (const [i, n] of nodes.entries()) {
        if (!owned.has(n.id)) groups.set(n.id, makeGroup(n, i, bindings.get(n.id) ?? [], design))
    }
    for (const group of groups.values()) {
        const n = nodeById.get(group.id)!
        const handles = getNodeHandles(n.data.nodeType, n.data.config).filter((h) => h.type === 'source').map((h) => h.id)
        const outgoing = edges.filter((e) => e.source === group.id && !agentPort(e.sourceHandle))
        outgoing.sort((a, b) => handles.indexOf(a.sourceHandle || 'out') - handles.indexOf(b.sourceHandle || 'out'))
        for (const edge of outgoing) {
            const dest = groups.get(edge.target)
            if (!dest || group.outgoing.includes(dest)) continue
            group.outgoing.push(dest)
            dest.incoming.push(group)
        }
    }

    const points = new Map<string, Offset>()
    const visited = new Set<Group>()
    let left = 0
    const start = nodes.find((n) => n.data.nodeType === 'start')?.id
    const roots = [...groups.values()].sort((a, b) => Number(b.id === start) - Number(a.id === start))
    for (const root of roots) {
        if (visited.has(root)) continue
        const component = [root]
        visited.add(root)
        for (const group of component) {
            for (const adjacent of [...group.outgoing, ...group.incoming]) {
                if (!visited.has(adjacent)) {
                    visited.add(adjacent)
                    component.push(adjacent)
                }
            }
        }
        const remaining = new Map(component.map((g) => [g, g.incoming.length]))
        const queue = component.filter((g) => !g.incoming.length)
        const rows: Group[][] = []
        for (const group of queue) {
            ;(rows[group.rank] ??= []).push(group)
            for (const dest of group.outgoing) {
                dest.rank = Math.max(dest.rank, group.rank + 1)
                const degree = remaining.get(dest)! - 1
                remaining.set(dest, degree)
                if (!degree) queue.push(dest)
            }
        }
        if (queue.length !== component.length) return
        const flow = design === 'flow'
        const gap = design === 'compact' ? 42 : flow ? 20 : 64
        const simple = rows.every((row) => row.length === 1)
        const rowWidth = (row: Group[]) => row.reduce((w, g) => w + g.width + gap, -gap)
        const width = Math.max(...rows.map(rowWidth))
        let y = 0
        let bankEnd = -Infinity
        let sideEnd = -Infinity
        const sizes = cardSizes(design)
        const rowGap = flow ? STACK_GAP : design === 'compact' ? 34 : 58
        for (const row of rows) {
            const center = (g: Group) => g.incoming.length
                ? g.incoming.reduce((total, source) => total + source.order + source.outgoing.indexOf(g) / (source.outgoing.length + 1), 0) / g.incoming.length
                : g.order
            row.sort((a, b) => center(a) - center(b))
            const bank = Math.max(...row.map((g) => g.bank))
            // A regular step can share a column with the resources below
            // it. A second agent or a split gets its own column.
            const fullHeight = Math.max(...row.map((g) => g.height))
            // In a single vertical lane, long tool lists can extend beside
            // ordinary steps. Reserve the full extent against another agent
            // or a wide switch, without stretching the route between steps.
            const compactLane = simple && design === 'compact'
            const height = compactLane ? Math.min(fullHeight, 4 * sizes.height + 3 * sizes.gap) : fullHeight
            if (compactLane && row[0].width > sizes.agent) {
                const overflow = (fullHeight - height) / 2
                y = Math.max(y, sideEnd + rowGap + overflow)
                sideEnd = y + height + overflow
            }
            if (!simple || row.some((g) => g.width > 68)) y = Math.max(y, bankEnd + STACK_GAP)
            if (bank) bankEnd = y + height + bank
            let x = left + (width - rowWidth(row)) / 2
            for (const [index, group] of row.entries()) {
                group.order = index
                for (const [id, point] of group.offsets) {
                    const cross = Math.round(x + group.width / 2 + point.x)
                    const along = Math.round(y + height / 2 + point.y)
                    points.set(id, flow ? { x: along, y: cross } : { x: cross, y: along })
                }
                x += group.width + gap
            }
            y += height + rowGap
        }
        left += width + 144
    }

    return nodes.map((n) => {
        const position = points.get(n.id)
        return position && (position.x !== n.position.x || position.y !== n.position.y) ? { ...n, position } : n
    })
}
