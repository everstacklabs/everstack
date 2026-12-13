import type { NodeTypeMeta } from '../types'
import { useCallback, useContext } from 'react'
import { useStudioStore } from '@/stores/studio-store'
import { ReactFlowInstanceContext } from '../canvas/studio-canvas'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import type { FeatureKeyType } from '@/config/features'
import { toast } from '@everstack/ui/components'

interface PaletteItemProps {
    meta: NodeTypeMeta
    onAdded?: () => void
}

export function PaletteItem({ meta, onAdded }: PaletteItemProps) {
    const addNode = useStudioStore((s) => s.addNode)
    const insertNodeOnEdge = useStudioStore((s) => s.insertNodeOnEdge)
    const pendingEdgeInsertId = useStudioStore((s) => s.pendingEdgeInsertId)
    const reactFlowInstanceRef = useContext(ReactFlowInstanceContext)
    const gate = useFeatureGate(meta.featureKey as FeatureKeyType ?? '')
    const isGated = meta.requiredTier && gate.isBlocked

    const handleClick = useCallback(() => {
        if (isGated) {
            toast.error(`${meta.label} requires ${meta.requiredTier} plan`)
            return
        }

        // If there's a pending edge insert, insert on that edge instead
        if (pendingEdgeInsertId) {
            insertNodeOnEdge(pendingEdgeInsertId, meta.type)
            onAdded?.()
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
        onAdded?.()
    }, [onAdded, meta.type, meta.label, meta.requiredTier, isGated, addNode, insertNodeOnEdge, pendingEdgeInsertId, reactFlowInstanceRef])

    const handleDragStart = useCallback((event: React.DragEvent) => {
        if (isGated) {
            event.preventDefault()
            return
        }
        event.dataTransfer.setData('application/studio-node-type', meta.type)
        event.dataTransfer.effectAllowed = 'move'
        onAdded?.()
    }, [onAdded, meta.type, isGated])

    return (
        <button
            type="button"
            aria-disabled={!!isGated}
            draggable={!isGated}
            onDragStart={handleDragStart}
            onClick={handleClick}
            className={`flex w-full items-center gap-2 px-4 py-1.5 text-left transition-colors max-lg:min-h-10 ${isGated ? 'cursor-not-allowed opacity-60 hover:bg-brand-main-900' : 'cursor-pointer hover:bg-brand-main-800'}`}
        >
            <span
                className="flex h-5 w-5 items-center justify-center rounded shrink-0"
                style={{ backgroundColor: `${meta.color}20`, color: meta.color }}
            >
                <meta.Icon aria-hidden className="h-3.5 w-3.5" />
            </span>
            <span className="text-sm text-brand-main-200 truncate flex-1">{meta.label}</span>
            {meta.requiredTier && isGated && (
                <span className="shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium bg-warning-surface-strong text-warning border border-warning-border">
                    {meta.requiredTier}
                </span>
            )}
        </button>
    )
}
