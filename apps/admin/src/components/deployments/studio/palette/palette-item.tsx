import { replayBlock } from '@/lib/replay-privacy'
import { nodeTone } from '../canvas/node-appearance'
import { Wrench } from 'lucide-react'
import { agentToolKind } from '../utils/agent-tools'
import { MAX_AGENT_ATTACHMENTS, owner } from '../utils/agent-bindings'
import type { ActionPreset } from '../utils/action-presets'
import type { NodeTypeMeta } from '../types'
import { useCallback, useContext } from 'react'
import { useStudioStore } from '@/stores/studio-store'
import { ReactFlowInstanceContext } from '../canvas/studio-canvas'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import type { FeatureKeyType } from '@/config/features'
import { toast } from '@everstack/ui/components'

interface PaletteItemProps {
    meta: NodeTypeMeta
    preset?: ActionPreset
    detail?: string
    picker?: boolean
    onAdded?: () => void
}

export function PaletteItem(props: PaletteItemProps) {
    return props.meta.requiredTier ? <GatedItem {...props} /> : <Item {...props} />
}

function GatedItem(props: PaletteItemProps) {
    const gate = useFeatureGate(props.meta.featureKey as FeatureKeyType)
    return <Item {...props} isGated={gate.isBlocked} />
}

function Item({ meta, onAdded, preset, detail, picker, isGated }: PaletteItemProps & { isGated?: boolean }) {
    const locked = useStudioStore((s) => s.canvas.isLocked)
    const addNode = useStudioStore((s) => s.addNode)
    const insertNodeOnEdge = useStudioStore((s) => s.insertNodeOnEdge)
    const pendingEdgeInsertId = useStudioStore((s) => s.pendingEdgeInsertId)
    const selectedAgent = useStudioStore((s) => {
        if (!s.selectedNodeId || !agentToolKind(meta.type)) return
        const id = owner(s.selectedNodeId, s.edges)?.source ?? s.selectedNodeId
        if (s.edges.filter((edge) => edge.source === id && edge.sourceHandle === 'ai:tool').length >= MAX_AGENT_ATTACHMENTS) return
        return s.nodes.find((node) => node.id === id && node.data.nodeType === 'agent')?.id
    })
    const reactFlowInstanceRef = useContext(ReactFlowInstanceContext)

    const handleClick = useCallback(() => {
        if (isGated) {
            toast.error(`${meta.label} requires ${meta.requiredTier} plan`)
            return
        }

        if (picker) {
            useStudioStore.getState().addNodeFromHandle(meta.type, preset)
            return
        }

        // If there's a pending edge insert, insert on that edge instead
        if (pendingEdgeInsertId) {
            insertNodeOnEdge(pendingEdgeInsertId, meta.type, preset)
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
            addNode(meta.type, position, preset)
        } else {
            // Fallback: add at default position if instance not available
            addNode(meta.type, { x: 250, y: 250 }, preset)
        }
        onAdded?.()
    }, [onAdded, preset, picker, meta.type, meta.label, meta.requiredTier, isGated, addNode, insertNodeOnEdge, pendingEdgeInsertId, reactFlowInstanceRef])

    const handleDragStart = useCallback((event: React.DragEvent) => {
        if (isGated) {
            event.preventDefault()
            return
        }
        event.dataTransfer.setData('application/studio-node-type', meta.type)
        if (agentToolKind(meta.type)) event.dataTransfer.setData('application/studio-agent-tool', 'true')
        if (preset) event.dataTransfer.setData('application/studio-action', JSON.stringify(preset))
        event.dataTransfer.effectAllowed = 'move'
        onAdded?.()
    }, [onAdded, preset, meta.type, isGated])

    return (
        <div className="group flex items-center hover:bg-brand-main-800">
        <button
            type="button"
            {...replayBlock} title={meta.description}
            disabled={locked}
            aria-disabled={locked || !!isGated}
            draggable={!locked && !isGated && !picker && !pendingEdgeInsertId}
            onDragStart={handleDragStart}
            onClick={handleClick}
            className={`flex min-w-0 flex-1 items-center gap-3 px-4 py-2 text-left transition-colors disabled:cursor-not-allowed disabled:opacity-50 max-lg:min-h-10 ${isGated ? 'cursor-not-allowed opacity-60 hover:bg-brand-main-900' : 'cursor-pointer hover:bg-brand-main-800'}`}
        >
            <meta.Icon aria-hidden className="size-4 shrink-0" style={{ color: nodeTone(meta.type) }} />
            <span className="min-w-0 flex-1">
                <span className="block truncate text-sm text-brand-main-200">{meta.label}</span>
                {detail && <span className="block truncate text-xs text-brand-main-400">{detail}</span>}
            </span>
            {meta.requiredTier && isGated && (
                <span className="shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium bg-warning-surface-strong text-warning border border-warning-border">
                    {meta.requiredTier}
                </span>
            )}
        </button>
        {selectedAgent && !locked && !picker && !pendingEdgeInsertId && !isGated && <button type="button"
            title="Connect as agent tool"
            className="mr-2 flex size-7 shrink-0 items-center justify-center rounded-md text-brand-main-400 hover:bg-[var(--es-press)] hover:text-brand-main-50 focus-visible:text-brand-main-50"
            onClick={() => {
                if (agentToolKind(meta.type)) useStudioStore.getState().connectResource(selectedAgent, 'ai:tool', { kind: meta.type, preset })
                onAdded?.()
            }}><Wrench aria-hidden className="size-3.5" /><span className="sr-only">Connect {meta.label} as agent tool</span></button>}
        </div>
    )
}
