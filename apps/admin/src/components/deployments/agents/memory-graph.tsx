import {
  createContext,
  useState,
  useMemo,
  useCallback,
  useContext,
} from 'react'
import type { CSSProperties, ReactNode } from 'react'
import {
  ReactFlow,
  ReactFlowProvider,
  Background,
  BackgroundVariant,
  MiniMap,
  BaseEdge,
  Controls,
  Panel,
  getSmoothStepPath,
  MarkerType,
} from '@xyflow/react'
import type { EdgeProps } from '@xyflow/react'
import '@xyflow/react/dist/style.css'
import {
  Activity,
  Archive,
  Database,
  GitBranch,
  Network,
  X,
} from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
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

export const MemoryGraphContext = createContext<MemoryGraphContextValue | null>(
  null,
)

/* ── Edge component ── */

const EDGE_STYLES: Record<string, CSSProperties> = {
  superseded: {
    stroke: '#fbbf24',
    strokeWidth: 2,
    strokeDasharray: '7 5',
  },
  same_fact_key: {
    stroke: '#38bdf8',
    strokeWidth: 1.7,
  },
  same_session: {
    stroke: '#71717a',
    strokeWidth: 1.4,
    strokeDasharray: '3 5',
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
  source,
  target,
}: EdgeProps<MemoryGraphEdge>) {
  const ctx = useContext(MemoryGraphContext)
  const kind = data?.edgeKind ?? 'same_session'
  const [path] = getSmoothStepPath({
    sourceX,
    sourceY,
    targetX,
    targetY,
    sourcePosition,
    targetPosition,
    borderRadius: 18,
  })
  const hovered = ctx?.hoveredId
  const dimmed = hovered ? hovered !== source && hovered !== target : false

  return (
    <BaseEdge
      path={path}
      markerEnd={kind === 'superseded' ? markerEnd : undefined}
      style={
        {
          ...(style ?? {}),
          ...EDGE_STYLES[kind],
          opacity: dimmed ? 0.14 : 0.8,
          transition: 'opacity 160ms ease',
        } as any
      }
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

  const ctxValue = useMemo<MemoryGraphContextValue>(
    () => ({
      hoveredId,
      selectedId,
      connectedIds,
      onHover,
      onSelect,
    }),
    [hoveredId, selectedId, connectedIds, onHover, onSelect],
  )

  const selectedMemory = useMemo(() => {
    if (!selectedId) return null
    return memories.find((m) => m.id === selectedId) ?? null
  }, [selectedId, memories])

  const stats = useMemo(() => getGraphStats(memories, edges), [memories, edges])

  const miniMapNodeColor = useCallback((node: MemoryGraphNode) => {
    return TYPE_STROKE[node.data.memory.memoryType] ?? '#525252'
  }, [])

  return (
    <MemoryGraphContext.Provider value={ctxValue}>
      <div
        className="relative overflow-hidden rounded-lg border border-brand-main-700/60 bg-brand-main-950 shadow-[inset_0_1px_0_rgba(255,255,255,0.04)]"
        style={{ height: 620 }}
      >
        <div className="pointer-events-none absolute inset-x-0 top-0 z-10 border-b border-brand-main-700/50 bg-brand-main-950/85 px-4 py-3 backdrop-blur-md">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex items-center gap-2">
              <div className="flex size-8 items-center justify-center rounded-md border border-brand-main-600 bg-brand-main-900 text-brand-secondary-300">
                <Network className="size-4" />
              </div>
              <div>
                <div className="text-sm font-medium text-zinc-100">
                  Memory map
                </div>
                <div className="text-[11px] text-zinc-500">
                  Organized by scope and memory type
                </div>
              </div>
            </div>
            <div className="grid grid-cols-2 gap-2 sm:flex">
              <StatPill icon={Database} label="Memories" value={stats.total} />
              <StatPill icon={Activity} label="Active" value={stats.active} />
              <StatPill icon={GitBranch} label="Links" value={stats.edges} />
              <StatPill
                icon={Archive}
                label="Superseded"
                value={stats.superseded}
              />
            </div>
          </div>
        </div>
        <ReactFlow<MemoryGraphNode, MemoryGraphEdge>
          nodes={nodes}
          edges={edges}
          nodeTypes={nodeTypes}
          edgeTypes={edgeTypes}
          nodesDraggable={false}
          nodesConnectable={false}
          edgesFocusable={false}
          fitView
          fitViewOptions={{ padding: 0.22, includeHiddenNodes: false }}
          onPaneClick={onPaneClick}
          defaultEdgeOptions={{
            type: 'memoryEdge',
            markerEnd: {
              type: MarkerType.ArrowClosed,
              width: 10,
              height: 10,
              color: '#fbbf24',
            },
          }}
          proOptions={{ hideAttribution: true }}
          className="bg-[radial-gradient(circle_at_top_left,rgba(14,165,233,0.08),transparent_34%),linear-gradient(180deg,#07070a,#0b0b11)] pt-16"
        >
          <Background
            variant={BackgroundVariant.Lines}
            gap={36}
            size={1}
            color="#20202a"
          />
          <Panel position="top-left" className="mt-20">
            <div className="flex flex-wrap gap-2 rounded-lg border border-brand-main-700/70 bg-brand-main-950/80 p-2 text-[10px] text-zinc-500 shadow-lg backdrop-blur-sm">
              {Object.entries(TYPE_STROKE).map(([type, color]) => (
                <span
                  key={type}
                  className="flex items-center gap-1.5 rounded-md border border-brand-main-700/60 bg-brand-main-900/70 px-2 py-1"
                >
                  <span
                    className="size-2 rounded-full"
                    style={{ backgroundColor: color }}
                  />
                  {MEMORY_TYPE_LABELS[type] ?? type}
                </span>
              ))}
              <span className="flex items-center gap-1.5 rounded-md border border-brand-main-700/60 bg-brand-main-900/70 px-2 py-1">
                <span className="inline-block w-5 border-t border-dashed border-amber-300" />
                superseded
              </span>
              <span className="flex items-center gap-1.5 rounded-md border border-brand-main-700/60 bg-brand-main-900/70 px-2 py-1">
                <span className="inline-block w-5 border-t border-sky-300" />
                same key
              </span>
              <span className="flex items-center gap-1.5 rounded-md border border-brand-main-700/60 bg-brand-main-900/70 px-2 py-1">
                <span className="inline-block w-5 border-t border-dotted border-zinc-500" />
                same session
              </span>
            </div>
          </Panel>
          <Controls
            showInteractive={false}
            className="!bottom-4 !left-4 !top-auto overflow-hidden !rounded-lg !border !border-brand-main-700 !bg-brand-main-900/90 !shadow-xl"
          />
          <MiniMap
            nodeColor={miniMapNodeColor}
            maskColor="rgba(0,0,0,0.62)"
            style={{
              background: '#08080c',
              border: '1px solid rgba(63,63,70,0.8)',
              borderRadius: 8,
            }}
            className="!bottom-4 !right-4 !h-24 !w-40 !overflow-hidden"
            pannable
            zoomable
          />
        </ReactFlow>

        {/* Detail panel */}
        {selectedMemory && (
          <DetailPanel
            memory={selectedMemory}
            onClose={() => setSelectedId(null)}
          />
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

function DetailPanel({
  memory,
  onClose,
}: {
  memory: AgentMemoryEntry
  onClose: () => void
}) {
  const typeColor = TYPE_STROKE[memory.memoryType] ?? '#525252'
  const typeBg = TYPE_BG[memory.memoryType] ?? 'rgba(82,82,82,0.12)'
  const scopeColor = SCOPE_RING[memory.scope] ?? '#6b7280'
  const confidencePercent = Math.round((memory.confidence ?? 1) * 100)

  return (
    <div
      className="absolute bottom-4 right-4 top-[88px] z-20 flex w-[340px] max-w-[calc(100%-2rem)] flex-col overflow-hidden rounded-lg border border-brand-main-700/70 bg-brand-main-900/95 shadow-2xl backdrop-blur-md pointer-events-auto"
      onClick={(e) => e.stopPropagation()}
    >
      {/* Header */}
      <div className="flex items-start justify-between gap-3 border-b border-brand-main-700/50 px-4 py-3">
        <div className="min-w-0 space-y-2">
          <div className="flex items-center gap-1.5 flex-wrap">
            <Badge
              variant="outline"
              className="text-[10px] px-1.5 py-0"
              style={{
                backgroundColor: typeBg,
                color: typeColor,
                borderColor: `${typeColor}44`,
              }}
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
              <span className="text-[10px] text-amber-500/70 italic">
                superseded
              </span>
            )}
          </div>
          <div className="truncate text-[11px] text-zinc-500">
            {memory.factKey || memory.sourceSessionId || memory.id}
          </div>
        </div>
        <button
          onClick={onClose}
          className="rounded-md p-1 text-zinc-500 transition-colors hover:bg-brand-main-800 hover:text-zinc-200"
          title="Close details"
        >
          <X className="w-4 h-4" />
        </button>
      </div>

      {/* Content */}
      <div className="min-h-0 flex-1 overflow-y-auto px-4 py-3">
        <p className="text-sm text-zinc-200 whitespace-pre-wrap break-words leading-relaxed">
          {memory.content}
        </p>
      </div>

      {/* Metadata */}
      <div className="space-y-2 border-t border-brand-main-700/50 px-4 py-3">
        {memory.factKey && <MetaRow label="Key" value={memory.factKey} mono />}
        <MetaRow
          label="Confidence"
          value={
            <div className="flex items-center gap-1.5">
              <div className="w-16 h-1 rounded-full bg-brand-main-700/50 overflow-hidden">
                <div
                  className={`h-full rounded-full ${
                    confidencePercent >= 80
                      ? 'bg-emerald-500/70'
                      : confidencePercent >= 50
                        ? 'bg-amber-500/70'
                        : 'bg-red-500/70'
                  }`}
                  style={{ width: `${confidencePercent}%` }}
                />
              </div>
              <span className="tabular-nums">{confidencePercent}%</span>
            </div>
          }
        />
        <MetaRow
          label="Source"
          value={
            memory.source === 'auto_extracted'
              ? 'auto-extracted'
              : memory.source
          }
        />
        {(memory.accessCount ?? 0) > 0 && (
          <MetaRow label="Accessed" value={`${memory.accessCount}x`} />
        )}
        {memory.sourceSessionId && (
          <MetaRow
            label="Session"
            value={memory.sourceSessionId.slice(0, 8) + '...'}
            mono
          />
        )}
        <MetaRow label="ID" value={memory.id.slice(0, 12) + '...'} mono />
      </div>
    </div>
  )
}

function MetaRow({
  label,
  value,
  mono,
}: {
  label: string
  value: ReactNode
  mono?: boolean
}) {
  return (
    <div className="flex items-center justify-between gap-3 text-[11px]">
      <span className="text-zinc-500">{label}</span>
      <span
        className={`min-w-0 truncate text-zinc-300 ${mono ? 'font-mono' : ''}`}
      >
        {value}
      </span>
    </div>
  )
}

function StatPill({
  icon: Icon,
  label,
  value,
}: {
  icon: LucideIcon
  label: string
  value: number
}) {
  return (
    <div className="flex min-w-[88px] items-center gap-2 rounded-md border border-brand-main-700/70 bg-brand-main-900/80 px-2.5 py-1.5">
      <Icon className="size-3.5 text-brand-secondary-300" />
      <div>
        <div className="text-[10px] leading-none text-zinc-500">{label}</div>
        <div className="text-xs font-medium tabular-nums text-zinc-100">
          {value}
        </div>
      </div>
    </div>
  )
}

function getGraphStats(memories: AgentMemoryEntry[], edges: MemoryGraphEdge[]) {
  return {
    total: memories.length,
    active: memories.filter((m) => m.isActive).length,
    superseded: memories.filter((m) => !!m.supersededBy || !m.isActive).length,
    edges: edges.length,
  }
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
