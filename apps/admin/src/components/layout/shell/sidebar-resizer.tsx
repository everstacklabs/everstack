/**
 * The sidebar's right edge: drag to resize (200–400px, remembered), double-
 * click for the default width, arrows when focused. Dragging well past the
 * narrowest width collapses the sidebar to its rail, as ⌘\ does.
 */
import { useEffect, useRef, type KeyboardEvent, type PointerEvent } from 'react'
import {
  SIDEBAR_WIDTH,
  useSidebarStore,
} from '@/stores/sidebar-store'

/** Released this far left of the minimum, the drag collapses instead. */
const COLLAPSE_BELOW = SIDEBAR_WIDTH.min - 60
const STEP = 16

function releaseBody() {
  document.body.style.cursor = ''
  document.body.style.userSelect = ''
}

export function SidebarResizer({ collapsed, onCollapsedChange, displayedWidth }: {
  collapsed: boolean
  displayedWidth?: number
  onCollapsedChange: (collapsed: boolean) => void
}) {
  const storedWidth = useSidebarStore((s) => s.width)
  const width = displayedWidth ?? storedWidth
  const setWidth = useSidebarStore((s) => s.setWidth)
  const drag = useRef<{ aside: HTMLElement; id: number; x: number; startWidth: number; startedCollapsed: boolean } | null>(null)

  // Unmounted mid-drag (⌘\ collapses while the button is held): don't leave
  // the whole app without text selection.
  useEffect(() => () => {
    if (drag.current) {
      drag.current.aside.style.removeProperty('--es-sidebar-drag-w')
      releaseBody()
    }
  }, [])

  const onPointerDown = (e: PointerEvent<HTMLDivElement>) => {
    const aside = e.currentTarget.parentElement
    if (e.button !== 0 || !e.isPrimary || !aside) return
    e.preventDefault()
    e.currentTarget.setPointerCapture(e.pointerId)
    drag.current = { aside, id: e.pointerId, x: e.clientX, startWidth: aside.offsetWidth, startedCollapsed: collapsed }
    document.body.style.cursor = 'col-resize'
    document.body.style.userSelect = 'none'
  }
  const onPointerMove = (e: PointerEvent<HTMLDivElement>) => {
    const d = drag.current
    if (!d || e.pointerId !== d.id) return
    const raw = d.startWidth + e.clientX - d.x
    const previewCollapsed = raw < COLLAPSE_BELOW
    const previewWidth = Math.max(d.startedCollapsed ? d.startWidth : 56, Math.min(SIDEBAR_WIDTH.max, raw))
    d.aside.style.setProperty('--es-sidebar-drag-w', `${previewWidth}px`)
    if (previewCollapsed !== collapsed) onCollapsedChange(previewCollapsed)
  }
  const endDrag = (e: PointerEvent<HTMLDivElement>) => {
    const d = drag.current
    if (!d || e.pointerId !== d.id) return
    drag.current = null
    d.aside.style.removeProperty('--es-sidebar-drag-w')
    releaseBody()
    if (e.type !== 'pointerup') {
      onCollapsedChange(d.startedCollapsed)
      return
    }
    const delta = e.clientX - d.x
    const raw = d.startWidth + delta
    const nextCollapsed = d.startedCollapsed ? delta < 8 : raw < COLLAPSE_BELOW
    if (!nextCollapsed) setWidth(raw)
    onCollapsedChange(nextCollapsed)
  }
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key === 'ArrowRight' && collapsed) onCollapsedChange(false)
    else if (e.key === 'ArrowLeft' && !collapsed && width <= SIDEBAR_WIDTH.min) onCollapsedChange(true)
    else if (e.key === 'ArrowLeft' && !collapsed) setWidth(width - STEP)
    else if (e.key === 'ArrowRight') setWidth(width + STEP)
    else if (e.key === 'Home' || e.key === 'End') {
      onCollapsedChange(false)
      setWidth(e.key === 'Home' ? SIDEBAR_WIDTH.min : SIDEBAR_WIDTH.max)
    } else return
    e.preventDefault()
  }

  return (
    <div
      role="separator"
      aria-orientation="vertical"
      aria-label="Resize sidebar"
      aria-valuemin={0}
      aria-valuemax={SIDEBAR_WIDTH.max}
      aria-valuenow={collapsed ? 0 : width}
      aria-valuetext={collapsed ? 'Collapsed' : `${width} pixels`}
      tabIndex={0}
      title="Drag to resize · double-click to reset"
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={endDrag}
      onPointerCancel={endDrag}
      onLostPointerCapture={endDrag}
      onDoubleClick={() => {
        onCollapsedChange(false)
        setWidth(SIDEBAR_WIDTH.default)
      }}
      onKeyDown={onKeyDown}
      className="group/resize absolute inset-y-0 -right-1.5 z-20 flex w-3 cursor-col-resize touch-none justify-center outline-none"
    >
      <span aria-hidden className={`w-0.5 rounded-full transition-colors group-hover/resize:bg-brand-main-400 group-focus-visible/resize:bg-brand-main-300 group-active/resize:bg-brand-main-400 ${collapsed ? 'h-5 self-center bg-brand-main-500' : 'mb-2 bg-transparent'}`} />
    </div>
  )
}
