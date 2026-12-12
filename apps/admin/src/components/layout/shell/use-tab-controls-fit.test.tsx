// @vitest-environment jsdom
import { useRef } from 'react'
import { cleanup, render } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { useTabControlsFit } from './use-tab-controls-fit'

let available = 800
let required = 600
let resize: () => void
let changed: () => void
beforeEach(() => {
  available = 800
  required = 600
  vi.stubGlobal('innerWidth', 1440)
  vi.stubGlobal('ResizeObserver', class {
    constructor(callback: () => void) { resize = callback }
    observe() {}
    disconnect() {}
  })
  vi.stubGlobal('MutationObserver', class {
    constructor(callback: () => void) { changed = callback }
    observe() {}
    disconnect() {}
  })
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockImplementation(function (this: HTMLElement) {
    return available + (this.parentElement?.hasAttribute('data-controls-folded') ? 300 : 0)
  })
  vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockImplementation(() => required)
})
afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.unstubAllGlobals() })
function Tabs() {
  const ref = useRef<HTMLElement>(null)
  useTabControlsFit(ref, 'route')
  return <div data-testid="row"><nav ref={ref} /><div>Controls</div></div>
}
it('folds on overflow at desktop widths and unfolds only when full controls fit', () => {
  const { getByTestId } = render(<Tabs />)
  const row = getByTestId('row')
  expect(row.hasAttribute('data-controls-folded')).toBe(false)
  required = 900
  changed()
  expect(row.hasAttribute('data-controls-folded')).toBe(true)
  resize()
  expect(row.hasAttribute('data-controls-folded')).toBe(true)
  available = 1000
  resize()
  expect(row.hasAttribute('data-controls-folded')).toBe(false)
})
it('keeps controls folded below xl even when all tabs fit', () => {
  vi.stubGlobal('innerWidth', 1024)
  const { getByTestId } = render(<Tabs />)
  expect(getByTestId('row').hasAttribute('data-controls-folded')).toBe(true)
})

it('folds even when the last tab overflows by one pixel', () => {
  required = 801
  const { getByTestId } = render(<Tabs />)
  expect(getByTestId('row').hasAttribute('data-controls-folded')).toBe(true)
})
