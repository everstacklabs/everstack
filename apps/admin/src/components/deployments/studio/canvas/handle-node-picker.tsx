import { useEffect, useRef } from 'react'
import { createPortal } from 'react-dom'
import { useStudioStore } from '@/stores/studio-store'
import { PaletteContents } from '../palette/node-palette'

export function HandleNodePicker() {
    const picker = useStudioStore((s) => s.handlePickerState)
    const close = useStudioStore((s) => s.closeHandlePicker)
    const ref = useRef<HTMLDivElement>(null)
    useEffect(() => {
        if (!picker) return
        const outside = (e: PointerEvent) => {
            if (!ref.current?.contains(e.target as Node)) close()
        }
        const escape = (e: KeyboardEvent) => {
            if (e.key === 'Escape') close()
        }
        document.addEventListener('pointerdown', outside)
        document.addEventListener('keydown', escape)
        return () => {
            document.removeEventListener('pointerdown', outside)
            document.removeEventListener('keydown', escape)
        }
    }, [picker, close])
    if (!picker) return null
    const { x, y } = picker.screenPosition
    const width = Math.min(280, window.innerWidth - 16)
    const height = Math.min(420, window.innerHeight - 16)
    const top = y + height + 8 <= window.innerHeight ? y + 8 : Math.max(8, y - height - 8)
    return createPortal(<div ref={ref} role="dialog" aria-label="Add a connected step"
        className="es-raised fixed z-50 flex flex-col overflow-hidden rounded-xl border border-[var(--es-edge-strong)] bg-brand-main-800"
        style={{ left: Math.max(8, Math.min(x, window.innerWidth - width - 8)), top, width, height }}>
        <PaletteContents picker />
    </div>, document.body)
}
