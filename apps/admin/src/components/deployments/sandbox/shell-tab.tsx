import { lazy, Suspense, useCallback, useEffect, useReducer } from 'react'
import { useSandboxContext, SandboxSessionPicker } from './sandbox-context'
import { Button, toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { cn } from '@/lib/utils'
import type { SandboxInstance } from '@/server/sandbox'
import { isSandboxError, isSandboxIntermediate, isSandboxRunning, isSandboxStopped } from './lifecycle'
import { CONSOLE_SECONDARY } from './console-panel'
import { ShellRail } from './shell-rail'
import { mintShellId, shellRows, shellsReducer, type Shells } from './shell-set'
import { TerminalPlaceholder } from './terminal-placeholder'
import { useNotifyShellSessionCreated, useReviveSandbox, useSandboxShellSessions } from '@/hooks/deployments/use-sandbox'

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

export function ShellTab() {
    const { instances, activeSessionId, activeSandboxId, pinned } = useSandboxContext()
    const runningInstances = instances.filter(isSandboxRunning)
    const activeInstance = activeSandboxId
        ? runningInstances.find((i) => i.id === activeSandboxId)
        : runningInstances.find((i) => i.sessionId === activeSessionId)
    const pinnedInstance = pinned ? instances.find((i) => i.id === activeSandboxId) : undefined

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
                ) : (
                    <NoShell instance={pinnedInstance} loading={pinned && instances.length === 0} />
                )}
            </div>
        </div>
    )
}

// What the console says when there is no shell to show. Type-led and left
// where the prompt would be, on the terminal's own surface.
function NoShell({ instance, loading }: { instance?: SandboxInstance; loading: boolean }) {
    const start = useReviveSandbox()
    if (loading) return <div className="relative h-full bg-[var(--term-bg)]"><TerminalPlaceholder /></div>
    const stopped = instance ? isSandboxStopped(instance) || instance.lifecycleState === 'archived' : false
    const failed = instance ? isSandboxError(instance) : false
    const title = !instance ? 'No sandbox selected'
        : stopped ? 'This sandbox is stopped'
        : failed ? 'This sandbox ran into a problem'
        : isSandboxIntermediate(instance) ? 'Getting the sandbox ready'
        : 'No shell available'
    const detail = !instance ? 'Pick a running sandbox to open a shell.'
        : stopped ? 'Start it to open a shell. Files in the workspace are kept.'
        : failed ? 'Recover it from the menu at the top right, or check Activity for what happened.'
        : isSandboxIntermediate(instance) ? 'The shell opens as soon as the sandbox is running.'
        : 'This sandbox is not running, so there is no shell to open.'
    return (
        <div className="flex h-full flex-col gap-1 bg-[var(--term-bg)] px-6 py-5">
            <h3 className="text-sm font-medium text-brand-main-50">{title}</h3>
            <p className={cn('max-w-md text-[13px] leading-5', CONSOLE_SECONDARY)}>{detail}</p>
            {instance && stopped && (
                <Button
                    variant="outline"
                    size="sm"
                    className="mt-3 w-fit"
                    disabled={start.isPending}
                    onClick={() => start.mutate(instance.id, { onError: (err: Error) => toast.error(err.message) })}
                >
                    <Iconify.Icon icon="lucide:play" className="size-3.5" />
                    Start sandbox
                </Button>
            )}
        </div>
    )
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
                            onShellSessionResolved={handleShellSessionResolved}
                        />
                    ))}
                </Suspense>
            </div>
        </div>
    )
}
