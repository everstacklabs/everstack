/**
 * Direction-aware sliding marks: the top tabs' underline and the segmented
 * tabs' pill. The mark's two edges move on their own timings, the edge on
 * the side it travels toward first, so the motion reads as direction.
 *
 * Edges are measured from the container's start (offsetLeft), so a container
 * that narrows (a page adding its actions) never moves them. They are
 * registered lengths (--tab-l, --tab-r in styles.css), so each transitions
 * separately. No motion on first paint or under reduced motion.
 */
import { useLayoutEffect, useRef, useState, type CSSProperties, type RefObject } from 'react'

const EDGE_LEAD = '200ms cubic-bezier(0.22, 1, 0.36, 1)'
const EDGE_TRAIL = '340ms cubic-bezier(0.22, 1, 0.36, 1)'

type Dir = 'left' | 'right' | null
type Box = { left: number; right: number; top: number; height: number; dir: Dir }

/**
 * Tracks the element matching `selector` inside `ref` and returns the style
 * for a mark under it, or null when nothing matches. Re-measures when `watch`
 * changes, when a `data-state` or `data-tab-on` attribute changes inside the
 * container, and when the container is resized.
 */
export function useSlidingEdges(
  ref: RefObject<HTMLElement | null>,
  selector: string,
  watch?: unknown,
): CSSProperties | null {
  const [box, setBox] = useState<Box | null>(null)
  // The mark usually renders inside the container it tracks, and React runs
  // a child's layout effect before it attaches the parent's ref. On a first
  // load the container is therefore still null here; try again next frame,
  // or the mark only appeared after the first navigation.
  const [attachTick, setAttachTick] = useState(0)
  const prev = useRef<number | null>(null)

  useLayoutEffect(() => {
    const el = ref.current
    if (!el) {
      const id = requestAnimationFrame(() => setAttachTick((n) => n + 1))
      return () => cancelAnimationFrame(id)
    }
    let observed: HTMLElement | null = null
    let observeTarget: (t: HTMLElement | null) => void = () => {}
    const measure = (animate: boolean) => {
      const target = el.querySelector<HTMLElement>(selector)
      observeTarget(target)
      if (!target) {
        prev.current = null
        setBox(null)
        return
      }
      const left = target.offsetLeft
      const right = target.offsetLeft + target.offsetWidth
      const last = prev.current
      prev.current = left
      // Only move the strip, never its sheet or page. This also covers
      // restoring the last selected value when a narrow panel opens.
      if (el.hasAttribute('data-sub-tabs') && el.clientWidth > 0 && el.scrollWidth > el.clientWidth) {
        if (left < el.scrollLeft) el.scrollLeft = left
        else if (right > el.scrollLeft + el.clientWidth) el.scrollLeft = right - el.clientWidth
      }
      const reduce = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches
      setBox((b) => {
        // Same position again (a repeat notification, or a resize): keep the
        // motion in flight rather than cutting it short.
        let dir: Dir = null
        if (animate && !reduce && last !== null) dir = last === left ? (b?.dir ?? null) : left > last ? 'right' : 'left'
        else if (!animate && !reduce && last === left) dir = b?.dir ?? null
        return { left, right, top: target.offsetTop, height: target.offsetHeight, dir }
      })
    }
    // Re-measure, keeping any motion in flight, when the container or the
    // tracked element changes size: a page adding its actions, or the web
    // font swapping in and changing the labels' widths.
    const ro = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(() => measure(false))
    ro?.observe(el)
    observeTarget = (t) => {
      if (t === observed) return
      if (observed) ro?.unobserve(observed)
      observed = t
      if (t) ro?.observe(t)
    }
    measure(true)
    let live = true
    // Once more after the first paint: on a cold load the row can still be
    // settling (styles, the organization's tabs) when the layout effect runs.
    const frame = requestAnimationFrame(() => live && measure(false))
    void document.fonts?.ready.then(() => live && measure(false))
    // childList too: the tabs can arrive after the container mounts (the
    // organization loads first), and nothing else would measure them then.
    const mo = new MutationObserver(() => measure(true))
    mo.observe(el, { subtree: true, childList: true, attributes: true, attributeFilter: ['data-state', 'data-tab-on'] })
    return () => {
      live = false
      cancelAnimationFrame(frame)
      ro?.disconnect()
      mo.disconnect()
    }
  }, [ref, selector, watch, attachTick])

  if (!box) return null
  return {
    '--tab-l': `${box.left}px`,
    '--tab-r': `${box.right}px`,
    // Vertical box of the target, for a pill; it does not animate.
    '--tab-t': `${box.top}px`,
    '--tab-h': `${box.height}px`,
    transition:
      box.dir === 'right'
        ? `--tab-r ${EDGE_LEAD}, --tab-l ${EDGE_TRAIL}`
        : box.dir === 'left'
          ? `--tab-l ${EDGE_LEAD}, --tab-r ${EDGE_TRAIL}`
          : 'none',
  } as CSSProperties
}

/** Classes that place a mark between the two edges. */
export const SLIDING_MARK = 'pointer-events-none absolute left-(--tab-l) w-[calc(var(--tab-r)-var(--tab-l))]'
