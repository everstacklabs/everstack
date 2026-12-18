// @vitest-environment jsdom
import { useRef } from 'react'
import { cleanup, render } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { useActiveTabVisible } from './use-active-tab-visible'

let navWidth: number
let resize: () => void
let changed: () => void

beforeEach(() => {
  navWidth = 200
  vi.stubGlobal('ResizeObserver', class {
    constructor(callback: () => void) { resize = callback }
    observe() {}
    unobserve() {}
    disconnect() {}
  })
  vi.stubGlobal('MutationObserver', class {
    constructor(callback: () => void) { changed = callback }
    observe() {}
    disconnect() {}
  })
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
    const nav = this.tagName === 'NAV' ? this : this.parentElement!
    const left = this.tagName === 'NAV' ? 0 : Number(this.dataset.left) - nav.scrollLeft
    const width = this.tagName === 'NAV' ? navWidth : 100
    return { left, right: left + width, top: 0, bottom: 46, width, height: 46, x: left, y: 0, toJSON() {} }
  })
})

afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.unstubAllGlobals() })

function Tabs({ active = 'last', watch = active }: { active?: string; watch?: string }) {
  const ref = useRef<HTMLElement>(null)
  useActiveTabVisible(ref, watch)
  return <nav ref={ref}>
    <a data-left="0" data-tab-on={active === 'first' || undefined}>First</a>
    <a data-left="400" data-tab-on={active === 'last' || undefined}>Last</a>
  </nav>
}

it('reveals the whole active tab on mount and scrolls back on route change', () => {
  const view = render(<Tabs />)
  const nav = view.container.querySelector('nav')!
  expect(nav.scrollLeft).toBe(300)
  view.rerender(<Tabs active="first" />)
  expect(nav.scrollLeft).toBe(0)
})

it('reveals the tab again when portaled controls or focused search narrow the nav', () => {
  const view = render(<Tabs />)
  const nav = view.container.querySelector('nav')!
  navWidth = 120
  resize()
  expect(nav.scrollLeft).toBe(380)
  resize()
  expect(nav.scrollLeft).toBe(380)
})

it('handles an active tab arriving after the nav mounts', () => {
  const view = render(<Tabs active="none" watch="route" />)
  const nav = view.container.querySelector('nav')!
  expect(nav.scrollLeft).toBe(0)
  view.rerender(<Tabs watch="route" />)
  changed()
  expect(nav.scrollLeft).toBe(300)
})
