import { useLayoutEffect, type RefObject } from 'react'

/** Measure with full controls so unfolding never oscillates at the fit boundary. */
export function useTabControlsFit(ref: RefObject<HTMLElement | null>, watch: string) {
  useLayoutEffect(() => {
    const nav = ref.current
    const row = nav?.parentElement
    if (!nav || !row) return
    const measure = () => {
      row.removeAttribute('data-controls-folded')
      const folded = window.innerWidth < 1280 || nav.scrollWidth > nav.clientWidth + 1
      row.toggleAttribute('data-controls-folded', folded)
    }
    const resize = new ResizeObserver(measure)
    resize.observe(row)
    resize.observe(nav)
    // Pages portal their controls after the shell mounts.
    const changes = new MutationObserver(measure)
    changes.observe(row, { childList: true, subtree: true, characterData: true })
    window.addEventListener('resize', measure)
    measure()
    return () => {
      resize.disconnect()
      changes.disconnect()
      window.removeEventListener('resize', measure)
      row.removeAttribute('data-controls-folded')
    }
  }, [ref, watch])
}
