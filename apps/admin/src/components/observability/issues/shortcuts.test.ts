// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest'
import { shortcutBlocked, typingTarget } from './shortcuts'

function press(key: string, target: Element = document.body, init: KeyboardEventInit = {}): KeyboardEvent {
  let seen: KeyboardEvent | undefined
  const onKey = (e: Event) => {
    seen = e as KeyboardEvent
  }
  window.addEventListener('keydown', onKey)
  target.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...init }))
  window.removeEventListener('keydown', onKey)
  return seen!
}

function mount(html: string): HTMLElement {
  const host = document.createElement('div')
  host.innerHTML = html
  document.body.appendChild(host)
  return host
}

afterEach(() => {
  document.body.innerHTML = ''
})

describe('shortcutBlocked', () => {
  it('lets a plain key on the page through', () => {
    for (const key of ['j', 'k', '/', 'Escape']) expect(shortcutBlocked(press(key))).toBe(false)
  })

  it('leaves chords to the browser and the app', () => {
    expect(shortcutBlocked(press('k', document.body, { metaKey: true }))).toBe(true)
    expect(shortcutBlocked(press('j', document.body, { ctrlKey: true }))).toBe(true)
    expect(shortcutBlocked(press('/', document.body, { altKey: true }))).toBe(true)
  })

  it('leaves keys typed in a field alone', () => {
    const host = mount('<input /><textarea></textarea><select></select>')
    for (const el of Array.from(host.children)) {
      expect(typingTarget(el)).toBe(true)
      expect(shortcutBlocked(press('j', el))).toBe(true)
      expect(shortcutBlocked(press('Escape', el))).toBe(true)
    }
  })

  it('leaves every key to an open confirm dialog, wherever focus is', () => {
    mount('<div role="alertdialog" data-state="open"><button id="cancel">Cancel</button></div>')
    for (const key of ['j', 'k', '/', 'Escape']) {
      expect(shortcutBlocked(press(key, document.getElementById('cancel')!))).toBe(true)
      expect(shortcutBlocked(press(key))).toBe(true)
    }
  })

  it('leaves "/" and Escape to an open popover, sheet, menu or select list', () => {
    for (const role of ['dialog', 'menu', 'listbox']) {
      const host = mount(`<div role="${role}" data-state="open"><button>Clear filters</button></div>`)
      const inside = host.querySelector('button')!
      expect(shortcutBlocked(press('/', inside))).toBe(true)
      expect(shortcutBlocked(press('Escape', inside))).toBe(true)
      host.remove()
    }
  })

  it('lets the current record navigate until another layer opens', () => {
    const panel = mount('<div role="dialog" data-floating-panel="issue" data-state="open"><button>Next</button></div>')
    const next = panel.querySelector('button')!
    expect(shortcutBlocked(press('j', next), 'issue')).toBe(false)
    expect(shortcutBlocked(press('j', next), 'trace')).toBe(true)
    mount('<div role="dialog" data-floating-panel="form" data-state="open"></div>')
    expect(shortcutBlocked(press('j', next), 'issue')).toBe(true)
  })

  it('still blocks keys from inside a layer that is closing', () => {
    const host = mount('<div role="dialog" data-state="closed"><button>Close</button></div>')
    expect(shortcutBlocked(press('Escape', host.querySelector('button')!))).toBe(true)
    // A closed layer elsewhere does not hold the page's keys.
    expect(shortcutBlocked(press('Escape'))).toBe(false)
  })

  it('respects a handled key, except Escape handled by a passing tooltip', () => {
    const handled = (key: string) => {
      const stop = (e: Event) => e.preventDefault()
      document.addEventListener('keydown', stop, true)
      const event = press(key)
      document.removeEventListener('keydown', stop, true)
      return event
    }
    expect(shortcutBlocked(handled('j'))).toBe(true)
    expect(shortcutBlocked(handled('Escape'))).toBe(false)
  })
})
