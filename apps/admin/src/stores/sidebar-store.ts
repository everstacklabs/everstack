import { create } from 'zustand'
import { persist } from 'zustand/middleware'

/**
 * Whether the person keeps the sidebar collapsed to its rail. Studio editor
 * pages collapse on their own; that is worked out at render time and never
 * written here, so leaving Studio returns to the saved choice.
 */
type SidebarState = {
  collapsed: boolean
  setCollapsed: (collapsed: boolean) => void
  toggle: () => void
}

export const useSidebarStore = create<SidebarState>()(
  persist(
    (set) => ({
      collapsed: false,
      setCollapsed: (collapsed) => set({ collapsed }),
      toggle: () => set((s) => ({ collapsed: !s.collapsed })),
    }),
    { name: 'everstack-sidebar' },
  ),
)
