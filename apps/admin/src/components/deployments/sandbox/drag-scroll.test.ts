import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { describe, expect, it } from 'vitest'
import { XTERM_DRAG_SCROLL_HOOK, frameDragScrollAmount, frameEdges } from './drag-scroll'

describe('frameDragScrollAmount', () => {
  const top = 100
  const bottom = 700

  it('does not scroll anywhere inside the frame, gutters included', () => {
    for (const y of [top, top + 1, top + 11, 400, bottom - 11, bottom]) {
      expect(frameDragScrollAmount(y, top, bottom), `y=${y}`).toBe(0)
    }
  })

  it('scrolls one line per tick just past the edge, up and down', () => {
    expect(frameDragScrollAmount(top - 1, top, bottom)).toBe(-1)
    expect(frameDragScrollAmount(bottom + 1, top, bottom)).toBe(1)
  })

  it('ramps to xterm full speed 50px out and stays there', () => {
    expect(frameDragScrollAmount(top - 25, top, bottom)).toBe(-8)
    expect(frameDragScrollAmount(top - 50, top, bottom)).toBe(-15)
    expect(frameDragScrollAmount(top - 400, top, bottom)).toBe(-15)
    expect(frameDragScrollAmount(bottom + 400, top, bottom)).toBe(15)
  })
})

describe('frameEdges', () => {
  it('uses the frame edges when the frame sits inside the window', () => {
    expect(frameEdges(100, 700, 900)).toEqual([100, 700])
  })

  it('keeps a scroll zone where a full-screen frame meets the window edge', () => {
    const [top, bottom] = frameEdges(0, 900, 900)
    expect(frameDragScrollAmount(3, top, bottom)).toBe(-1)
    expect(frameDragScrollAmount(897, top, bottom)).toBe(1)
    expect(frameDragScrollAmount(450, top, bottom)).toBe(0)
  })
})

describe('the xterm hook', () => {
  // The fix replaces a private SelectionService method. If an xterm upgrade
  // renames it, scrollDragsFromFrame quietly does nothing; fail here instead.
  it('still exists in the installed xterm build', () => {
    const require = createRequire(import.meta.url)
    const bundle = readFileSync(require.resolve('@xterm/xterm'), 'utf8')
    expect(bundle).toContain(`${XTERM_DRAG_SCROLL_HOOK}(`)
    expect(bundle).toContain('_selectionService')
  })
})
