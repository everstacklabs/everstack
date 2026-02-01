import { Icon } from '@iconify/react'
import type { NodeTypeMeta } from '../types'
import { useCallback, useContext } from 'react'
import { useStudioStore } from '@/stores/studio-store'
import { ReactFlowInstanceContext } from '../canvas/studio-canvas'

interface PaletteItemProps {
    meta: NodeTypeMeta
}

export function PaletteItem({ meta }: PaletteItemProps) {
    const addNode = useStudioStore((s) => s.addNode)
    const insertNodeOnEdge = useStudioStore((s) => s.insertNodeOnEdge)
    const pendingEdgeInsertId = useStudioStore((s) => s.pendingEdgeInsertId)
    const reactFlowInstanceRef = useContext(ReactFlowInstanceContext)

    const handleClick = useCallback(() => {
        // If there's a pending edge insert, insert on that edge instead
        if (pendingEdgeInsertId) {
            insertNodeOnEdge(pendingEdgeInsertId, meta.type)
            return
        }

        const instance = reactFlowInstanceRef?.current

        if (instance) {
            // Find the canvas container to calculate its visible center
            const el = document.querySelector('.studio-flow') as HTMLElement | null
            const rect = el?.getBoundingClientRect()
            const centerX = rect ? rect.left + rect.width / 2 : window.innerWidth / 2
            const centerY = rect ? rect.top + rect.height / 2 : window.innerHeight / 2

            // Convert screen center to flow coordinates using the actual viewport
            const position = instance.screenToFlowPosition({ x: centerX, y: centerY })
            addNode(meta.type, position)
        } else {
            // Fallback: add at default position if instance not available
            addNode(meta.type, { x: 250, y: 250 })
        }
    }, [meta.type, addNode, insertNodeOnEdge, pendingEdgeInsertId, reactFlowInstanceRef])

    const handleDragStart = useCallback((event: React.DragEvent) => {
        event.dataTransfer.setData('application/studio-node-type', meta.type)
        event.dataTransfer.effectAllowed = 'move'
    }, [meta.type])

    return (
        <div
            draggable
            onDragStart={handleDragStart}
            onClick={handleClick}
            className="flex items-center gap-2 px-4 py-1.5 cursor-pointer hover:bg-brand-main-800 transition-colors"
        >
            <div
                className="flex h-5 w-5 items-center justify-center rounded shrink-0"
                style={{ backgroundColor: `${meta.color}20`, color: meta.color }}
            >
                <Icon icon={meta.icon} className="h-3.5 w-3.5" />
            </div>
            <span className="text-sm text-brand-main-200 truncate">{meta.label}</span>
        </div>
    )
}
