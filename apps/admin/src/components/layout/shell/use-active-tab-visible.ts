import { useLayoutEffect, type RefObject } from 'react'

/** Keep the active tab in view as routes change and inline controls take space. */
export function useActiveTabVisible(ref: RefObject<HTMLElement | null>, watch: string, center = false) {
  useLayoutEffect(() => {
    const nav = ref.current
    if (!nav) return
    let observed: HTMLElement | null = null
    const reveal = () => {
      const active = nav.querySelector<HTMLElement>('[data-tab-on]')
      if (active !== observed) {
        if (observed) resize.unobserve(observed)
        observed = active
        if (active) resize.observe(active)
      }
      if (!active) return
      const box = active.getBoundingClientRect()
      // A growing control must give up space before the active label does.
      nav.style.setProperty('--active-tab-width', `${box.width}px`)
      const view = nav.getBoundingClientRect()
      // Scroll only the nav, leaving the page's own scroll position alone.
      if (center) nav.scrollLeft += (box.left + box.right - view.left - view.right) / 2
      else if (box.left < view.left) nav.scrollLeft += box.left - view.left
      else if (box.right > view.right) nav.scrollLeft += box.right - view.right
    }
    // Portaled controls can arrive after mount or grow when search opens.
    const resize = new ResizeObserver(reveal)
    resize.observe(nav)
    reveal()
    const changes = new MutationObserver(reveal)
    changes.observe(nav, { childList: true, subtree: true, attributes: true, attributeFilter: ['data-tab-on'] })
    return () => {
      resize.disconnect()
      changes.disconnect()
      nav.style.removeProperty('--active-tab-width')
    }
  }, [ref, watch, center])
}
