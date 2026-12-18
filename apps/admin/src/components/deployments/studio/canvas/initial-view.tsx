import { useEffect, useRef } from 'react'
import { useNodesInitialized, useReactFlow, useStore } from '@xyflow/react'

// Wait for measured cards. Preserve the view while the graph is edited,
// but refit a preview when its container changes size or orientation.
export function InitialView({ minZoom = 0.12, responsive = false }: { minZoom?: number; responsive?: boolean }) {
    const ready = useNodesInitialized()
    const { fitView } = useReactFlow()
    const width = useStore((state) => state.width)
    const height = useStore((state) => state.height)
    const fitted = useRef<{ width: number; height: number } | null>(null)
    useEffect(() => {
        if (!ready || !width || !height) return
        const before = fitted.current
        if (before && (!responsive || (before.width === width && before.height === height))) return
        const frame = requestAnimationFrame(() => {
            fitted.current = { width, height }
            void fitView({ padding: 0.18, maxZoom: 1, minZoom })
        })
        return () => cancelAnimationFrame(frame)
    }, [ready, width, height, responsive, fitView, minZoom])
    return null
}
