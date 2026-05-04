import { memo, useContext } from 'react'
import { Handle, Position } from '@xyflow/react'
import type { NodeProps } from '@xyflow/react'
import { Database, FileText, Lightbulb, NotebookText } from 'lucide-react'
import type { MemoryGraphNode } from './memory-graph-layout'
import { MemoryGraphContext } from './memory-graph'

const MEMORY_TYPE_LABELS: Record<string, string> = {
  fact: 'Fact',
  instruction: 'Instruction',
  session_summary: 'Summary',
  document: 'Document',
}

function MemoryGraphNodeComponent({ id, data }: NodeProps<MemoryGraphNode>) {
  const ctx = useContext(MemoryGraphContext)
  const { memory, nodeWidth, nodeHeight, typeColor, typeBg, scopeColor } = data

  const isHoveredNode = ctx?.hoveredId === id
  const isSelected = ctx?.selectedId === id
  const isConnected = ctx?.connectedIds?.has(id) ?? false
  const someNodeHovered = !!ctx?.hoveredId
  const dimmed = someNodeHovered && !isHoveredNode && !isConnected

  const label = MEMORY_TYPE_LABELS[memory.memoryType] ?? memory.memoryType
  const confidencePercent = Math.round((memory.confidence ?? 1) * 100)
  const Icon = getTypeIcon(memory.memoryType)

  return (
    <div
      className="group relative overflow-hidden rounded-lg border bg-brand-main-900/95 shadow-[0_14px_40px_rgba(0,0,0,0.28)] backdrop-blur-sm transition-[border-color,box-shadow,opacity,transform]"
      style={{
        width: nodeWidth,
        minHeight: nodeHeight,
        borderColor: isSelected ? typeColor : `${typeColor}55`,
        boxShadow: isSelected
          ? `0 0 0 1px ${typeColor}, 0 0 0 5px ${scopeColor}28, 0 18px 50px rgba(0,0,0,0.38)`
          : `0 0 0 1px ${scopeColor}18, 0 14px 34px rgba(0,0,0,0.24)`,
        opacity: !memory.isActive ? 0.45 : dimmed ? 0.28 : 1,
        cursor: 'pointer',
      }}
      onMouseEnter={() => ctx?.onHover(id)}
      onMouseLeave={() => ctx?.onHover(null)}
      onClick={(e) => {
        e.stopPropagation()
        ctx?.onSelect(id)
      }}
    >
      <div
        className="absolute inset-x-0 top-0 h-1"
        style={{
          background: `linear-gradient(90deg, ${typeColor}, ${scopeColor})`,
        }}
      />
      <div className="flex items-center gap-2 px-3 pb-2 pt-3">
        <div
          className="flex size-7 shrink-0 items-center justify-center rounded-md border"
          style={{
            backgroundColor: typeBg,
            borderColor: `${typeColor}44`,
            color: typeColor,
          }}
        >
          <Icon className="size-3.5" />
        </div>
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-1.5">
            <span className="text-[11px] font-medium text-zinc-200">
              {label}
            </span>
            {!memory.isActive && (
              <span className="rounded border border-zinc-700 px-1 text-[9px] text-zinc-500">
                inactive
              </span>
            )}
          </div>
          <div className="truncate text-[10px] text-zinc-500">
            {memory.factKey ||
              memory.sourceSessionId?.slice(0, 10) ||
              memory.source}
          </div>
        </div>
        <div className="text-right text-[10px] tabular-nums text-zinc-500">
          {confidencePercent}%
        </div>
      </div>

      <div className="px-3 pb-2">
        <p
          className={`line-clamp-3 text-[12px] leading-relaxed text-zinc-300 ${memory.supersededBy ? 'text-zinc-500 line-through' : ''}`}
        >
          {memory.content}
        </p>
      </div>

      <div className="flex items-center gap-2 border-t border-brand-main-700/50 px-3 py-2 text-[10px] text-zinc-500">
        <span
          className="rounded-sm px-1.5 py-0.5 font-medium"
          style={{ backgroundColor: `${scopeColor}18`, color: scopeColor }}
        >
          {memory.scope}
        </span>
        <span className="truncate">
          {memory.source === 'auto_extracted'
            ? 'auto-extracted'
            : memory.source}
        </span>
        {(memory.accessCount ?? 0) > 0 && (
          <span className="ml-auto tabular-nums">{memory.accessCount}x</span>
        )}
      </div>

      <Handle
        type="target"
        position={Position.Left}
        style={{ opacity: 0, width: 1, height: 1 }}
      />
      <Handle
        type="source"
        position={Position.Right}
        style={{ opacity: 0, width: 1, height: 1 }}
      />
    </div>
  )
}

function getTypeIcon(memoryType: string) {
  switch (memoryType) {
    case 'instruction':
      return NotebookText
    case 'session_summary':
      return Lightbulb
    case 'document':
      return FileText
    default:
      return Database
  }
}

export default memo(MemoryGraphNodeComponent)
