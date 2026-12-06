import type { Terminal } from '@xterm/xterm'

// The sandbox's tmux runs with the mouse on so the wheel scrolls its history
// (services/sandbox-rootfs/Dockerfile). Left alone, xterm would also forward
// every drag to tmux, which answers with copy mode: its own yellow highlight,
// a [n/m] counter, and no browser selection to copy from. xterm already lets a
// modifier (Shift, or Option on a Mac) force a native selection while an app
// tracks the mouse; this makes a plain primary-button drag do the same, so
// selecting text works the way it does in any page. Wheel, right and middle
// buttons still reach the app, and Option-click passes through for TUIs that
// want clicks (Ctrl/Cmd-click stay with xterm for links).

/** Private SelectionService method xterm asks before handing a mousedown to a mouse-tracking app. */
export const XTERM_FORCE_SELECTION_HOOK = 'shouldForceSelection'

export function forcesNativeSelection(event: Pick<MouseEvent, 'button' | 'altKey' | 'ctrlKey' | 'metaKey'>): boolean {
  return event.button === 0 && !event.altKey && !event.ctrlKey && !event.metaKey
}

type SelectionServiceInternals = Record<string, unknown>

/** Returns false, leaving xterm's default, if this xterm build no longer has the hook. */
export function selectNativelyOnDrag(terminal: Terminal): boolean {
  const core = (terminal as unknown as { _core?: { _selectionService?: SelectionServiceInternals } })._core
  const selection = core?._selectionService
  const original = selection?.[XTERM_FORCE_SELECTION_HOOK]
  if (!selection || typeof original !== 'function') return false
  const xtermDefault = (original as (event: MouseEvent) => boolean).bind(selection)
  selection[XTERM_FORCE_SELECTION_HOOK] = (event: MouseEvent) =>
    forcesNativeSelection(event) || xtermDefault(event)
  return true
}
