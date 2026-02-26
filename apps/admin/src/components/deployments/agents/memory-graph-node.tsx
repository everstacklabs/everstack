import { memo, useContext } from 'react'
import { Handle, Position } from '@xyflow/react'
import type { NodeProps } from '@xyflow/react'
import type { MemoryGraphNode } from './memory-graph-layout'
import { MemoryGraphContext } from './memory-graph'

const MEMORY_TYPE_LABELS: Record<string, string> = {
    fact: 'Fact',
    instruction: 'Instr',
    session_summary: 'Summary',
    document: 'Doc',
}

function MemoryGraphNodeComponent({ id, data }: NodeProps<MemoryGraphNode>) {
    const ctx = useContext(MemoryGraphContext)
    const { memory, nodeSize, typeColor, scopeColor } = data

    const isHoveredNode = ctx?.hoveredId === id
    const isSelected = ctx?.selectedId === id
    const isConnected = ctx?.connectedIds?.has(id) ?? false
    const someNodeHovered = !!ctx?.hoveredId
    const dimmed = someNodeHovered && !isHoveredNode && !isConnected

    const truncated = memory.content.length > 20
        ? memory.content.slice(0, 18) + '...'
        : memory.content

    const label = MEMORY_TYPE_LABELS[memory.memoryType] ?? memory.memoryType
    const factSuffix = memory.factKey ? ` [${memory.factKey}]` : ''

    return (
        <div
            style={{
                width: nodeSize,
                height: nodeSize,
                borderRadius: '50%',
                background: `radial-gradient(circle at 30% 30%, ${typeColor}22, ${typeColor}08)`,
                border: `2px solid ${typeColor}`,
                boxShadow: isSelected
                    ? `0 0 0 3px ${scopeColor}88, 0 0 16px ${scopeColor}44`
                    : `0 0 0 2px ${scopeColor}33, 0 0 8px ${scopeColor}18`,
                opacity: !memory.isActive ? 0.3 : dimmed ? 0.25 : 1,
                cursor: 'pointer',
                display: 'flex',
                flexDirection: 'column',
                alignItems: 'center',
                justifyContent: 'center',
                padding: 6,
                transition: 'opacity 0.2s, box-shadow 0.2s',
                overflow: 'hidden',
            }}
            onMouseEnter={() => ctx?.onHover(id)}
            onMouseLeave={() => ctx?.onHover(null)}
            onClick={(e) => {
                e.stopPropagation()
                ctx?.onSelect(id)
            }}
        >
            <span
                style={{
                    fontSize: nodeSize < 72 ? 8 : 9,
                    fontWeight: 600,
                    color: typeColor,
                    textTransform: 'uppercase',
                    letterSpacing: '0.05em',
                    lineHeight: 1,
                    marginBottom: 2,
                }}
            >
                {label}
            </span>
            <span
                style={{
                    fontSize: nodeSize < 72 ? 7 : 8,
                    color: '#a1a1aa',
                    textAlign: 'center',
                    lineHeight: 1.2,
                    wordBreak: 'break-all',
                    maxWidth: nodeSize - 16,
                    overflow: 'hidden',
                }}
            >
                {truncated}
                {factSuffix && (
                    <span style={{ color: '#71717a', fontSize: 7 }}>{factSuffix}</span>
                )}
            </span>

            <Handle
                type="target"
                position={Position.Top}
                style={{ opacity: 0, width: 1, height: 1 }}
            />
            <Handle
                type="source"
                position={Position.Bottom}
                style={{ opacity: 0, width: 1, height: 1 }}
            />
        </div>
    )
}

export default memo(MemoryGraphNodeComponent)
