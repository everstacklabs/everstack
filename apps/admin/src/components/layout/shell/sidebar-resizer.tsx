/**
 * The sidebar's right edge: drag to resize (200–400px, remembered), double-
 * click for the default width, arrows when focused. Dragging well past the
 * narrowest width collapses the sidebar to its rail, as ⌘\ does.
 */
import { useEffect, useRef, type KeyboardEvent, type PointerEvent } from 'react'
import {
  SIDEBAR_WIDTH,
  clampSidebarWidth,
  useSidebarStore,
} from '@/stores/sidebar-store'

/** Released this far left of the minimum, the drag collapses instead. */
const COLLAPSE_BELOW = SIDEBAR_WIDTH.min - 60
const STEP = 16

function releaseBody() {
  document.body.style.cursor = ''
  document.body.style.userSelect = ''
}

export function SidebarResizer({ onCollapse }: { onCollapse: () => void }) {
  const width = useSidebarStore((s) => s.width)
  const setWidth = useSidebarStore((s) => s.setWidth)
  const drag = useRef<{ x: number; width: number; raw: number } | null>(null)

  // Unmounted mid-drag (⌘\ collapses while the button is held): don't leave
  // the whole app without text selection.
  useEffect(() => () => {
    if (drag.current) releaseBody()
  }, [])

  const onPointerDown = (e: PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return
    e.preventDefault()
    e.currentTarget.setPointerCapture(e.pointerId)
    drag.current = { x: e.clientX, width, raw: width }
    document.body.style.cursor = 'col-resize'
    document.body.style.userSelect = 'none'
  }
  const onPointerMove = (e: PointerEvent<HTMLDivElement>) => {
    const d = drag.current
    if (!d) return
    d.raw = d.width + e.clientX - d.x
    setWidth(d.raw)
  }
  const endDrag = () => {
    const d = drag.current
    if (!d) return
    drag.current = null
    releaseBody()
    if (d.raw < COLLAPSE_BELOW) {
      // Keep the width it had, for when it opens again.
      setWidth(d.width)
      onCollapse()
    }
  }
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key === 'ArrowLeft') setWidth(width - STEP)
    else if (e.key === 'ArrowRight') setWidth(width + STEP)
    else if (e.key === 'Home') setWidth(SIDEBAR_WIDTH.min)
    else if (e.key === 'End') setWidth(SIDEBAR_WIDTH.max)
    else return
    e.preventDefault()
  }

  return (
    <div
      role="separator"
      aria-orientation="vertical"
      aria-label="Resize sidebar"
      aria-valuemin={SIDEBAR_WIDTH.min}
      aria-valuemax={SIDEBAR_WIDTH.max}
      aria-valuenow={clampSidebarWidth(width)}
      tabIndex={0}
      title="Drag to resize · double-click to reset"
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={endDrag}
      onPointerCancel={endDrag}
      onLostPointerCapture={endDrag}
      onDoubleClick={() => setWidth(SIDEBAR_WIDTH.default)}
      onKeyDown={onKeyDown}
      className="group/resize absolute inset-y-0 -right-1.5 z-20 flex w-3 cursor-col-resize touch-none justify-center outline-none"
    >
      {/* The line shows on hover (after a beat, so passing over is quiet),
          while dragging, and on keyboard focus. */}
      <span className="mb-2 h-auto w-0.5 rounded-full bg-transparent transition-colors delay-0 group-hover/resize:bg-brand-main-500 group-hover/resize:delay-150 group-focus-visible/resize:bg-brand-secondary-500 group-active/resize:bg-brand-main-400" />
    </div>
  )
}
