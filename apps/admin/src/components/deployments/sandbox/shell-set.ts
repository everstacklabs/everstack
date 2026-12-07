import type { ShellSessionRow } from '@/hooks/deployments/use-sandbox'

// The shells one browser tab holds open in a sandbox, kept apart from the
// components so the rules are plain to read and to test.

export const mintShellId = () =>
  typeof crypto !== 'undefined' && crypto.randomUUID
    ? crypto.randomUUID()
    : `${Date.now()}-${Math.random().toString(16).slice(2)}`

/** The shells this tab holds open, the one on screen, and which of the others have output nobody has looked at. */
export type Shells = { open: string[]; activeId: string; unread: string[] }

export type ShellAction =
  /** Put a shell on screen, opening it here first if it is new to this tab. */
  | { type: 'show'; id: string }
  /** A shell printed something. */
  | { type: 'output'; id: string }
  /** A shell ended or was let go. `fallback` goes on screen if it was the last one open here. */
  | { type: 'close'; id: string; fallback: string }

export function shellsReducer(state: Shells, action: ShellAction): Shells {
  switch (action.type) {
    case 'show':
      return {
        open: state.open.includes(action.id) ? state.open : [...state.open, action.id],
        activeId: action.id,
        unread: state.unread.filter((id) => id !== action.id),
      }
    case 'output':
      return action.id === state.activeId || state.unread.includes(action.id) || !state.open.includes(action.id)
        ? state
        : { ...state, unread: [...state.unread, action.id] }
    case 'close': {
      if (!state.open.includes(action.id)) return state
      const rest = state.open.filter((id) => id !== action.id)
      const open = rest.length ? rest : [action.fallback]
      const activeId = state.activeId === action.id ? open[open.length - 1] : state.activeId
      return { open, activeId, unread: state.unread.filter((id) => id !== action.id && id !== activeId) }
    }
  }
}

/**
 * Every shell the rail shows: the ones the sandbox reports, then the ones
 * this tab has open that it does not report (yet, or ever: some sandboxes
 * keep a shell only while a tab holds it open).
 */
export function shellRows(sessions: ShellSessionRow[], open: string[]): ShellSessionRow[] {
  const listed = new Set(sessions.map((row) => row.id))
  return [
    ...sessions,
    ...open.filter((id) => !listed.has(id)).map((id) => ({ id, attached_clients: 1, idle_seconds: -1, created_unix: 0 })),
  ]
}

/**
 * The first other shell in the rail, offered when one ends. Its number is
 * the rail's, so the button, the heading and the tiles agree; an ended shell
 * the sandbox no longer lists sits after the listed ones, as in the rail.
 */
export function nextShell(rows: ShellSessionRow[], id: string): { id: string; ordinal: number } | undefined {
  const index = rows.findIndex((row) => row.id !== id)
  return index < 0 ? undefined : { id: rows[index]!.id, ordinal: index + 1 }
}

/**
 * The shell to show when the last one open here closes: one the sandbox
 * keeps that no other client is attached to, else a new one. A shell in use
 * elsewhere (an SSH session, another tab) is never taken over this way:
 * tmux sizes a shared window to whichever client typed last, so both views
 * would fight over it. Opening one from the rail stays a deliberate choice.
 */
export function closeFallback(sessions: ShellSessionRow[], closing: string): string {
  return sessions.find((row) => row.id !== closing && row.attached_clients === 0)?.id ?? mintShellId()
}
