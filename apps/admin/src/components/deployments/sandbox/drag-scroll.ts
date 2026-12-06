import type { Terminal } from '@xterm/xterm'

// While a selection is being dragged, xterm scrolls the buffer as soon as the
// pointer leaves its text grid: 1px past the grid scrolls 20 lines a second,
// 50px past it 300. The console frames the grid with a padding gutter and the
// part-row that fit() leaves over, so a drag that ends on the first or last
// visible line, with the pointer still well inside the terminal, sent the
// whole scrollback racing past. Scrolling now starts at the frame's edge
// instead, and runs at xterm's own speeds from there.

/** Distance past the frame edge at which scrolling reaches full speed (xterm's DRAG_SCROLL_MAX_THRESHOLD). */
const FULL_SPEED_AFTER_PX = 50
/** Lines per tick at full speed (xterm's DRAG_SCROLL_MAX_SPEED); a tick is 50 ms. */
const MAX_LINES_PER_TICK = 15

/**
 * Lines to scroll per tick for a drag at `clientY`, given the frame's top and
 * bottom. 0 anywhere inside the frame; negative scrolls up into history.
 */
export function frameDragScrollAmount(clientY: number, frameTop: number, frameBottom: number): number {
  const past = clientY < frameTop ? clientY - frameTop : clientY > frameBottom ? clientY - frameBottom : 0
  if (past === 0) return 0
  const ramp = Math.max(-FULL_SPEED_AFTER_PX, Math.min(FULL_SPEED_AFTER_PX, past)) / FULL_SPEED_AFTER_PX
  return Math.sign(ramp) + Math.round(ramp * (MAX_LINES_PER_TICK - 1))
}

/** The xterm internal this replaces. Checked by drag-scroll.test.ts against the installed xterm. */
export const XTERM_DRAG_SCROLL_HOOK = '_getMouseEventScrollAmount'

type SelectionServiceInternals = Record<string, unknown>

/**
 * Measure drag autoscroll from `frame` (the element the user sees as the
 * terminal) rather than xterm's text grid. Call after `terminal.open()`.
 * Returns false, leaving xterm's behaviour as is, if this xterm version no
 * longer has the hook.
 */
export function scrollDragsFromFrame(terminal: Terminal, frame: HTMLElement): boolean {
  const core = (terminal as unknown as { _core?: { _selectionService?: SelectionServiceInternals } })._core
  const selection = core?._selectionService
  if (!selection || typeof selection[XTERM_DRAG_SCROLL_HOOK] !== 'function') return false
  selection[XTERM_DRAG_SCROLL_HOOK] = (event: MouseEvent) => {
    const { top, bottom } = frame.getBoundingClientRect()
    const viewportHeight = frame.ownerDocument.defaultView?.innerHeight ?? Infinity
    return frameDragScrollAmount(event.clientY, ...frameEdges(top, bottom, viewportHeight))
  }
  return true
}

/**
 * Where scrolling starts: the frame's edges, pulled a few pixels inside the
 * window wherever the frame meets it (the full-screen console), since a
 * pointer in a full-screen browser cannot go past the screen edge.
 */
export function frameEdges(frameTop: number, frameBottom: number, viewportHeight: number): [number, number] {
  return [Math.max(frameTop, WINDOW_EDGE_PX), Math.min(frameBottom, viewportHeight - WINDOW_EDGE_PX)]
}

const WINDOW_EDGE_PX = 4
