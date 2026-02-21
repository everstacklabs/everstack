import type { Node, Edge } from '@xyflow/react'
import type { AgentMemoryEntry } from '@/server/agents'

/* ── Types ── */

export interface MemoryNodeData {
    memory: AgentMemoryEntry
    nodeSize: number
    typeColor: string
    scopeColor: string
    [key: string]: unknown
}

export type MemoryGraphNode = Node<MemoryNodeData>
export type MemoryGraphEdge = Edge<{ edgeKind: 'superseded' | 'same_fact_key' | 'same_session' }>

/* ── Color constants ── */

export const TYPE_STROKE: Record<string, string> = {
    fact: '#3b82f6',
    instruction: '#a855f7',
    session_summary: '#22c55e',
    document: '#eab308',
}

export const TYPE_BG: Record<string, string> = {
    fact: 'rgba(59,130,246,0.12)',
    instruction: 'rgba(168,85,247,0.12)',
    session_summary: 'rgba(34,197,94,0.12)',
    document: 'rgba(234,179,8,0.12)',
}

export const SCOPE_RING: Record<string, string> = {
    agent: '#3b82f6',
    user: '#10b981',
    global: '#8b5cf6',
}

const DEFAULT_STROKE = '#525252'
const DEFAULT_SCOPE = '#6b7280'

/* ── Helpers ── */

/** Deterministic hash of a string → number in [0, 1) */
function hashStr(s: string): number {
    let h = 0
    for (let i = 0; i < s.length; i++) {
        h = ((h << 5) - h + s.charCodeAt(i)) | 0
    }
    return (((h >>> 0) % 10000) / 10000)
}

function nodeSize(accessCount: number): number {
    const clamped = Math.min(accessCount, 50)
    return 56 + (clamped / 50) * 56 // 56–112
}

/* ── Layout algorithm ── */

const NODES_PER_RING = 8
const BASE_RADIUS = 180
const RING_GAP = 100
const CENTER_X = 0
const CENTER_Y = 0

export function computeLayout(memories: AgentMemoryEntry[]): {
    nodes: MemoryGraphNode[]
    edges: MemoryGraphEdge[]
} {
    if (memories.length === 0) return { nodes: [], edges: [] }

    /* ── 1. Group by scope, then by type ── */
    const scopes = ['agent', 'user', 'global'] as const
    const grouped: Record<string, Record<string, AgentMemoryEntry[]>> = {}
    for (const s of scopes) grouped[s] = {}

    for (const m of memories) {
        const s = grouped[m.scope] ?? (grouped[m.scope] = {})
        const t = s[m.memoryType] ?? (s[m.memoryType] = [])
        t.push(m)
    }

    /* ── 2. Assign angular sectors proportional to count ── */
    const scopeCounts = scopes.map((s) => {
        const types = grouped[s]
        return Object.values(types).reduce((sum, arr) => sum + arr.length, 0)
    })
    const total = scopeCounts.reduce((a, b) => a + b, 0)

    const nodes: MemoryGraphNode[] = []
    let sectorStart = 0

    for (let si = 0; si < scopes.length; si++) {
        const scope = scopes[si]
        const count = scopeCounts[si]
        if (count === 0) continue

        const sectorAngle = (count / total) * Math.PI * 2
        const types = grouped[scope]
        const typeKeys = Object.keys(types).sort()

        let typeOffset = 0
        for (const typeKey of typeKeys) {
            const items = types[typeKey]
            for (let i = 0; i < items.length; i++) {
                const m = items[i]
                const ring = Math.floor((typeOffset + i) / NODES_PER_RING)
                const posInRing = (typeOffset + i) % NODES_PER_RING
                const nodesInThisRing = Math.min(NODES_PER_RING, items.length - ring * NODES_PER_RING + typeOffset)

                const radius = BASE_RADIUS + ring * RING_GAP
                const angularSpan = sectorAngle * (nodesInThisRing > 1 ? 1 : 0.5)
                const angle = sectorStart + (sectorAngle * 0.05) +
                    (posInRing / Math.max(nodesInThisRing, 1)) * angularSpan * 0.9

                // Deterministic jitter
                const jitter = (hashStr(m.id) - 0.5) * 30
                const jitterAngle = (hashStr(m.id + 'a') - 0.5) * 0.15

                const finalAngle = angle + jitterAngle
                const finalRadius = radius + jitter

                const size = nodeSize(m.accessCount ?? 0)
                const x = CENTER_X + Math.cos(finalAngle) * finalRadius - size / 2
                const y = CENTER_Y + Math.sin(finalAngle) * finalRadius - size / 2

                nodes.push({
                    id: m.id,
                    type: 'memoryNode',
                    position: { x, y },
                    data: {
                        memory: m,
                        nodeSize: size,
                        typeColor: TYPE_STROKE[m.memoryType] ?? DEFAULT_STROKE,
                        scopeColor: SCOPE_RING[m.scope] ?? DEFAULT_SCOPE,
                    },
                })
            }
            typeOffset += items.length
        }

        sectorStart += sectorAngle
    }

    /* ── 3. Compute edges ── */
    const edges: MemoryGraphEdge[] = []
    const memById = new Map(memories.map((m) => [m.id, m]))

    // Pass 1: supersededBy → directed dashed amber
    for (const m of memories) {
        if (m.supersededBy && memById.has(m.supersededBy)) {
            edges.push({
                id: `sup-${m.id}`,
                source: m.id,
                target: m.supersededBy,
                type: 'memoryEdge',
                data: { edgeKind: 'superseded' },
            })
        }
    }

    // Pass 2: same factKey → chain (not mesh)
    const byFactKey = new Map<string, AgentMemoryEntry[]>()
    for (const m of memories) {
        if (!m.factKey) continue
        const arr = byFactKey.get(m.factKey)
        if (arr) arr.push(m)
        else byFactKey.set(m.factKey, [m])
    }
    for (const [, group] of byFactKey) {
        if (group.length < 2) continue
        for (let i = 0; i < group.length - 1; i++) {
            edges.push({
                id: `fk-${group[i].id}-${group[i + 1].id}`,
                source: group[i].id,
                target: group[i + 1].id,
                type: 'memoryEdge',
                data: { edgeKind: 'same_fact_key' },
            })
        }
    }

    // Pass 3: same sourceSessionId → chain, only groups ≤ 4
    const bySession = new Map<string, AgentMemoryEntry[]>()
    for (const m of memories) {
        if (!m.sourceSessionId) continue
        const arr = bySession.get(m.sourceSessionId)
        if (arr) arr.push(m)
        else bySession.set(m.sourceSessionId, [m])
    }
    for (const [, group] of bySession) {
        if (group.length < 2 || group.length > 4) continue
        for (let i = 0; i < group.length - 1; i++) {
            edges.push({
                id: `ss-${group[i].id}-${group[i + 1].id}`,
                source: group[i].id,
                target: group[i + 1].id,
                type: 'memoryEdge',
                data: { edgeKind: 'same_session' },
            })
        }
    }

    return { nodes, edges }
}

/** Build adjacency map: nodeId → set of connected nodeIds */
export function buildAdjacency(edges: MemoryGraphEdge[]): Map<string, Set<string>> {
    const adj = new Map<string, Set<string>>()
    for (const e of edges) {
        if (!adj.has(e.source)) adj.set(e.source, new Set())
        if (!adj.has(e.target)) adj.set(e.target, new Set())
        adj.get(e.source)!.add(e.target)
        adj.get(e.target)!.add(e.source)
    }
    return adj
}
