/**
 * The one guard every Issues keyboard shortcut goes through (j, k, Esc and
 * "/"): a key belongs to the page only when nothing else has a claim on it.
 */

/** Anything that owns the keyboard while it is open: sheets, popovers, confirm dialogs, menus, select lists. */
const OPEN_LAYER = '[role="dialog"], [role="alertdialog"], [role="menu"], [role="listbox"]'

/** The key is being typed into a field. */
export function typingTarget(target: EventTarget | null): boolean {
  const el = target as HTMLElement | null
  return !!el && (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA' || el.tagName === 'SELECT' || !!el.isContentEditable)
}

/**
 * True while a key press belongs to something else: a browser or app chord,
 * a field being typed in, or an open sheet, popover, dialog or menu.
 */
export function shortcutBlocked(event: KeyboardEvent): boolean {
  if (event.metaKey || event.ctrlKey || event.altKey) return true
  // Escape is not judged by defaultPrevented: a tooltip that happens to be
  // showing dismisses itself on Escape and marks the event handled, which
  // would swallow the first press. Open layers are checked directly instead.
  if (event.key !== 'Escape' && event.defaultPrevented) return true
  if (typingTarget(event.target)) return true
  const el = event.target as Element | null
  // Inside a layer (also one that is closing), or with one open anywhere:
  // a confirm dialog keeps Esc, and j / k must not move the issue under it.
  if (el && typeof el.closest === 'function' && el.closest(OPEN_LAYER)) return true
  return !!document.querySelector(`:is(${OPEN_LAYER})[data-state="open"]`)
}
