import { useEffect, useRef } from 'react'
import { useNodesInitialized, useOnViewportChange, useReactFlow, useStore, type Viewport } from '@xyflow/react'
import { useStudioStore } from '@/stores/studio-store'
import type { StudioNode } from '../types'

// Move only far enough to keep the selected node beside the inspector.
// This movement never changes saved positions or overwrites a manual pan.
export function RevealSelection() {
    const id = useStudioStore((s) => s.isConfigPanelOpen ? s.selectedNodeId : null)
    const width = useStore((s) => s.width)
    const height = useStore((s) => s.height)
    const ready = useNodesInitialized()
    const { getNode, getViewport, setViewport } = useReactFlow<StudioNode>()
    const previous = useRef<{ original: Viewport; applied: Viewport } | null>(null)

    useOnViewportChange({ onEnd: (view) => {
        const applied = previous.current?.applied
        if (applied && (Math.abs(view.x - applied.x) > 1 || Math.abs(view.y - applied.y) > 1 || view.zoom !== applied.zoom)) {
            previous.current = null
        }
    } })

    useEffect(() => {
        if (!id) {
            if (previous.current) {
                void setViewport(previous.current.original)
                previous.current = null
            }
            return
        }
        if (!ready) return
        const frame = requestAnimationFrame(() => {
            const panel = document.querySelector<HTMLElement>('[data-studio-inspector]')
            const node = getNode(id)
            const rightEdge = width - (panel?.offsetWidth ?? 0) - 24
            if (!panel || !node?.measured?.width || !node.measured.height || rightEdge < 120) return
            const current = getViewport()
            const { x, y, zoom } = current
            const left = x + node.position.x * zoom
            const top = y + node.position.y * zoom
            const right = left + node.measured.width * zoom
            const bottom = top + node.measured.height * zoom
            const dx = Math.max(24 - left, Math.min(0, rightEdge - right))
            const dy = Math.max(48 - top, Math.min(0, height - 62 - bottom))
            if (Math.abs(dx) < 1 && Math.abs(dy) < 1) return
            const applied = { x: x + dx, y: y + dy, zoom }
            previous.current = { original: previous.current?.original ?? current, applied }
            void setViewport(applied)
        })
        return () => cancelAnimationFrame(frame)
    }, [id, ready, width, height, getNode, getViewport, setViewport])
    return null
}
