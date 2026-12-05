import { lazy, Suspense, useCallback, useEffect, useReducer } from 'react'
import { useSandboxContext, SandboxSessionPicker } from './sandbox-context'
import { isSandboxRunning } from './lifecycle'
import { ShellRail } from './shell-rail'
import { mintShellId, shellRows, shellsReducer, type Shells } from './shell-set'
import { TerminalPlaceholder } from './terminal-placeholder'
import { useNotifyShellSessionCreated, useSandboxShellSessions } from '@/hooks/deployments/use-sandbox'

// sessionStorage key used by useSandboxShell for the active tmux
// session id. We piggyback on it so a tab switch persists across
// page reload and the hook keeps using the same id on its next
// connect. Kept in lockstep with the key in use-sandbox.ts.
const shellSessionStorageKey = (sandboxId: string) =>
    `everstack:shell-session:${sandboxId}`

function readActiveShellSession(sandboxId: string): string {
    try {
        return sessionStorage.getItem(shellSessionStorageKey(sandboxId)) ?? ''
    } catch {
        return ''
    }
}

function writeActiveShellSession(sandboxId: string, shellSessionId: string) {
    try {
        if (shellSessionId) {
            sessionStorage.setItem(shellSessionStorageKey(sandboxId), shellSessionId)
        } else {
            sessionStorage.removeItem(shellSessionStorageKey(sandboxId))
        }
    } catch {
        // sessionStorage can throw in private modes — non-fatal.
    }
}

// Lazy-load xterm to save ~200KB from the main bundle
const XTerminal = lazy(() => import('./shell-terminal').then((mod) => ({ default: mod.ShellTerminal })))

// The terminal for a started sandbox. The console page draws every other
// state (starting, stopped, failed, archived, deleted) with ConsoleState and
// only mounts this once the sandbox is running.
export function ShellTab() {
    const { instances, activeSessionId, activeSandboxId, pinned } = useSandboxContext()
    const runningInstances = instances.filter(isSandboxRunning)
    const activeInstance = activeSandboxId
        ? runningInstances.find((i) => i.id === activeSandboxId)
        : runningInstances.find((i) => i.sessionId === activeSessionId)

    return (
        <div className="flex h-full flex-col">
            {!pinned && <div className="flex items-center gap-3 border-b border-[var(--es-edge)] px-4 py-2">
                <SandboxSessionPicker />
            </div>}

            {/* Terminal */}
            <div className="min-h-0 flex-1 overflow-hidden">
                {activeInstance ? (
                    // key={instance.id} forces a full remount of the
                    // pane (and the XTerminal underneath) whenever the
                    // user picks a different sandbox from the dropdown.
                    // Without this, ActiveShellPane's useState
                    // initializer runs only on the FIRST mount, so:
                    //   - activeShellSessionId state leaks from the
                    //     previous sandbox (highlights the wrong tab)
                    //   - mountToken stays at whatever it was (so
                    //     "+ New shell" handler still bumps a counter
                    //     scoped to the old sandbox's history)
                    //   - the XTerminal eventually remounts (its key
                    //     does include instance.id) but useSandboxShell
                    //     then connects with the previous sandbox's
                    //     persisted session id from storage and gets a
                    //     session_gone reply, leaving the terminal
                    //     showing only the banner.
                    // Remount-on-key cleanly resets all of this.
                    <ActiveShellPane key={activeInstance.id} instance={activeInstance} />
                ) : null}
            </div>
        </div>
    )
}

/** The first other shell in the rail, offered when this one ends. */
function nextShell(rows: { id: string }[], id: string): { id: string; ordinal: number } | undefined {
    const index = rows.findIndex((row) => row.id !== id)
    return index < 0 ? undefined : { id: rows[index]!.id, ordinal: index + 1 }
}

// ActiveShellPane is the per-instance subtree that owns the shells this
// tab has open. It lives in its own component so React remounts it when
// the sandbox changes: each sandbox has its own set of shells.
//
// A tab keeps every shell it opened connected, with its own terminal,
// and shows one of them. That is what lets a dev server run in one shell
// while tests run in another on every kind of sandbox: where the sandbox
// keeps shells alive by itself they also show up in its list (and in
// other tabs); where it does not, a shell lives exactly as long as this
// tab holds it open, and its tile goes when it is closed.
//
// Shell ids are minted here, before the terminal mounts, and each
// terminal is pinned to its id. The id of the shell on screen is kept in
// sessionStorage so a reload comes back to the same one.
function ActiveShellPane({ instance }: { instance: NonNullable<ReturnType<typeof useSandboxContext>['instances']>[number] }) {
    const [{ open, activeId, unread }, dispatch] = useReducer(shellsReducer, instance.id, (sandboxId): Shells => {
        const first = readActiveShellSession(sandboxId) || mintShellId()
        return { open: [first], activeId: first, unread: [] }
    })
    useEffect(() => { writeActiveShellSession(instance.id, activeId) }, [instance.id, activeId])

    const { data: sessions = [] } = useSandboxShellSessions(instance.id)
    const handleSelect = useCallback((id: string) => dispatch({ type: 'show', id }), [])
    const handleCreate = useCallback(() => dispatch({ type: 'show', id: mintShellId() }), [])
    // When the last shell open here closes, fall back to one the sandbox
    // still has rather than piling up another; failing that, start fresh.
    const handleClose = useCallback((id: string) => {
        dispatch({ type: 'close', id, fallback: sessions.find((row) => row.id !== id)?.id ?? mintShellId() })
    }, [sessions])

    // Once the sandbox confirms a shell, refresh the list so its tile
    // carries real details without waiting for the next poll.
    const notifyShellSessionCreated = useNotifyShellSessionCreated(instance.id)
    const handleShellSessionResolved = useCallback((shellSessionId: string) => {
        if (shellSessionId) notifyShellSessionCreated(shellSessionId)
    }, [notifyShellSessionCreated])

    const rows = shellRows(sessions, open)
    return (
        <div className="flex h-full min-w-0 bg-[var(--term-bg)]">
            <ShellRail sandboxId={instance.id} sessions={sessions} open={open} activeId={activeId} unread={unread} onSelect={handleSelect} onCreate={handleCreate} onClose={handleClose} />
            <div className="relative min-w-0 flex-1">
                <Suspense fallback={<TerminalPlaceholder />}>
                    {open.map((id) => (
                        <XTerminal
                            key={id}
                            sandboxId={instance.id}
                            instance={instance}
                            shellSessionId={id}
                            ordinal={rows.findIndex((row) => row.id === id) + 1}
                            visible={id === activeId}
                            onBackgroundOutput={() => dispatch({ type: 'output', id })}
                            onShellEnded={() => handleClose(id)}
                            onNewShell={handleCreate}
                            nextShell={nextShell(rows, id)}
                            onSelectShell={handleSelect}
                            otherShells={Math.max(0, rows.length - 1)}
                            onShellSessionResolved={handleShellSessionResolved}
                        />
                    ))}
                </Suspense>
            </div>
        </div>
    )
}
