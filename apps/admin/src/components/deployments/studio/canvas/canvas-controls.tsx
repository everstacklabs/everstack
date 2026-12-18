import { FindNode } from './find-node'
import { NodeLayout } from './node-layout'
import { toast } from '@everstack/ui/components'
import { useStudioStore } from '@/stores/studio-store'
import { useReactFlow, useViewport } from '@xyflow/react'
import { Grid3X3, Network, Lock, Map, Maximize2, Minus, Plus, Unlock, type LucideIcon } from 'lucide-react'

interface CanvasControlsProps {
    isLocked: boolean
    onToggleLock: () => void
    isSnapToGrid: boolean
    onToggleSnapToGrid: () => void
    isMinimapPinned: boolean
    onToggleMinimap: () => void
}

export function CanvasControls({
    isLocked,
    onToggleLock,
    isSnapToGrid,
    onToggleSnapToGrid,
    isMinimapPinned,
    onToggleMinimap,
}: CanvasControlsProps) {
    const { zoomIn, zoomOut, fitView } = useReactFlow()
    const { zoom } = useViewport()
    const arrange = useStudioStore((s) => s.arrange)
    function arrangeAndFit() {
        if (!arrange()) {
            toast.error('Remove cycles or duplicate bindings before arranging the workflow.')
            return
        }
        requestAnimationFrame(() => void fitView({ padding: 0.16, minZoom: .12, maxZoom: 1 }))
    }
    const zoomPercentage = Math.round(zoom * 100)

    return (
        <div className="@container absolute bottom-4 left-4 z-10 w-[calc(100%-2rem)] pointer-events-none">
            <div className="es-floating pointer-events-auto flex w-fit max-w-full items-center overflow-x-auto rounded-lg p-0.5 scrollbar-hide">
            {!isLocked && <><NodeLayout /><Separator /><FindNode /><Separator /></>}
            {/* Zoom out */}
            <ControlButton
                icon={Minus}
                title="Zoom out"
                onClick={() => zoomOut()}
            />

            {/* Zoom percentage */}
            <div className="flex h-8 w-12 shrink-0 items-center justify-center border-x border-brand-main-600/50 text-xs font-medium tabular-nums text-brand-main-200">
                {zoomPercentage}%
            </div>

            {/* Zoom in */}
            <ControlButton
                icon={Plus}
                title="Zoom in"
                onClick={() => zoomIn()}
            />

            <Separator />

            {/* Fit to view */}
            <ControlButton
                icon={Maximize2}
                title="Fit to view"
                onClick={() => fitView({ padding: 0.2 })}
            />

            <Separator />

            {!isLocked && <ControlButton icon={Network} title="Arrange workflow" onClick={arrangeAndFit} />}

            {/* Lock / unlock interactivity */}
            <ControlButton
                icon={isLocked ? Lock : Unlock}
                title={isLocked ? 'Unlock canvas' : 'Lock canvas'}
                onClick={onToggleLock}
                isActive={isLocked}
            />

            {/* Snap to grid */}
            <ControlButton
                icon={Grid3X3}
                title={isSnapToGrid ? 'Disable snap to grid' : 'Enable snap to grid'}
                onClick={onToggleSnapToGrid}
                isActive={isSnapToGrid}
            />

            {/* Minimap toggle */}
            <ControlButton
                icon={Map}
                title={isMinimapPinned ? 'Auto-hide minimap' : 'Pin minimap'}
                onClick={onToggleMinimap}
                isActive={isMinimapPinned}
            />
            </div>
        </div>
    )
}

function ControlButton({
    icon: Icon,
    title,
    onClick,
    isActive,
}: {
    icon: LucideIcon
    title: string
    onClick: () => void
    isActive?: boolean
}) {
    return (
        <button
            onClick={onClick}
            aria-label={title}
            title={title}
            className={`flex h-8 w-8 shrink-0 items-center justify-center transition-colors ${isActive
                    ? 'bg-[var(--es-press)] text-brand-main-50'
                    : 'text-brand-main-300 hover:bg-brand-main-700 hover:text-white light:hover:text-brand-main-50'
                } light:hover:text-brand-main-50`}
        >
            <Icon aria-hidden className="h-3.5 w-3.5" />
        </button>
    )
}

function Separator() {
    return <div className="h-5 w-px bg-brand-main-600" />
}
