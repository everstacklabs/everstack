import { create } from 'zustand'
import { persist } from 'zustand/middleware'

export const SIDEBAR_WIDTH = { min: 200, default: 240, max: 400 } as const

export function clampSidebarWidth(w: number): number {
  return Math.round(Math.min(SIDEBAR_WIDTH.max, Math.max(SIDEBAR_WIDTH.min, w)))
}

/**
 * The sidebar's width (dragged from its edge), and whether the person keeps
 * it collapsed to its rail. Studio editor
 * pages collapse on their own; that is worked out at render time and never
 * written here, so leaving Studio returns to the saved choice.
 */
type SidebarState = {
  width: number
  setWidth: (width: number) => void
  collapsed: boolean
  setCollapsed: (collapsed: boolean) => void
  toggle: () => void
}

export const useSidebarStore = create<SidebarState>()(
  persist(
    (set) => ({
      width: SIDEBAR_WIDTH.default,
      setWidth: (width) => set({ width: clampSidebarWidth(width) }),
      collapsed: false,
      setCollapsed: (collapsed) => set({ collapsed }),
      toggle: () => set((s) => ({ collapsed: !s.collapsed })),
    }),
    { name: 'everstack-sidebar' },
  ),
)
