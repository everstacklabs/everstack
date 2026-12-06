import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { describe, expect, it } from 'vitest'
import { XTERM_FORCE_SELECTION_HOOK, forcesNativeSelection, selectNativelyOnDrag } from './native-selection'

const click = (over: Partial<Pick<MouseEvent, 'button' | 'altKey' | 'ctrlKey' | 'metaKey' | 'shiftKey'>> = {}) =>
  ({ button: 0, altKey: false, ctrlKey: false, metaKey: false, shiftKey: false, ...over }) as MouseEvent

describe('forcesNativeSelection', () => {
  it('takes plain primary-button drags for the browser', () => {
    expect(forcesNativeSelection(click())).toBe(true)
    expect(forcesNativeSelection(click({ shiftKey: true }))).toBe(true)
  })

  it('leaves other buttons and modified clicks to the app or xterm', () => {
    expect(forcesNativeSelection(click({ button: 1 }))).toBe(false)
    expect(forcesNativeSelection(click({ button: 2 }))).toBe(false)
    expect(forcesNativeSelection(click({ altKey: true }))).toBe(false)
    expect(forcesNativeSelection(click({ ctrlKey: true }))).toBe(false)
    expect(forcesNativeSelection(click({ metaKey: true }))).toBe(false)
  })
})

describe('selectNativelyOnDrag', () => {
  const fakeTerminal = (xtermDefault: (e: MouseEvent) => boolean) => {
    const selection: Record<string, unknown> = { [XTERM_FORCE_SELECTION_HOOK]: xtermDefault }
    return { terminal: { _core: { _selectionService: selection } } as never, selection }
  }

  it('forces primary drags and falls back to xterm for the rest', () => {
    const { terminal, selection } = fakeTerminal((e) => e.shiftKey)
    expect(selectNativelyOnDrag(terminal)).toBe(true)
    const hook = selection[XTERM_FORCE_SELECTION_HOOK] as (e: MouseEvent) => boolean
    expect(hook(click())).toBe(true)
    expect(hook(click({ button: 2 }))).toBe(false)
    expect(hook(click({ button: 2, shiftKey: true }))).toBe(true)
  })

  it('does nothing when the hook is missing', () => {
    expect(selectNativelyOnDrag({ _core: { _selectionService: {} } } as never)).toBe(false)
    expect(selectNativelyOnDrag({} as never)).toBe(false)
  })

  it('still finds the hook in the bundled xterm', () => {
    const require = createRequire(import.meta.url)
    const bundle = readFileSync(require.resolve('@xterm/xterm'), 'utf8')
    expect(bundle).toContain(`${XTERM_FORCE_SELECTION_HOOK}(`)
    expect(bundle).toContain('_selectionService')
  })
})
