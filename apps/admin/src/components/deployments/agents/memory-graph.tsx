import { createContext, useState, useMemo, useCallback } from 'react'
import {
    ReactFlow,
    ReactFlowProvider,
    Background,
    BackgroundVariant,
    MiniMap,
    BaseEdge,
    getBezierPath,
    MarkerType,
} from '@xyflow/react'
import type { EdgeProps } from '@xyflow/react'
import { X } from 'lucide-react'
import { ui } from '@everstack/ui'
import type { AgentMemoryEntry } from '@/server/agents'
import {
    computeLayout,
    buildAdjacency,
    TYPE_STROKE,
    TYPE_BG,
    SCOPE_RING,
} from './memory-graph-layout'
import type { MemoryGraphNode, MemoryGraphEdge } from './memory-graph-layout'
import MemoryGraphNodeComponent from './memory-graph-node'

const { Badge } = ui

/* ── Context ── */

export interface MemoryGraphContextValue {
    hoveredId: string | null
    selectedId: string | null
    connectedIds: Set<string> | null
    onHover: (id: string | null) => void
    onSelect: (id: string | null) => void
}

export const MemoryGraphContext = createContext<MemoryGraphContextValue | null>(null)

/* ── Edge component ── */

const EDGE_STYLES: Record<string, React.CSSProperties> = {
    superseded: {
        stroke: '#f59e0b',
        strokeWidth: 1.5,
        strokeDasharray: '6 3',
    },
    same_fact_key: {
        stroke: '#3b82f6',
        strokeWidth: 1,
    },
    same_session: {
        stroke: '#71717a',
        strokeWidth: 1,
        strokeDasharray: '2 3',
    },
}

function MemoryEdgeComponent({
    sourceX,
    sourceY,
    targetX,
    targetY,
    sourcePosition,
    targetPosition,
    data,
    markerEnd,
    style,
}: EdgeProps<MemoryGraphEdge>) {
    const kind = data?.edgeKind ?? 'same_session'
    const [path] = getBezierPath({ sourceX, sourceY, targetX, targetY, sourcePosition, targetPosition })

    return (
        <BaseEdge
            path={path}
            markerEnd={kind === 'superseded' ? markerEnd : undefined}
            style={{ ...(style ?? {}), ...EDGE_STYLES[kind] } as any}
        />
    )
}

/* ── Node types / edge types (stable references) ── */

const nodeTypes = { memoryNode: MemoryGraphNodeComponent }
const edgeTypes = { memoryEdge: MemoryEdgeComponent }

/* ── Inner component (needs ReactFlowProvider above) ── */

function MemoryGraphInner({ memories }: { memories: AgentMemoryEntry[] }) {
    const [hoveredId, setHoveredId] = useState<string | null>(null)
    const [selectedId, setSelectedId] = useState<string | null>(null)

    const { nodes, edges } = useMemo(() => computeLayout(memories), [memories])

    const adjacency = useMemo(() => buildAdjacency(edges), [edges])

    const connectedIds = useMemo(() => {
        if (!hoveredId) return null
        const set = new Set<string>([hoveredId])
        const neighbors = adjacency.get(hoveredId)
        if (neighbors) for (const n of neighbors) set.add(n)
        return set
    }, [hoveredId, adjacency])

    const onHover = useCallback((id: string | null) => setHoveredId(id), [])
    const onSelect = useCallback((id: string | null) => {
        setSelectedId((prev) => (prev === id ? null : id))
    }, [])

    const onPaneClick = useCallback(() => setSelectedId(null), [])

    const ctxValue = useMemo<MemoryGraphContextValue>(() => ({
        hoveredId,
        selectedId,
        connectedIds,
        onHover,
        onSelect,
    }), [hoveredId, selectedId, connectedIds, onHover, onSelect])

    const selectedMemory = useMemo(() => {
        if (!selectedId) return null
        return memories.find((m) => m.id === selectedId) ?? null
    }, [selectedId, memories])

    const miniMapNodeColor = useCallback((node: MemoryGraphNode) => {
        return TYPE_STROKE[node.data.memory.memoryType] ?? '#525252'
    }, [])

    return (
        <MemoryGraphContext.Provider value={ctxValue}>
            <div
                className="relative rounded-lg border border-brand-main-700/50 overflow-hidden"
                style={{ height: 480 }}
            >
                <ReactFlow<MemoryGraphNode, MemoryGraphEdge>
                    nodes={nodes}
                    edges={edges}
                    nodeTypes={nodeTypes}
                    edgeTypes={edgeTypes}
                    nodesDraggable={false}
                    nodesConnectable={false}
                    edgesFocusable={false}
                    fitView
                    fitViewOptions={{ padding: 0.15 }}
                    onPaneClick={onPaneClick}
                    defaultEdgeOptions={{
                        type: 'memoryEdge',
                        markerEnd: {
                            type: MarkerType.ArrowClosed,
                            width: 6,
                            height: 6,
                            color: '#f59e0b',
                        },
                    }}
                    proOptions={{ hideAttribution: true }}
                    className="bg-brand-main-950"
                >
                    <Background variant={BackgroundVariant.Dots} gap={20} size={1} color="#27272a" />
                    <MiniMap
                        nodeColor={miniMapNodeColor}
                        maskColor="rgba(0,0,0,0.7)"
                        style={{ background: '#09090b', border: '1px solid #27272a' }}
                        pannable
                        zoomable
                    />
                </ReactFlow>

                {/* Legend */}
                <div className="absolute bottom-3 left-3 flex flex-wrap gap-x-3 gap-y-1 text-[10px] text-zinc-500 pointer-events-none">
                    {Object.entries(TYPE_STROKE).map(([type, color]) => (
                        <span key={type} className="flex items-center gap-1">
                            <span
                                className="inline-block w-2 h-2 rounded-full"
                                style={{ backgroundColor: color }}
                            />
                            {type === 'session_summary' ? 'summary' : type}
                        </span>
                    ))}
                    <span className="text-zinc-600 ml-1">|</span>
                    <span className="flex items-center gap-1">
                        <span className="inline-block w-3 border-t border-dashed" style={{ borderColor: '#f59e0b' }} />
                        superseded
                    </span>
                    <span className="flex items-center gap-1">
                        <span className="inline-block w-3 border-t" style={{ borderColor: '#3b82f6' }} />
                        same key
                    </span>
                    <span className="flex items-center gap-1">
                        <span className="inline-block w-3 border-t border-dotted" style={{ borderColor: '#71717a' }} />
                        same session
                    </span>
                </div>

                {/* Detail panel */}
                {selectedMemory && (
                    <DetailPanel memory={selectedMemory} onClose={() => setSelectedId(null)} />
                )}
            </div>
        </MemoryGraphContext.Provider>
    )
}

/* ── Detail panel ── */

const MEMORY_TYPE_LABELS: Record<string, string> = {
    fact: 'Fact',
    instruction: 'Instruction',
    session_summary: 'Summary',
    document: 'Document',
}

const SCOPE_LABELS: Record<string, string> = {
    agent: 'Agent',
    user: 'User',
    global: 'Global',
}

function DetailPanel({ memory, onClose }: { memory: AgentMemoryEntry; onClose: () => void }) {
    const typeColor = TYPE_STROKE[memory.memoryType] ?? '#525252'
    const typeBg = TYPE_BG[memory.memoryType] ?? 'rgba(82,82,82,0.12)'
    const scopeColor = SCOPE_RING[memory.scope] ?? '#6b7280'
    const confidencePercent = Math.round((memory.confidence ?? 1) * 100)

    return (
        <div
            className="absolute top-3 right-3 w-72 rounded-lg border border-brand-main-700/60 bg-brand-main-900/95 backdrop-blur-sm shadow-xl overflow-hidden pointer-events-auto"
            onClick={(e) => e.stopPropagation()}
        >
            {/* Header */}
            <div className="flex items-center justify-between px-3 py-2 border-b border-brand-main-700/40">
                <div className="flex items-center gap-1.5">
                    <Badge
                        variant="outline"
                        className="text-[10px] px-1.5 py-0"
                        style={{ backgroundColor: typeBg, color: typeColor, borderColor: `${typeColor}44` }}
                    >
                        {MEMORY_TYPE_LABELS[memory.memoryType] ?? memory.memoryType}
                    </Badge>
                    <Badge
                        variant="outline"
                        className="text-[10px] px-1.5 py-0"
                        style={{ color: scopeColor, borderColor: `${scopeColor}44` }}
                    >
                        {SCOPE_LABELS[memory.scope] ?? memory.scope}
                    </Badge>
                    {!memory.isActive && (
                        <span className="text-[10px] text-zinc-600 italic">inactive</span>
                    )}
                    {memory.supersededBy && (
                        <span className="text-[10px] text-amber-500/70 italic">superseded</span>
                    )}
                </div>
                <button
                    onClick={onClose}
                    className="text-zinc-500 hover:text-zinc-300 p-0.5"
                >
                    <X className="w-3.5 h-3.5" />
                </button>
            </div>

            {/* Content */}
            <div className="px-3 py-2 max-h-48 overflow-y-auto">
                <p className="text-xs text-zinc-300 whitespace-pre-wrap break-words leading-relaxed">
                    {memory.content}
                </p>
            </div>

            {/* Metadata */}
            <div className="px-3 py-2 border-t border-brand-main-700/40 space-y-1.5">
                {memory.factKey && (
                    <MetaRow label="Key" value={memory.factKey} mono />
                )}
                <MetaRow
                    label="Confidence"
                    value={
                        <div className="flex items-center gap-1.5">
                            <div className="w-16 h-1 rounded-full bg-brand-main-700/50 overflow-hidden">
                                <div
                                    className={`h-full rounded-full ${
                                        confidencePercent >= 80 ? 'bg-emerald-500/70' :
                                        confidencePercent >= 50 ? 'bg-amber-500/70' : 'bg-red-500/70'
                                    }`}
                                    style={{ width: `${confidencePercent}%` }}
                                />
                            </div>
                            <span className="tabular-nums">{confidencePercent}%</span>
                        </div>
                    }
                />
                <MetaRow label="Source" value={memory.source === 'auto_extracted' ? 'auto-extracted' : memory.source} />
                {(memory.accessCount ?? 0) > 0 && (
                    <MetaRow label="Accessed" value={`${memory.accessCount}x`} />
                )}
                {memory.sourceSessionId && (
                    <MetaRow label="Session" value={memory.sourceSessionId.slice(0, 8) + '...'} mono />
                )}
                <MetaRow label="ID" value={memory.id.slice(0, 12) + '...'} mono />
            </div>
        </div>
    )
}

function MetaRow({ label, value, mono }: { label: string; value: React.ReactNode; mono?: boolean }) {
    return (
        <div className="flex items-center justify-between text-[10px]">
            <span className="text-zinc-500">{label}</span>
            <span className={`text-zinc-400 ${mono ? 'font-mono' : ''}`}>{value}</span>
        </div>
    )
}

/* ── Outer wrapper ── */

interface MemoryGraphProps {
    memories: AgentMemoryEntry[]
}

export function MemoryGraph({ memories }: MemoryGraphProps) {
    return (
        <ReactFlowProvider>
            <MemoryGraphInner memories={memories} />
        </ReactFlowProvider>
    )
}
