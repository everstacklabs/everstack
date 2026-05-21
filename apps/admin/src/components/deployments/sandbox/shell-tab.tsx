import { lazy, Suspense } from 'react'
import { useSandboxContext, SandboxSessionPicker } from './sandbox-context'
import { Loader } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { isSandboxRunning } from './lifecycle'
import { ShellSessionsPanel } from './shell-sessions-panel'
import { ShellIdleWarning } from './shell-idle-warning'

// Lazy-load xterm to save ~200KB from the main bundle
const XTerminal = lazy(() => import('./shell-terminal').then((mod) => ({ default: mod.ShellTerminal })))

export function ShellTab() {
    const { instances, activeSessionId, activeSandboxId } = useSandboxContext()
    const runningInstances = instances.filter(isSandboxRunning)
    const activeInstance = activeSandboxId
        ? runningInstances.find((i) => i.id === activeSandboxId)
        : runningInstances.find((i) => i.sessionId === activeSessionId)

    return (
        <div className="flex flex-col h-full">
            {/* Sandbox selector */}
            <div className="flex items-center gap-3 px-4 py-2 border-b border-brand-main-600">
                <SandboxSessionPicker />
            </div>

            {/* Idle-timeout warning. Sits above the terminal so a user
                mid-output keeps reading content while still seeing the
                banner. Hidden entirely when not within the warning
                window (T-5min from auto-stop). */}
            <ShellIdleWarning instance={activeInstance} />

            {/* Terminal */}
            <div className="flex-1 min-h-0 overflow-hidden">
                {activeInstance ? (
                    <Suspense fallback={<div className="flex items-center justify-center h-full"><Loader loaderText="Loading terminal..." /></div>}>
                        <div className="flex h-full">
                            <div className="flex-1 min-w-0">
                                <XTerminal
                                    key={activeInstance.id}
                                    image={activeInstance.image ?? ''}
                                    sandboxId={activeInstance.id}
                                    sessionId={activeInstance.sessionId}
                                />
                            </div>
                            {/* Sessions panel sits alongside the terminal so
                                operators can see/kill orphaned tmux sessions
                                without leaving the shell view. Narrow gutter
                                so it doesn't dominate at typical viewport
                                widths. */}
                            <aside className="w-72 shrink-0 border-l border-brand-main-700 p-3 overflow-y-auto">
                                <ShellSessionsPanel sandboxId={activeInstance.id} />
                            </aside>
                        </div>
                    </Suspense>
                ) : (
                    <div className="flex flex-col items-center justify-center h-full pb-16">
                        <div className="relative mb-6">
                            <div className="absolute inset-0 bg-brand-secondary-500/20 rounded-full blur-xl" />
                            <div className="relative rounded-xl border border-brand-main-600 bg-brand-main-800/80 p-4">
                                <Iconify.Icon icon="heroicons:command-line" className="size-8 text-brand-secondary-400" />
                            </div>
                        </div>
                        <h3 className="text-base font-medium text-white mb-2">No sandbox selected</h3>
                        <p className="text-sm text-white/50 max-w-sm text-center leading-relaxed">
                            Select a running sandbox to open a shell.
                        </p>
                    </div>
                )}
            </div>
        </div>
    )
}
